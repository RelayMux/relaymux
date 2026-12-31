# ---------------------------------------------------------------------------
# Watchdog & Isolated GPU Worker (IndexTTS-2.5, Closed-Loop Slot Locking)
# ---------------------------------------------------------------------------


def _get_cuda_vram_mib() -> Tuple[float, float]:
    try:
        import torch

        if torch.cuda.is_available():
            return (
                torch.cuda.memory_allocated() / (1024.0 * 1024.0),
                torch.cuda.memory_reserved() / (1024.0 * 1024.0),
            )
    except Exception:
        pass
    return 0.0, 0.0


def _get_host_rss_gib() -> float:
    try:
        import psutil

        return psutil.Process(os.getpid()).memory_info().rss / (1024.0 ** 3)
    except Exception:
        return 0.0


class _InferenceWatchdog:
    def __init__(
        self,
        *,
        job_label: str,
        stage_getter: Callable[[], str],
        timeout_sec: int = INFERENCE_HARD_TIMEOUT_SEC,
        heartbeat_sec: float = HEARTBEAT_INTERVAL_SEC,
    ) -> None:
        self.job_label = job_label
        self.stage_getter = stage_getter
        self.timeout_sec = int(timeout_sec)
        self.heartbeat_sec = float(heartbeat_sec)
        self._stop_event = threading.Event()
        self._thread: Optional[threading.Thread] = None
        self._t0 = 0.0
        self._prev_handler = None
        self._alarm_armed = False

    def _on_alarm(self, _signum: int, _frame: Any) -> None:
        elapsed = time.perf_counter() - self._t0
        raise TimeoutError(
            f"IndexTTS-2.5 hard fuse triggered after {elapsed:.1f}s "
            f"(limit={self.timeout_sec}s, stage={self.stage_getter()})"
        )

    def _heartbeat_loop(self) -> None:
        while not self._stop_event.wait(self.heartbeat_sec):
            elapsed = time.perf_counter() - self._t0
            v_alloc, v_res = _get_cuda_vram_mib()
            print(
                f"[indextts25][heartbeat] job={self.job_label} stage={self.stage_getter()} "
                f"elapsed={elapsed:.1f}s vram_alloc={v_alloc:.0f}MiB vram_res={v_res:.0f}MiB "
                f"host_rss={_get_host_rss_gib():.2f}GiB",
                flush=True,
            )

    def __enter__(self) -> "_InferenceWatchdog":
        self._t0 = time.perf_counter()
        if hasattr(signal, "SIGALRM") and threading.current_thread() is threading.main_thread():
            self._prev_handler = signal.signal(signal.SIGALRM, self._on_alarm)
            signal.alarm(self.timeout_sec)
            self._alarm_armed = True
        self._thread = threading.Thread(target=self._heartbeat_loop, daemon=True)
        self._thread.start()
        return self

    def __exit__(self, _exc_type: Any, _exc: Any, _tb: Any) -> None:
        self._stop_event.set()
        if self._alarm_armed:
            signal.alarm(0)
            if self._prev_handler is not None:
                signal.signal(signal.SIGALRM, self._prev_handler)
            self._alarm_armed = False
        if self._thread is not None:
            self._thread.join(timeout=1.0)


