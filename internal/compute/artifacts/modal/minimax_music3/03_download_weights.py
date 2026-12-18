@app.function(
    image=cpu_download_image,
    gpu=None,
    cpu=4.0,
    memory=16384,
    volumes={WEIGHTS_ROOT: weights_vol},
    timeout=360,
    min_containers=0,
)
def download_weights() -> Dict[str, Any]:
    """Pure-CPU downloader populating ONLY the 29 minimal SGLang-Omni files (~26.82 GiB) to shared Volume."""
    from huggingface_hub import HfApi, hf_hub_download

    t_all = time.perf_counter()
    weights_vol.reload()
    dst_root = Path(WEIGHTS_DIR)
    dst_root.mkdir(parents=True, exist_ok=True)
    Path(OUTPUTS_DIR).mkdir(parents=True, exist_ok=True)
    Path(BENCH_DIR).mkdir(parents=True, exist_ok=True)
    Path(INDUCTOR_CACHE_DIR).mkdir(parents=True, exist_ok=True)

    tmp_stage = Path("/tmp/minimax_music3_stage")
    tmp_stage.mkdir(parents=True, exist_ok=True)

    api = HfApi()
    info = api.model_info(HF_MODEL_REPO, files_metadata=True)
    expected_sizes: Dict[str, int] = {
        s.rfilename: int(s.size or 0) for s in (info.siblings or [])
    }

    tokenizer_files = sorted(f for f in expected_sizes if f.startswith("qwen_7B/qwen3-8B-tokenizer-music/"))
    lm_files = sorted(f for f in expected_sizes if f.startswith("language_model/"))

    # Group 1: root metadata, tokenizer, index files, and DAV (~0.47 GiB)
    group1 = [
        "config.json",
        "LICENSE",
        "README.md",
        "qwen_7B/qwen_7B/config.json",
        "qwen_7B/qwen_7B/model.safetensors.index.json",
        "dav.pth",
        *tokenizer_files,
    ]
    total_bytes = 0
    downloaded_count = 0
    skipped_count = 0

    for rel in group1:
        if rel not in expected_sizes:
            continue
        sz, did_dl = _download_file_idempotent(hf_hub_download, HF_MODEL_REPO, rel, dst_root, expected_sizes, tmp_stage)
        total_bytes += sz
        downloaded_count += 1 if did_dl else 0
        skipped_count += 0 if did_dl else 1
    weights_vol.commit()

    # Group 2: ONLY the audio/RVQ shards referenced by sglang-omni (~1.20 GiB, skipping ~16 GiB duplicate Qwen shards)
    qwen_idx = json.loads((dst_root / "qwen_7B" / "qwen_7B" / "model.safetensors.index.json").read_text(encoding="utf-8"))
    audio_shards = [f"qwen_7B/qwen_7B/{s}" for s in extract_required_qwen_audio_shards(qwen_idx)]
    print(f"[minimax-music-3][download] resolved {len(audio_shards)} audio-only qwen_7B shards", flush=True)
    for rel in audio_shards:
        sz, did_dl = _download_file_idempotent(hf_hub_download, HF_MODEL_REPO, rel, dst_root, expected_sizes, tmp_stage)
        total_bytes += sz
        downloaded_count += 1 if did_dl else 0
        skipped_count += 0 if did_dl else 1
    weights_vol.commit()

    # Group 3: language_model/* (~15.99 GiB, commit after every 2 shards for resumability)
    for idx, rel in enumerate(lm_files, start=1):
        sz, did_dl = _download_file_idempotent(hf_hub_download, HF_MODEL_REPO, rel, dst_root, expected_sizes, tmp_stage)
        total_bytes += sz
        downloaded_count += 1 if did_dl else 0
        skipped_count += 0 if did_dl else 1
        if did_dl and idx % 2 == 0:
            weights_vol.commit()
    weights_vol.commit()

    # Group 4: flowmatching_vae.pth (~9.15 GiB)
    sz, did_dl = _download_file_idempotent(
        hf_hub_download, HF_MODEL_REPO, "flowmatching_vae.pth", dst_root, expected_sizes, tmp_stage
    )
    total_bytes += sz
    downloaded_count += 1 if did_dl else 0
    skipped_count += 0 if did_dl else 1
    weights_vol.commit()

    shutil.rmtree(tmp_stage, ignore_errors=True)
    assert_weights_prepopulated(dst_root)
    elapsed_s = round(time.perf_counter() - t_all, 2)
    summary = {
        "ok": True,
        "repo": HF_MODEL_REPO,
        "weights_dir": WEIGHTS_DIR,
        "files_downloaded": downloaded_count,
        "files_skipped_cached": skipped_count,
        "total_gib": round(total_bytes / (1024.0 ** 3), 3),
        "elapsed_s": elapsed_s,
    }
    print(f"[minimax-music-3][download] READY: {json.dumps(summary)}", flush=True)
    return summary


