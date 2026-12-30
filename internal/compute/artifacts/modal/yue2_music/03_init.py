    def __init__(self) -> None:
        import torch
        import yue2
        import yue2.pipeline as yue2_pipeline
        from yue2.pipeline import YuE2Pipeline
        from yue2.protocol import GenerationConfig

        assert_real_module(yue2, "yue2")
        assert_real_module(yue2_pipeline, "yue2.pipeline")
        assert_weights_prepopulated(MOT_WEIGHTS_DIR, VAE_WEIGHTS_DIR)

        if not torch.cuda.is_available():
            raise RuntimeError("CUDA unavailable inside YuE2MusicWorker")

        self.gpu_name = torch.cuda.get_device_name(0)
        self.total_vram_gib = round(torch.cuda.get_device_properties(0).total_memory / (1024.0 ** 3), 2)
        mem_budget = min(24.0, max(16.0, self.total_vram_gib))

        t0 = time.perf_counter()
        self.pipe = YuE2Pipeline(
            MOT_WEIGHTS_DIR,
            VAE_WEIGHTS_DIR,
            device="cuda",
            memory_budget_gib=mem_budget,
            backend="torch",
            generation_config=GenerationConfig(ode_steps=DEFAULT_ODE_STEPS),
            verify_hashes=False,
            quantization="none",
            offload_ar=False,
            progress=False,
        )
        # Pre-load MoT (BF16 on GPU) and VAE (FP32 on CPU) so GPU Snapshot captures ready weights
        model = self.pipe._load_model()
        first_param = next(model.parameters())
        assert_no_silent_cpu_downgrade(
            device=str(first_param.device),
            model_dtype=first_param.dtype,
            backend=self.pipe.backend,
            offload_ar=self.pipe.offload_ar,
            cuda_available=torch.cuda.is_available(),
        )
        from yue2.modeling_vae import YuE2VAE

        self.pipe._vae = YuE2VAE.from_pretrained(
            self.pipe.vae_dir,
            decoder_only=True,
            device="cpu",
            local_files_only=True,
        )
        self._inst_lora_entries, self._inst_lora_scale = load_instrumental_lora_cpu(INSTRUMENTAL_LORA_PATH)
        torch.cuda.synchronize()
        self.load_s = round(time.perf_counter() - t0, 3)
        v_alloc, v_res = _get_cuda_vram_mib()
        self.boot_rss_gib = round(_get_peak_host_rss_gib(), 3)
        print(
            f"[yue2] Engine loaded in {self.load_s:.2f}s (gpu={self.gpu_name} {self.total_vram_gib}GiB "
            f"dtype={first_param.dtype} backend={self.pipe.backend} "
            f"inst_lora={'ready' if self._inst_lora_entries else 'absent'} "
            f"vram={v_alloc:.0f}/{v_res:.0f}MiB rss_peak={self.boot_rss_gib:.2f}GiB)",
            flush=True,
        )

    def generate_to_file(
        self,
        spec: Dict[str, Any],
        out_path: Path,
        *,
        job_label: str = "job",
        on_progress: Optional[Callable[[int], None]] = None,
    ) -> Dict[str, Any]:
        import torch
        from yue2.protocol import GenerationConfig

        t_wall_start = time.perf_counter()
        if torch.cuda.is_available():
            torch.cuda.reset_peak_memory_stats()

        state = {
            "stage": "init",
            "abc_tokens": 0,
            "semantic_tokens": 0,
            "phase_t0": time.perf_counter(),
        }

        def _status_text() -> str:
            st = state["stage"]
            if st == "abc":
                dt = max(0.01, time.perf_counter() - state["phase_t0"])
                return f"stage=abc tok={state['abc_tokens']}/{spec['abc_max_tokens']} ({state['abc_tokens']/dt:.1f} tok/s)"
            if st == "semantic":
                dt = max(0.01, time.perf_counter() - state["phase_t0"])
                return f"stage=semantic tok={state['semantic_tokens']}/{spec['semantic_max_tokens']} ({state['semantic_tokens']/dt:.1f} tok/s)"
            return f"stage={st}"

        def _on_token(phase: str, _token: int) -> None:
            if state["stage"] != phase:
                state["stage"] = phase
                state["phase_t0"] = time.perf_counter()
            if phase == "abc":
                state["abc_tokens"] += 1
                if on_progress and state["abc_tokens"] % 64 == 0:
                    on_progress(min(30, 10 + int(20 * state["abc_tokens"] / max(1, spec["abc_max_tokens"]))))
            elif phase == "semantic":
                state["semantic_tokens"] += 1
                if on_progress and state["semantic_tokens"] % 64 == 0:
                    on_progress(min(70, 30 + int(40 * state["semantic_tokens"] / max(1, spec["semantic_max_tokens"]))))

        self.pipe.generation_config = GenerationConfig(ode_steps=int(spec["ode_steps"]))
        abc_sampling = {"max_tokens": int(spec["abc_max_tokens"])}
        semantic_sampling = {
            "min_tokens": int(spec["semantic_min_tokens"]),
            "max_tokens": int(spec["semantic_max_tokens"]),
        }

        hard_timeout_sec = compute_inference_hard_timeout_sec(spec["duration"])
        peak_rss_gib = self.boot_rss_gib
        is_inst = bool(spec.get("instrumental"))
        score_transferred = False
        lora_applied = False
        with _InferenceWatchdog(
            job_label=job_label,
            status_getter=_status_text,
            timeout_sec=hard_timeout_sec,
            heartbeat_sec=HEARTBEAT_INTERVAL_SEC,
        ) as wd:
            t_gen0 = time.perf_counter()
            state["stage"] = "abc" if spec["cot"] != "off" and not spec["abc"] else "semantic"
            state["phase_t0"] = time.perf_counter()
            if on_progress:
                on_progress(10)

            if is_inst and spec["cot"] != "off" and not spec["abc"]:
                plan = None
                for attempt in range(2):
                    try_seed = int(spec["seed"]) + attempt * 17
                    req_plan = self.pipe._request(
                        style=spec["style"],
                        lyrics=spec["lyrics"],
                        cot=spec["cot"],
                        seed=try_seed,
                        abc=None,
                        cfg_scale=spec["cfg_scale"],
                    )
                    cand = self.pipe.plan(
                        request=req_plan,
                        abc_sampling=abc_sampling,
                        cancelled=wd.is_cancelled,
                        on_token=_on_token,
                    )
                    plan = cand
                    if not getattr(cand, "truncated", False) and getattr(cand, "abc", None):
                        try:
                            conv_abc, conv_info = convert_abc_vocal_to_ins(cand.abc, keep_chords=(spec["cot"] == "full"))
                            conv_cot = "full" if (spec["cot"] == "full" and conv_info["has_chords"]) else "melody"
                            conv_req = self.pipe._request(
                                style=spec["style"],
                                lyrics=extract_abc_lyric_tags(conv_abc),
                                cot=conv_cot,
                                seed=try_seed + 1,
                                abc=conv_abc,
                                cfg_scale=spec["cfg_scale"],
                            )
                            plan = self.pipe.plan(request=conv_req)
                            plan.timing = cand.timing
                            score_transferred = True
                            print(
                                f"[yue2][inst] job={job_label} Vocal->Ins OK (attempt={attempt}, "
                                f"v={conv_info['vocal_notes_before']}->0, i={conv_info['ins_notes_before']}->{conv_info['ins_notes_after']})",
                                flush=True,
                            )
                            break
                        except Exception as exc:
                            print(f"[yue2][inst] job={job_label} Vocal->Ins attempt={attempt} fallback: {exc}", flush=True)
            else:
                req_abc = spec["abc"]
                req_lyrics = spec["lyrics"]
                req_cot = spec["cot"]
                if is_inst and spec["cot"] != "off" and req_abc:
                    try:
                        req_abc, conv_info = convert_abc_vocal_to_ins(req_abc, keep_chords=(spec["cot"] == "full"))
                        req_lyrics = extract_abc_lyric_tags(req_abc)
                        req_cot = "full" if (spec["cot"] == "full" and conv_info["has_chords"]) else "melody"
                        score_transferred = True
                    except Exception as exc:
                        print(f"[yue2][inst] job={job_label} external ABC kept verbatim: {exc}", flush=True)
                request = self.pipe._request(
                    style=spec["style"],
                    lyrics=req_lyrics,
                    cot=req_cot,
                    seed=int(spec["seed"]),
                    abc=req_abc,
                    cfg_scale=spec["cfg_scale"],
                )
                plan = self.pipe.plan(
                    request=request,
                    abc_sampling=abc_sampling,
                    cancelled=wd.is_cancelled,
                    on_token=_on_token,
                )

            state["stage"] = "semantic"
            state["phase_t0"] = time.perf_counter()
            if on_progress:
                on_progress(32)

            if is_inst and self._inst_lora_entries:
                model = self.pipe._load_model()
                with apply_lora_inplace(model, self._inst_lora_entries, self._inst_lora_scale):
                    semantic = self.pipe.generate_semantic(
                        plan,
                        sampling=semantic_sampling,
                        cancelled=wd.is_cancelled,
                        on_token=_on_token,
                    )
                lora_applied = True
            else:
                semantic = self.pipe.generate_semantic(
                    plan,
                    sampling=semantic_sampling,
                    cancelled=wd.is_cancelled,
                    on_token=_on_token,
                )
            state["stage"] = "nar_flow_matching"
            if on_progress:
                on_progress(72)
            t_nar0 = time.perf_counter()
            latents = self.pipe.synthesize(semantic, cancelled=wd.is_cancelled)
            nar_s = time.perf_counter() - t_nar0

            if wd.is_cancelled():
                raise TimeoutError("YuE2 cancelled before VAE decode")

            state["stage"] = "vae_decode"
            if on_progress:
                on_progress(82)
            t_vae0 = time.perf_counter()
            audio_np = self.pipe.decode(latents)
            vae_s = time.perf_counter() - t_vae0
            torch.cuda.synchronize()
            infer_total_s = time.perf_counter() - t_gen0

            state["stage"] = "encode_audio"
            if on_progress:
                on_progress(90)
            t_enc0 = time.perf_counter()
            encode_audio_file(audio_np, SAMPLE_RATE, out_path, spec["audio_format"])
            encode_s = time.perf_counter() - t_enc0

            state["stage"] = "ffprobe"
            if on_progress:
                on_progress(95)
            t_probe0 = time.perf_counter()
            audio_metrics = probe_audio_metrics(out_path)
            probe_s = time.perf_counter() - t_probe0

            peak_rss_gib = max(peak_rss_gib, wd.peak_rss_gib, _get_peak_host_rss_gib())

        wall_s = time.perf_counter() - t_wall_start
        peak_vram_alloc_mib = round(torch.cuda.max_memory_allocated() / (1024.0 * 1024.0), 1)
        peak_vram_res_mib = round(torch.cuda.max_memory_reserved() / (1024.0 * 1024.0), 1)

        abc_timing = plan.timing or {}
        sem_timing = semantic.timing or {}
        abc_s = float(abc_timing.get("seconds") or 0.0)
        abc_out_toks = int(abc_timing.get("output_tokens") or len(plan.abc_ids or []))
        sem_s = float(sem_timing.get("seconds") or 0.0)
        sem_out_toks = int(sem_timing.get("output_tokens") or len(semantic.tokens or []))
        total_lm_toks = abc_out_toks + sem_out_toks
        total_lm_s = abc_s + sem_s
        lm_tok_per_sec = round(total_lm_toks / max(total_lm_s, 0.01), 2)
        sem_tok_per_sec = round(sem_out_toks / max(sem_s, 0.01), 2)

        # Honest 60s latency projection based on real measured LM tok/s + proportional NAR/VAE
        est_60s_sem_s = (60.0 * AUDIO_FRAME_RATE) / max(sem_tok_per_sec, 0.1)
        dur_ratio = 60.0 / max(audio_metrics["duration_seconds"], 1.0)
        projected_60s_s = round(abc_s * min(1.5, max(1.0, dur_ratio * 0.5)) + est_60s_sem_s + (nar_s + vae_s) * dur_ratio, 2)

        rate_usd = compute_true_container_rate_usd_per_sec()
        true_cost_usd = round(wall_s * rate_usd, 6)

        raw_abc = plan.abc or spec["abc"]
        score_status, abc_text = classify_abc_score(
            raw_abc,
            cot=spec["cot"],
            include_abc_score=bool(spec["include_abc_score"]),
            plan_truncated=bool(getattr(plan, "truncated", False)),
        )

        instrumental_mode = (
            "score_transfer_lora" if (score_transferred and lora_applied)
            else "score_transfer" if score_transferred
            else "lora_only" if lora_applied
            else "none"
        )
        print(
            f"[yue2][done] job={job_label} cot={spec['cot']} inst_mode={instrumental_mode} score={score_status} dur={audio_metrics['duration_seconds']}s({audio_metrics['duration_ms']}ms) "
            f"abc_tok={abc_out_toks}({abc_s:.1f}s) sem_tok={sem_out_toks}/{spec['semantic_max_tokens']}({sem_s:.1f}s) "
            f"lm_tps={lm_tok_per_sec:.1f} nar={nar_s:.1f}s vae={vae_s:.1f}s wall={wall_s:.2f}s proj60s={projected_60s_s:.1f}s "
            f"vram_peak={peak_vram_alloc_mib:.0f}/{peak_vram_res_mib:.0f}MiB rss_peak={peak_rss_gib:.2f}GiB "
            f"sr={audio_metrics['sample_rate']}Hz ch={audio_metrics['channels']} "
            f"peak={audio_metrics['true_peak_dbtp']}dBTP cost=${true_cost_usd:.6f}",
            flush=True,
        )

        # Clean transient numpy arrays
        del latents, audio_np
        gc.collect()

        return {
            **build_compliance_metadata(),
            "cot": spec["cot"],
            "instrumental": is_inst,
            "instrumental_mode": instrumental_mode,
            "abc_score": abc_text,
            "score_status": score_status,
            "abc_score_chars": len(abc_text or ""),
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
            "peak_vram_mib": peak_vram_alloc_mib,
            "peak_vram_reserved_mib": peak_vram_res_mib,
            "peak_host_rss_gib": round(peak_rss_gib, 3),
            "duration_seconds": audio_metrics["duration_seconds"],
            "duration_ms": audio_metrics["duration_ms"],
            "requested_duration_seconds": spec["duration"],
            "abc_tokens": abc_out_toks,
            "semantic_tokens": sem_out_toks,
            "lm_tokens_per_sec": lm_tok_per_sec,
            "semantic_tokens_per_sec": sem_tok_per_sec,
            "projected_60s_seconds": projected_60s_s,
            "truncated": {"abc": bool(plan.truncated), "semantic": bool(semantic.truncated)},
            "audio_format": spec["audio_format"],
            "mime_type": AUDIO_FORMAT_MIME[spec["audio_format"]],
            "ffprobe": audio_metrics,
            "stages": {
                "infer_total_s": round(infer_total_s, 3),
                "abc_s": round(abc_s, 3),
                "semantic_s": round(sem_s, 3),
                "nar_s": round(nar_s, 3),
                "vae_s": round(vae_s, 3),
                "encode_s": round(encode_s, 3),
                "ffprobe_s": round(probe_s, 3),
            },
            "seed_used": int(spec["seed"]),
        }