def synthesize_indextts25_chunks(
    tts: Any,
    spec: Dict[str, Any],
    spk_wav_path: Path,
    emo_wav_path: Optional[Path],
    tmp_dir: Path,
    stage: Dict[str, str],
    probe_ms_fn: Optional[Callable[[Path], int]] = None,
) -> Tuple[List[Path], Dict[str, Any]]:
    """Synthesize chunks with optional direct emo_audio transfer and 2-pass closed-loop target_duration_ms locking."""
    import torch

    chunks: List[str] = list(spec["chunks"])
    lang = str(spec.get("language") or "ZH")
    base_df = float(spec.get("duration_factor", 1.0))
    target_ms = spec.get("target_duration_ms")
    emo_vec = spec.get("emo_vector")
    emo_alpha = float(spec.get("emo_alpha", 0.85))
    seed = spec.get("seed")

    if probe_ms_fn is None:
        probe_ms_fn = lambda p: int(probe_audio_metrics(p)["duration_ms"])

    wav_paths: List[Path] = []
    tuning_info: Dict[str, Any] = {
        "duration_factor_used": base_df,
        "slot_locked": False,
        "passes": 1,
    }

    for idx, chunk_text in enumerate(chunks):
        stage["name"] = f"generate_{idx + 1}_of_{len(chunks)}"
        if seed is not None:
            chunk_seed = int(seed) + idx
            torch.manual_seed(chunk_seed)
            if torch.cuda.is_available():
                torch.cuda.manual_seed_all(chunk_seed)

        out_p = tmp_dir / f"chunk_{idx:03d}.wav"
        infer_kwargs: Dict[str, Any] = {
            "spk_audio_prompt": str(spk_wav_path),
            "text": chunk_text,
            "output_path": str(out_p),
            "lang": lang,
            "duration_factor": base_df,
        }
        if emo_wav_path is not None:
            infer_kwargs["emo_audio_prompt"] = str(emo_wav_path)
            infer_kwargs["emo_alpha"] = emo_alpha
        elif emo_vec is not None:
            infer_kwargs["emo_vector"] = emo_vec
            infer_kwargs["emo_alpha"] = emo_alpha

        for opt_k in (
            "temperature",
            "top_p",
            "top_k",
            "repetition_penalty",
            "num_beams",
            "interval_silence",
            "max_mel_tokens",
            "max_text_tokens_per_segment",
            "use_random",
        ):
            if spec.get(opt_k) is not None:
                infer_kwargs[opt_k] = spec[opt_k]

        tts.infer(**infer_kwargs)

        # Closed-loop 2-pass duration calibration when target_duration_ms is requested on a single utterance.
        if target_ms is not None and len(chunks) == 1 and abs(base_df - 1.0) < 1e-3:
            pass1_ms = probe_ms_fn(out_p)
            calibrated_df = compute_closed_loop_duration_factor(
                pass1_ms,
                int(target_ms),
                tolerance_ms=int(spec.get("slot_lock_tolerance_ms") or SLOT_LOCK_TOLERANCE_MS),
                min_factor=float(spec.get("slot_lock_min_factor") or SLOT_LOCK_MIN_FACTOR),
                max_factor=float(spec.get("slot_lock_max_factor") or SLOT_LOCK_MAX_FACTOR),
            )
            tuning_info["pass1_ms"] = pass1_ms
            if calibrated_df is not None:
                stage["name"] = "generate_pass2_slot_lock"
                if seed is not None:
                    torch.manual_seed(int(seed))
                    if torch.cuda.is_available():
                        torch.cuda.manual_seed_all(int(seed))
                infer_kwargs["duration_factor"] = calibrated_df
                tts.infer(**infer_kwargs)
                tuning_info["duration_factor_used"] = calibrated_df
                tuning_info["slot_locked"] = True
                tuning_info["passes"] = 2

        wav_paths.append(out_p)

    return wav_paths, tuning_info


def _normalize_prompt_audio(raw_bytes: bytes, ext: str, dst_wav: Path, label: str) -> Path:
    raw_in = dst_wav.with_name(f"{label}_raw{ext or '.wav'}")
    raw_in.write_bytes(raw_bytes)
    conv = subprocess.run(
        [
            "ffmpeg",
            "-y",
            "-hide_banner",
            "-loglevel",
            "error",
            "-i",
            str(raw_in),
            "-ac",
            "1",
            "-ar",
            "24000",
            "-c:a",
            "pcm_s16le",
            str(dst_wav),
        ],
        capture_output=True,
        text=True,
    )
    if conv.returncode != 0:
        raise RuntimeError(f"Failed to decode {label}: {(conv.stderr or '')[:200]}")
    return dst_wav