# ---------------------------------------------------------------------------
# SGLang-Omni Local Server Manager (Colocated AR + DIT/DAV on Single L40S)
# ---------------------------------------------------------------------------


class _MiniMaxMusic3Server:
    def __init__(self) -> None:
        import torch
        import sglang_omni
        import sglang_omni.models.minimax_music3.stages as mm_stages

        assert_real_module(sglang_omni, "sglang_omni")
        assert_real_module(mm_stages, "sglang_omni.models.minimax_music3.stages")
        assert_weights_prepopulated(WEIGHTS_DIR)

        if not torch.cuda.is_available():
            raise RuntimeError("CUDA unavailable inside MiniMaxMusic3Worker")

        self.gpu_name = torch.cuda.get_device_name(0)
        self.total_vram_gib = round(torch.cuda.get_device_properties(0).total_memory / (1024.0 ** 3), 2)
        self.proc: Optional[subprocess.Popen] = None
        self._log_thread: Optional[threading.Thread] = None
        self._log_lock = threading.Lock()
        self._recent_logs: deque = deque(maxlen=400)
        self._stage = "boot"
        self._ar_device = ""
        self._acoustic_device = ""
        self._serial_offload = False
        self._last_ar_done: Optional[Dict[str, Any]] = None
        self._last_ar_progress: str = ""
        self._last_acoustic_done: Optional[Dict[str, Any]] = None
        self._ar_done_ts: Optional[float] = None
        self._req_start_ts: Optional[float] = None

        self._start_server()

    def _on_log_line(self, line: str) -> None:
        clean = line.rstrip("\r\n")
        with self._log_lock:
            self._recent_logs.append(clean)
            if "MiniMax Music 3 AR executor ready" in clean:
                m = re.search(r"device=([^\s]+)", clean)
                if m:
                    self._ar_device = m.group(1)
            if "MiniMax Music 3 PyTorch DIT/DAV loaded" in clean:
                m = re.search(r"device=([^\s]+)", clean)
                if m:
                    self._acoustic_device = m.group(1)
            if "serial offload enabled" in clean.lower():
                self._serial_offload = True
            if "MiniMax Music 3 preprocessing request=" in clean:
                self._stage = "ar_decode"
                self._req_start_ts = time.perf_counter()
                self._ar_done_ts = None
                self._last_ar_done = None
                self._last_ar_progress = ""
                self._last_acoustic_done = None
            m_prog = AR_PROGRESS_RE.search(clean)
            if m_prog:
                self._last_ar_progress = f"frames={m_prog.group(2)}/{m_prog.group(3)}"
            m_ar = AR_DONE_RE.search(clean)
            if m_ar:
                self._last_ar_done = {
                    "request_id": m_ar.group(1),
                    "ar_frames": int(m_ar.group(2)),
                    "prompt_tokens": int(m_ar.group(3)),
                    "finish_reason": m_ar.group(4),
                    "ar_elapsed_s": float(m_ar.group(5)),
                }
                self._ar_done_ts = time.perf_counter()
            if "MiniMax Music 3 acoustic" in clean and "done" not in clean and self._stage == "ar_decode":
                self._stage = "dit_dav"
            m_done = ACOUSTIC_DONE_RE.search(clean)
            if m_done:
                self._stage = "acoustic_done"
                self._last_acoustic_done = {
                    "request_id": m_done.group(1),
                    "hidden_frames": int(m_done.group(2)),
                    "samples_44k": int(m_done.group(3)),
                    "samples_32k": int(m_done.group(4)),
                    "duration_s": float(m_done.group(5)),
                    "sample_rate": int(m_done.group(6)),
                    "finish_reason": m_done.group(7),
                    "acoustic_elapsed_s": float(m_done.group(8)),
                    "done_ts": time.perf_counter(),
                }
        print(f"[sgl-omni] {clean}", flush=True)

    def _log_reader(self, pipe: Any) -> None:
        try:
            for line in iter(pipe.readline, ""):
                if not line:
                    break
                self._on_log_line(line)
        except Exception:
            pass

    def _start_server(self) -> None:
        t0 = time.perf_counter()
        os.makedirs(INDUCTOR_CACHE_DIR, exist_ok=True)
        inductor_before = sum(1 for _ in Path(INDUCTOR_CACHE_DIR).rglob("*") if _.is_file())

        cmd = [
            "/opt/sglang/bin/sgl-omni",
            "serve",
            "--model-path", WEIGHTS_DIR,
            "--host", "127.0.0.1",
            "--port", str(SGLANG_PORT),
            "--minimax_music3_ar.engine.max_running_requests", str(AR_MAX_RUNNING_REQUESTS),
            "--minimax_music3_ar.engine.kv_cache_bytes", str(AR_KV_CACHE_BYTES),
            "--dit_dav.process", "minimax_music3_ar",
            "--dit_dav.factory.dtype", ACOUSTIC_DTYPE,
            "--dit_dav.factory.compile_acoustic", "true" if COMPILE_ACOUSTIC else "false",
        ]
        env = dict(os.environ)
        env["HF_HUB_OFFLINE"] = "1"
        env["TRANSFORMERS_OFFLINE"] = "1"
        env["TORCHINDUCTOR_CACHE_DIR"] = INDUCTOR_CACHE_DIR
        env["CUDA_VISIBLE_DEVICES"] = "0"

        print(f"[minimax-music-3] starting sgl-omni server: {' '.join(cmd)}", flush=True)
        self.proc = subprocess.Popen(
            cmd,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            text=True,
            bufsize=1,
            env=env,
        )
        assert self.proc.stdout is not None
        self._log_thread = threading.Thread(target=self._log_reader, args=(self.proc.stdout,), daemon=True)
        self._log_thread.start()

        deadline = t0 + SERVER_STARTUP_TIMEOUT_SEC
        next_hb = t0 + HEARTBEAT_INTERVAL_SEC
        ready = False
        peak_boot_rss_gib = 0.0
        while time.perf_counter() < deadline:
            if self.proc.poll() is not None:
                tail = "\n".join(list(self._recent_logs)[-30:])
                raise RuntimeError(f"sgl-omni exited prematurely (rc={self.proc.returncode}):\n{tail}")
            rss_now = _get_process_tree_rss_gib(self.proc.pid)
            if rss_now > peak_boot_rss_gib:
                peak_boot_rss_gib = rss_now
            try:
                with urllib.request.urlopen(f"{SGLANG_BASE_URL}/health", timeout=2) as resp:
                    if resp.status == 200:
                        ready = True
                        break
            except Exception:
                pass
            now = time.perf_counter()
            if now >= next_hb:
                vram_used, _ = _query_nvidia_smi_vram_mib()
                print(
                    f"[minimax-music-3][startup-hb] elapsed={now - t0:.1f}s "
                    f"vram={vram_used:.0f}MiB anon_rss={rss_now:.2f}GiB (peak={peak_boot_rss_gib:.2f}GiB)",
                    flush=True,
                )
                next_hb = now + HEARTBEAT_INTERVAL_SEC
            time.sleep(1.0)

        if not ready:
            self.shutdown()
            tail = "\n".join(list(self._recent_logs)[-30:])
            raise TimeoutError(
                f"sgl-omni failed to become healthy within {SERVER_STARTUP_TIMEOUT_SEC}s:\n{tail}"
            )

        assert_no_silent_cpu_downgrade(
            cuda_available=True,
            ar_device=self._ar_device or "cuda:0",
            acoustic_device=self._acoustic_device or "cuda:0",
            serial_offload_enabled=self._serial_offload,
        )

        self.boot_s = round(time.perf_counter() - t0, 3)
        self.boot_vram_mib, _ = _query_nvidia_smi_vram_mib()
        self.boot_rss_gib = round(max(peak_boot_rss_gib, _get_process_tree_rss_gib(self.proc.pid)), 3)
        _, self.boot_cgroup_gib = _get_cgroup_memory_gib()
        self._stage = "idle"

        inductor_after = sum(1 for _ in Path(INDUCTOR_CACHE_DIR).rglob("*") if _.is_file())
        if inductor_after > inductor_before:
            try:
                weights_vol.commit()
                print(
                    f"[minimax-music-3] committed inductor cache (+{inductor_after - inductor_before} files)",
                    flush=True,
                )
            except Exception as exc:
                print(f"[minimax-music-3] inductor cache commit skipped: {exc}", flush=True)

        print(
            f"[minimax-music-3] READY in {self.boot_s:.2f}s "
            f"(gpu={self.gpu_name} {self.total_vram_gib}GiB ar={self._ar_device} dit_dav={self._acoustic_device} "
            f"vram={self.boot_vram_mib:.0f}MiB rss={self.boot_rss_gib:.2f}GiB cgroup={self.boot_cgroup_gib:.2f}GiB)",
            flush=True,
        )

    def shutdown(self) -> None:
        if self.proc is not None and self.proc.poll() is None:
            try:
                self.proc.terminate()
                self.proc.wait(timeout=10)
            except Exception:
                try:
                    self.proc.kill()
                except Exception:
                    pass

    def generate_to_file(
        self,
        spec: Dict[str, Any],
        out_path: Path,
        *,
        job_label: str = "job",
        on_progress: Optional[Callable[[int], None]] = None,
    ) -> Dict[str, Any]:
        if self.proc is None or self.proc.poll() is not None:
            raise RuntimeError("sgl-omni server is not running")

        t_wall_start = time.perf_counter()
        self._stage = "submitting"
        self._last_acoustic_done = None
        if on_progress:
            on_progress(15)

        req_payload = {
            "model": WEIGHTS_DIR,
            "input": spec["lyrics"],
            "instructions": spec["instructions"],
            "response_format": "wav",
            "seed": int(spec["seed"]),
            "max_new_tokens": int(spec["max_new_tokens"]),
            "stream": False,
        }
        body_bytes = json.dumps(req_payload, ensure_ascii=False).encode("utf-8")
        hard_timeout_sec = compute_inference_hard_timeout_sec(spec["duration"])

        with _InferenceWatchdog(
            job_label=job_label,
            stage_getter=lambda: self._stage,
            server_pid_getter=lambda: self.proc.pid if self.proc else None,
            timeout_sec=hard_timeout_sec,
            heartbeat_sec=HEARTBEAT_INTERVAL_SEC,
        ) as wd:
            t_infer0 = time.perf_counter()
            http_req = urllib.request.Request(
                f"{SGLANG_BASE_URL}/v1/audio/speech",
                data=body_bytes,
                method="POST",
                headers={"Content-Type": "application/json"},
            )
            try:
                with urllib.request.urlopen(http_req, timeout=hard_timeout_sec + 15) as resp:
                    wav_bytes = resp.read()
            except urllib.error.HTTPError as exc:
                err_body = exc.read().decode("utf-8", "replace")[:400]
                raise RuntimeError(f"sgl-omni HTTP {exc.code}: {err_body}") from exc
            infer_total_s = time.perf_counter() - t_infer0

            self._stage = "encode_audio"
            if on_progress:
                on_progress(85)
            t_enc0 = time.perf_counter()
            encode_wav_bytes_to_file(wav_bytes, out_path, spec["audio_format"])
            encode_s = time.perf_counter() - t_enc0

            self._stage = "ffprobe"
            if on_progress:
                on_progress(93)
            t_probe0 = time.perf_counter()
            audio_metrics = probe_audio_metrics(out_path)
            probe_s = time.perf_counter() - t_probe0
            self._stage = "idle"

        wall_s = time.perf_counter() - t_wall_start
        peak_vram_mib = round(max(wd.peak_vram_mib, self.boot_vram_mib), 1)
        peak_cgroup_gib = round(max(wd.peak_cgroup_gib, self.boot_cgroup_gib), 3)
        peak_rss_gib = round(max(wd.peak_rss_gib, self.boot_rss_gib, peak_cgroup_gib), 3)

        ar_info = self._last_ar_done or {}
        done_info = self._last_acoustic_done or {}
        ar_frames = int(ar_info.get("ar_frames") or round(audio_metrics["duration_seconds"] * AUDIO_FRAME_RATE))
        ar_elapsed_s = float(ar_info.get("ar_elapsed_s") or 0.0)
        acoustic_elapsed_s = float(done_info.get("acoustic_elapsed_s") or 0.0)
        finish_reason = str(done_info.get("finish_reason") or ar_info.get("finish_reason") or "stop")
        eff_frames_per_sec = round(ar_frames / max(infer_total_s, 0.01), 2)
        ar_frames_per_sec = round(ar_frames / max(ar_elapsed_s, 0.01), 2) if ar_elapsed_s > 0 else eff_frames_per_sec
        projected_60s_s = round((60.0 * AUDIO_FRAME_RATE) / max(eff_frames_per_sec, 0.1), 2)

        rate_usd = compute_true_container_rate_usd_per_sec()
        true_cost_usd = round(wall_s * rate_usd, 6)

        print(
            f"[minimax-music-3][done] job={job_label} dur={audio_metrics['duration_seconds']}s "
            f"frames={ar_frames}/{spec['max_new_tokens']} ({finish_reason}) "
            f"wall={wall_s:.2f}s (infer={infer_total_s:.2f}s ar={ar_elapsed_s:.2f}s acoustic_pipe={acoustic_elapsed_s:.2f}s enc={encode_s:.2f}s) "
            f"eff_fps={eff_frames_per_sec:.2f} (ar_fps={ar_frames_per_sec:.2f}) proj60s={projected_60s_s:.1f}s "
            f"vram_peak={peak_vram_mib:.0f}MiB rss_peak={peak_rss_gib:.2f}GiB cgroup_peak={peak_cgroup_gib:.2f}GiB "
            f"sr={audio_metrics['sample_rate']}Hz ch={audio_metrics['channels']} "
            f"peak={audio_metrics['true_peak_dbtp']}dBTP cost=${true_cost_usd:.6f}",
            flush=True,
        )

        return {
            **build_compliance_metadata(),
            "gpu_name": self.gpu_name,
            "gpu_spec": GPU_SPEC,
            "container_cpu": WORKER_CPU,
            "container_memory_mib": WORKER_MEMORY_MIB,
            "container_rate_usd_per_sec": rate_usd,
            "gpu_seconds": round(wall_s, 3),
            "wall_s": round(wall_s, 3),
            "true_container_cost_usd": true_cost_usd,
            "upstream_cost_usd": true_cost_usd,
            "true_container_cost_cny": round(true_cost_usd * USD_TO_CNY, 5),
            "peak_vram_mib": peak_vram_mib,
            "peak_host_rss_gib": peak_rss_gib,
            "peak_cgroup_gib": peak_cgroup_gib,
            "duration_seconds": audio_metrics["duration_seconds"],
            "requested_duration_seconds": spec["duration"],
            "max_new_tokens": spec["max_new_tokens"],
            "generated_frames": ar_frames,
            "effective_frames_per_sec": eff_frames_per_sec,
            "ar_frames_per_sec": ar_frames_per_sec,
            "projected_60s_seconds": projected_60s_s,
            "finish_reason": finish_reason,
            "audio_format": spec["audio_format"],
            "mime_type": AUDIO_FORMAT_MIME[spec["audio_format"]],
            "ffprobe": audio_metrics,
            "stages": {
                "infer_total_s": round(infer_total_s, 3),
                "ar_elapsed_s": round(ar_elapsed_s, 3),
                "acoustic_pipeline_s": round(acoustic_elapsed_s, 3),
                "encode_s": round(encode_s, 3),
                "ffprobe_s": round(probe_s, 3),
            },
            "seed_used": int(spec["seed"]),
        }