# ---------------------------------------------------------------------------
# Tier-2 GPU Worker (YuE2MusicWorker)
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
    enable_memory_snapshot=ENABLE_GPU_SNAPSHOT,
    experimental_options={"enable_gpu_snapshot": ENABLE_GPU_SNAPSHOT},
    max_containers=5,
)
@modal.concurrent(max_inputs=1)
class YuE2MusicWorker:
    @modal.enter(snap=ENABLE_GPU_SNAPSHOT)
    def start_engine(self) -> None:
        t0 = time.perf_counter()
        weights_vol.reload()
        os.makedirs(OUTPUTS_DIR, exist_ok=True)
        os.makedirs(BENCH_DIR, exist_ok=True)
        self.engine = _YuE2Engine()
        self.enter_load_s = round(time.perf_counter() - t0, 3)
        self._cold_start_pending = True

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
            abc_score = stats.pop("abc_score", None)
            meta: Dict[str, Any] = {
                **build_compliance_metadata(),
                "cot": stats["cot"],
                "score_status": stats["score_status"],
                "duration_ms": stats["duration_ms"],
                "sample_rate": stats["ffprobe"]["sample_rate"],
                "channels": stats["ffprobe"]["channels"],
                "seed_used": stats["seed_used"],
            }
            if abc_score:
                meta["abc_score"] = abc_score

            rec = jobs_dict.get(job_id) or rec
            rec.update(
                {
                    "status": "completed",
                    "progress": 100,
                    "completed_at": int(time.time()),
                    "audio_format": audio_fmt,
                    "mime_type": stats["mime_type"],
                    "duration_seconds": stats["duration_seconds"],
                    "duration_ms": stats["duration_ms"],
                    "audio_url": (uploaded or {}).get("url") or f"/v1/audio/music/{job_id}/content",
                    "storage_key": (uploaded or {}).get("storage_key") or None,
                    "storage_backend": (uploaded or {}).get("storage_backend") or None,
                    "size_bytes": stats["ffprobe"]["size_bytes"],
                    "metadata": meta,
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
            print(f"[yue2] job={job_id} FAILED: {safe_err}", flush=True)
            return rec
        finally:
            ref_uri = str(spec.get("reference_audio") or spec.get("uploaded_input_uri") or "")
            if ref_uri and cleanup_uploaded_volume_input(ref_uri):
                try:
                    weights_vol.commit()
                except Exception:
                    pass

    @modal.method()
    def benchmark_case(self, case_name: str, payload: Dict[str, Any]) -> Dict[str, Any]:
        """Isolated real-machine benchmark saving audio & score.abc to /models/yue2-bench/."""
        t_call = time.perf_counter()
        weights_vol.reload()
        spec = normalize_music_spec(payload)
        safe_name = re.sub(r"[^A-Za-z0-9_-]+", "_", str(case_name or "probe"))[:64]
        out_file = Path(BENCH_DIR) / f"{safe_name}.{spec['audio_format']}"
        cold_s = float(getattr(self, "enter_load_s", 0.0)) if getattr(self, "_cold_start_pending", False) else 0.0
        self._cold_start_pending = False

        stats = self.engine.generate_to_file(spec, out_file, job_label=f"bench_{safe_name}")
        abc_score = stats.get("abc_score")
        abc_rel_path: Optional[str] = None
        if abc_score:
            abc_file = Path(BENCH_DIR) / f"{safe_name}.abc"
            abc_file.write_text(abc_score, encoding="utf-8")
            abc_rel_path = str(abc_file.relative_to(Path(WEIGHTS_ROOT)))
        weights_vol.commit()
        return {
            "case": safe_name,
            "cold_start_s": round(cold_s, 3),
            "enter_load_s": self.enter_load_s,
            "enable_gpu_snapshot": ENABLE_GPU_SNAPSHOT,
            "output_rel_path": str(out_file.relative_to(Path(WEIGHTS_ROOT))),
            "abc_rel_path": abc_rel_path,
            "abc_score_preview": (abc_score[:300] if abc_score else None),
            "rpc_wall_s": round(time.perf_counter() - t_call, 3),
            **{k: v for k, v in stats.items() if k != "abc_score"},
        }


# ---------------------------------------------------------------------------
# Tier-1 CPU FastAPI Gateway (web_app, zero GPU wake on /health & polling)
# ---------------------------------------------------------------------------


def _truncate_utf8(text: str, max_bytes: int) -> str:
    raw = text.encode("utf-8")
    if len(raw) <= max_bytes:
        return text
    return raw[:max_bytes].decode("utf-8", errors="ignore").rstrip()


def classify_abc_score(
    raw_abc: Optional[str],
    *,
    cot: str,
    include_abc_score: bool,
    plan_truncated: bool = False,
    max_bytes: int = MAX_ABC_BYTES,
) -> Tuple[str, Optional[str]]:
    if cot == "off" or not include_abc_score:
        return "disabled", None
    txt = raw_abc.strip() if isinstance(raw_abc, str) else ""
    if not txt:
        return "missing", None
    if "\x00" in txt:
        return "invalid", None
    lines = [ln.rstrip() for ln in txt.splitlines()]
    if any(ln.lstrip().startswith("%%") for ln in lines):
        return "invalid", None
    if not any(re.match(r"^K:\s*\S", ln.strip()) for ln in lines):
        return "invalid", None
    if plan_truncated or len(txt.encode("utf-8")) > max_bytes:
        clipped = _truncate_utf8(txt, max_bytes)
        return ("truncated", clipped) if clipped else ("invalid", None)
    body_lines = [ln.strip() for ln in lines if ln.strip() and not re.match(r"^[A-Za-z]:|%", ln.strip())]
    if not any("|" in ln and re.search(r"[A-Ga-gz]", ln) for ln in body_lines):
        return "invalid", None
    return "ready", txt


def _format_job_response(rec: Dict[str, Any]) -> Dict[str, Any]:
    job_id = str(rec["id"])
    status = str(rec.get("status") or "queued")
    audio_fmt = str(rec.get("audio_format") or "mp3")
    out: Dict[str, Any] = {
        "id": job_id,
        "object": "audio.music",
        "model": PUBLIC_MODEL_ID,
        "status": status,
        "progress": int(rec.get("progress") or 0),
        "created_at": int(rec.get("created_at") or int(time.time())),
        "audio_format": audio_fmt,
        "mime_type": str(rec.get("mime_type") or AUDIO_FORMAT_MIME.get(audio_fmt, "audio/mpeg")),
        "duration_seconds": rec.get("duration_seconds"),
        "duration_ms": rec.get("duration_ms"),
        "audio_url": (rec.get("audio_url") or f"/v1/audio/music/{job_id}/content") if status == "completed" else None,
        "metadata": rec.get("metadata") or build_compliance_metadata(),
        "usage": rec.get("usage"),
        "error": rec.get("error"),
    }
    if rec.get("storage_key"):
        out["storage_key"] = rec["storage_key"]
        out["storage_backend"] = rec.get("storage_backend") or "s3"
        out["size_bytes"] = rec.get("size_bytes") or 0
    if rec.get("completed_at") is not None:
        out["completed_at"] = int(rec["completed_at"])
    return out