@app.cls(
    image=gpu_image,
    gpu=GPU_SPEC,
    cpu=WORKER_CPU,
    memory=WORKER_MEMORY_MIB,
    volumes={WEIGHTS_ROOT: weights_vol},
    secrets=[auth_secret],
    enable_memory_snapshot=ENABLE_GPU_SNAPSHOT,
    experimental_options={"enable_gpu_snapshot": ENABLE_GPU_SNAPSHOT},
    scaledown_window=SCALEDOWN_WINDOW,
    min_containers=0,
    max_containers=5,
    timeout=WORKER_TIMEOUT,
)
@modal.concurrent(max_inputs=1)
class IndexTTS25Worker:
    @modal.enter(snap=ENABLE_GPU_SNAPSHOT)
    def start_engine(self) -> None:
        import torch
        from indextts.infer_v2_5 import IndexTTS2

        t0 = time.perf_counter()
        weights_vol.reload()
        os.makedirs(OUTPUTS_DIR, exist_ok=True)
        if not torch.cuda.is_available():
            raise RuntimeError("CUDA is unavailable in IndexTTS25Worker; refusing silent CPU fallback")

        verified = assert_weights_prepopulated(MODEL_DIR)
        props = torch.cuda.get_device_properties(0)
        self.gpu_name = str(props.name)
        self.total_vram_gib = round(props.total_memory / (1024.0 ** 3), 2)

        self.tts = IndexTTS2(
            cfg_path=f"{verified['model_dir']}/config.yaml",
            model_dir=verified["model_dir"],
            use_bf16=True,
            device="cuda:0",
            use_cuda_kernel=False,
            use_qwen_emo=False,
        )
        torch.cuda.synchronize()
        self.load_s = round(time.perf_counter() - t0, 3)
        self._cold_start_pending = True
        v_alloc, v_res = _get_cuda_vram_mib()
        print(
            f"[indextts25][ready] gpu={self.gpu_name} ({self.total_vram_gib}GiB) "
            f"load={self.load_s:.2f}s vram_alloc={v_alloc:.0f}MiB vram_res={v_res:.0f}MiB",
            flush=True,
        )

    @modal.method()
    def synthesize_speech_job(
        self,
        job_id: str,
        spec: Dict[str, Any],
        ref_audio_bytes: bytes,
        ref_audio_ext: str,
        emo_audio_bytes: Optional[bytes] = None,
        emo_audio_ext: Optional[str] = None,
    ) -> Dict[str, Any]:
        import torch

        rec = jobs_dict.get(job_id)
        if isinstance(rec, dict) and rec.get("status") == "cancelled":
            return rec

        t_wall0 = time.perf_counter()
        stage = {"name": "init"}
        cold_s = float(getattr(self, "load_s", 0.0)) if getattr(self, "_cold_start_pending", False) else 0.0
        self._cold_start_pending = False

        if isinstance(rec, dict):
            rec["status"] = "in_progress"
            rec["started_at"] = int(time.time())
            jobs_dict[job_id] = rec

        if torch.cuda.is_available():
            torch.cuda.reset_peak_memory_stats()

        tmp_root = Path(tempfile.mkdtemp(prefix=f"indextts25_{job_id}_"))
        try:
            stage["name"] = "prepare_prompts"
            spk_wav = _normalize_prompt_audio(ref_audio_bytes, ref_audio_ext, tmp_root / "spk.wav", "reference_audio")
            emo_wav: Optional[Path] = None
            if emo_audio_bytes:
                emo_wav = _normalize_prompt_audio(emo_audio_bytes, emo_audio_ext or ".wav", tmp_root / "emo.wav", "emo_audio")

            with _InferenceWatchdog(
                job_label=job_id,
                stage_getter=lambda: stage["name"],
                timeout_sec=INFERENCE_HARD_TIMEOUT_SEC,
                heartbeat_sec=HEARTBEAT_INTERVAL_SEC,
            ):
                wav_paths, tuning = synthesize_indextts25_chunks(
                    self.tts, spec, spk_wav, emo_wav, tmp_root, stage
                )
                if torch.cuda.is_available():
                    torch.cuda.synchronize()

                stage["name"] = "encode"
                if len(wav_paths) == 1:
                    raw_wav = wav_paths[0]
                    sr_used = NATIVE_SAMPLE_RATE
                else:
                    raw_wav = tmp_root / "stitched.wav"
                    sr_used = concat_wav_files(wav_paths, raw_wav, pause_ms=int(spec.get("pause_ms", 220)))

                out_fmt = normalize_audio_format(spec.get("audio_format") or "mp3")
                Path(OUTPUTS_DIR).mkdir(parents=True, exist_ok=True)
                final_out = Path(OUTPUTS_DIR) / f"{job_id}.{out_fmt}"
                finalize_and_encode_audio(
                    raw_wav,
                    final_out,
                    audio_format=out_fmt,
                    speed=float(spec.get("speed", 1.0)),
                    normalize_loudness=bool(spec.get("normalize_loudness", True)),
                    target_lufs=float(spec.get("target_lufs", -16.0)),
                    sample_rate=sr_used,
                )

                stage["name"] = "probe"
                metrics = probe_audio_metrics(final_out)
                weights_vol.commit()

            wall_s = round(time.perf_counter() - t_wall0, 3)
            peak_vram_mib = round(torch.cuda.max_memory_allocated() / (1024.0 * 1024.0), 1) if torch.cuda.is_available() else 0.0
            rate = compute_true_container_rate_usd_per_sec()
            cost_usd = round(wall_s * rate, 6)

            meta = {
                **build_compliance_metadata(),
                "duration_ms": metrics["duration_ms"],
                "sample_rate": metrics["sample_rate"],
                "channels": metrics["channels"],
                "chunks": len(spec["chunks"]),
                "mode": spec["mode"],
                "duration_factor_used": tuning["duration_factor_used"],
                "slot_locked": tuning["slot_locked"],
                "true_peak_dbtp": metrics["true_peak_dbtp"],
                "integrated_lufs": metrics["integrated_lufs"],
            }
            if spec.get("seed") is not None:
                meta["seed_used"] = int(spec["seed"])

            done_rec: Dict[str, Any] = {
                "id": job_id,
                "object": "audio.speech",
                "model": PUBLIC_MODEL_ID,
                "status": "completed",
                "progress": 100,
                "created_at": int((rec or {}).get("created_at") or time.time()),
                "completed_at": int(time.time()),
                "audio_format": out_fmt,
                "mime_type": AUDIO_FORMAT_MIME[out_fmt],
                "duration_seconds": metrics["duration_seconds"],
                "duration_ms": metrics["duration_ms"],
                "audio_url": f"/v1/audio/speech/{job_id}/content",
                "metadata": meta,
                "usage": {
                    "calls": 1,
                    "audio_ms": metrics["duration_ms"],
                    "characters": int(spec.get("character_count", len(spec.get("input", "")))),
                    "gpu_seconds": wall_s,
                    "cold_start_seconds": cold_s,
                    "peak_vram_mib": peak_vram_mib,
                    "true_container_cost_usd": cost_usd,
                },
                "error": None,
            }
            jobs_dict[job_id] = done_rec
            print(
                f"[indextts25][done] job={job_id} mode={spec['mode']} df={tuning['duration_factor_used']} "
                f"dur={metrics['duration_seconds']}s({metrics['duration_ms']}ms) wall={wall_s}s cost=${cost_usd}",
                flush=True,
            )
            return done_rec
        except Exception as exc:
            err_msg = str(exc).strip()[:300] or "Speech synthesis failed"
            fail_rec: Dict[str, Any] = {
                **(rec if isinstance(rec, dict) else {"id": job_id, "object": "audio.speech", "model": PUBLIC_MODEL_ID}),
                "status": "failed",
                "completed_at": int(time.time()),
                "error": {"code": "speech_synthesis_failed", "message": err_msg},
            }
            jobs_dict[job_id] = fail_rec
            print(f"[indextts25][failed] job={job_id} stage={stage['name']} err={err_msg}", flush=True)
            raise
        finally:
            shutil.rmtree(tmp_root, ignore_errors=True)
            gc.collect()
            if torch.cuda.is_available():
                torch.cuda.empty_cache()