# ---------------------------------------------------------------------------
# Tier-2 GPU Worker (MiniMaxMusic3Worker)
# ---------------------------------------------------------------------------


@app.cls(
    image=gpu_image,
    gpu=GPU_SPEC,
    cpu=WORKER_CPU,
    memory=WORKER_MEMORY_MIB,
    volumes={WEIGHTS_ROOT: weights_vol},
    secrets=[auth_secret],
    scaledown_window=SCALEDOWN_WINDOW,
    min_containers=0,
    timeout=WORKER_TIMEOUT,
    max_containers=5,
)
@modal.concurrent(max_inputs=1)
class MiniMaxMusic3Worker:
    @modal.enter()
    def start_engine(self) -> None:
        weights_vol.reload()
        os.makedirs(OUTPUTS_DIR, exist_ok=True)
        os.makedirs(BENCH_DIR, exist_ok=True)
        self.engine = _MiniMaxMusic3Server()
        self.enter_load_s = self.engine.boot_s
        self._cold_start_pending = True

    @modal.exit()
    def stop_engine(self) -> None:
        eng = getattr(self, "engine", None)
        if eng is not None:
            eng.shutdown()

    @modal.method()
    def generate_music_job(self, job_id: str, spec: Dict[str, Any]) -> Dict[str, Any]:
        rec = jobs_dict.get(job_id) or {
            "id": job_id,
            "object": "audio.music",
            "model": PUBLIC_MODEL_ID,
            "created_at": int(time.time()),
        }
        if rec.get("status") == "cancelled":
            return rec

        cold_s = float(getattr(self, "enter_load_s", 0.0)) if getattr(self, "_cold_start_pending", False) else 0.0
        self._cold_start_pending = False

        rec["status"] = "in_progress"
        rec["progress"] = 5
        rec["started_at"] = int(time.time())
        jobs_dict[job_id] = rec

        audio_fmt = normalize_audio_format(spec.get("audio_format") or "mp3")
        out_file = Path(OUTPUTS_DIR) / f"{job_id}.{audio_fmt}"

        def _update_prog(pct: int) -> None:
            cur = jobs_dict.get(job_id)
            if isinstance(cur, dict) and cur.get("status") == "in_progress":
                cur["progress"] = max(int(cur.get("progress", 5)), min(96, int(pct)))
                jobs_dict[job_id] = cur

        try:
            stats = self.engine.generate_to_file(
                spec,
                out_file,
                job_label=job_id,
                on_progress=_update_prog,
            )

            uploaded: Optional[Dict[str, Any]] = None
            upload_slots = spec.get("output_upload_urls")
            if isinstance(upload_slots, list) and upload_slots:
                uploaded = _upload_to_presigned_url(out_file, upload_slots[0], stats["mime_type"])

            weights_vol.commit()
            rec = jobs_dict.get(job_id) or rec
            rec.update(
                {
                    "status": "completed",
                    "progress": 100,
                    "completed_at": int(time.time()),
                    "audio_format": audio_fmt,
                    "mime_type": stats["mime_type"],
                    "duration_seconds": stats["duration_seconds"],
                    "audio_url": (uploaded or {}).get("url") or f"/v1/audio/music/{job_id}/content",
                    "storage_key": (uploaded or {}).get("storage_key") or None,
                    "storage_backend": (uploaded or {}).get("storage_backend") or None,
                    "size_bytes": stats["ffprobe"]["size_bytes"],
                    "metadata": {
                        **build_compliance_metadata(),
                        "sample_rate": stats["ffprobe"]["sample_rate"],
                        "channels": stats["ffprobe"]["channels"],
                        "finish_reason": stats["finish_reason"],
                        "seed_used": stats["seed_used"],
                    },
                    "usage": {
                        **stats,
                        "cold_start_seconds": round(cold_s, 3),
                    },
                    "error": None,
                }
            )
            jobs_dict[job_id] = rec
            return rec
        except Exception as exc:
            safe_err = _sanitize_error_message(str(exc))
            rec = jobs_dict.get(job_id) or rec
            rec.update(
                {
                    "status": "failed",
                    "completed_at": int(time.time()),
                    "error": {"message": safe_err},
                }
            )
            jobs_dict[job_id] = rec
            print(f"[minimax-music-3] job={job_id} FAILED: {safe_err}", flush=True)
            return rec
        finally:
            ref_uri = str(spec.get("reference_audio") or spec.get("uploaded_input_uri") or "")
            if ref_uri and cleanup_uploaded_volume_input(ref_uri):
                try:
                    weights_vol.commit()
                except Exception:
                    pass
