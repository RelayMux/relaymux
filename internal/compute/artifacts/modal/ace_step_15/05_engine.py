# ---------------------------------------------------------------------------
# ACE-Step 1.5 GPU Engine Wrapper (Single-Tier 4B XL-Turbo, Strict CUDA + BF16)
# ---------------------------------------------------------------------------


class _AceStep15Engine:
    def __init__(self) -> None:
        import torch

        if not torch.cuda.is_available():
            raise RuntimeError("CUDA is not available in AceStep15Worker; refusing silent CPU fallback")

        import acestep
        from acestep.handler import AceStepHandler
        from acestep.llm_inference import LLMHandler

        assert_real_module(acestep, "acestep")
        if LM_BACKEND == "vllm":
            import nanovllm

            assert_real_module(nanovllm, "nanovllm")

        assert_weights_prepopulated(WEIGHTS_DIR)

        props = torch.cuda.get_device_properties(0)
        self.gpu_name = str(props.name)
        self.sm_capability = f"{props.major}.{props.minor}"
        self.total_vram_gib = round(props.total_memory / (1024.0 ** 3), 2)
        if props.major < 8:
            raise RuntimeError(f"GPU {self.gpu_name} (SM {self.sm_capability}) lacks native BF16 support")

        self.dit_handler = AceStepHandler()
        self.llm_handler = LLMHandler()
        self.attn_impl = ""

        # Forbid GPU-side auto-downloads structurally
        self.dit_handler._ensure_models_present = lambda **kw: (
            assert_weights_prepopulated(kw["checkpoint_path"]) or None
        )

        t0 = time.perf_counter()
        status_msg, ok = self.dit_handler.initialize_service(
            project_root=ACESTEP_CODE_DIR,
            config_path=DIT_CONFIG_PATH,
            device="cuda",
            use_flash_attention=True,
            compile_model=False,
            offload_to_cpu=False,
            offload_dit_to_cpu=False,
            quantization=None,
            use_mlx_dit=False,
        )
        if not ok or self.dit_handler.model is None:
            raise RuntimeError(f"ACE-Step DiT initialize_service failed ({DIT_CONFIG_PATH}): {status_msg}")
        self.attn_impl = str(getattr(self.dit_handler.config, "_attn_implementation", "sdpa"))
        assert_no_silent_cpu_downgrade(
            dit_device=str(self.dit_handler.device),
            dit_dtype=self.dit_handler.dtype,
            offload_to_cpu=bool(self.dit_handler.offload_to_cpu),
            offload_dit_to_cpu=bool(self.dit_handler.offload_dit_to_cpu),
            attn_impl=self.attn_impl,
            cuda_available=torch.cuda.is_available(),
        )
        self.dit_load_s = round(time.perf_counter() - t0, 3)
        self.lm_load_s = 0.0
        self.lm_ready = False

        # Pre-load 5Hz LM tokenizer + constrained decoding FSM inside the snapshotted phase
        # (~44s one-time CPU work frozen into Modal GPU Snapshot).
        t_tok0 = time.perf_counter()
        lm_full_path = os.path.join(WEIGHTS_DIR, DEFAULT_LM_MODEL)
        from transformers import AutoTokenizer
        from acestep.constrained_logits_processor import MetadataConstrainedLogitsProcessor

        self._preloaded_lm_tokenizer = AutoTokenizer.from_pretrained(lm_full_path)
        self._preloaded_constrained_processor = MetadataConstrainedLogitsProcessor(
            self._preloaded_lm_tokenizer,
            max_duration=int(MAX_DURATION_SEC),
        )
        self.lm_tok_load_s = round(time.perf_counter() - t_tok0, 3)
        vram_alloc, vram_res = _get_cuda_vram_mib()
        print(
            f"[ace-step-1.5][snap_ready] gpu={self.gpu_name} (SM {self.sm_capability}, {self.total_vram_gib}GiB) "
            f"model_variant={DIT_CONFIG_PATH} attn={self.attn_impl} dit_load={self.dit_load_s:.2f}s "
            f"lm_tok_fsm_load={self.lm_tok_load_s:.2f}s vram_alloc={vram_alloc:.0f}MiB vram_res={vram_res:.0f}MiB "
            f"host_rss={_get_host_rss_gib():.2f}GiB",
            flush=True,
        )

    def init_lm_runtime(self) -> float:
        """Initialize nano-vllm 5Hz LM with CUDA Graphs enabled (runs post-snapshot in @modal.enter(snap=False))."""
        if self.lm_ready and self.llm_handler.llm_initialized:
            return 0.0
        import torch

        t1 = time.perf_counter()
        lm_full_path = os.path.join(WEIGHTS_DIR, DEFAULT_LM_MODEL)
        self.llm_handler.device = "cuda"
        self.llm_handler.dtype = torch.bfloat16
        self.llm_handler.offload_to_cpu = False
        self.llm_handler._lm_full_model_path = lm_full_path
        self.llm_handler.llm_tokenizer = self._preloaded_lm_tokenizer
        self.llm_handler.constrained_processor = self._preloaded_constrained_processor

        if LM_BACKEND == "vllm":
            # Native adaptive KV budget (~1.2 GiB KV cache = ~11k tokens on L4 24GB) + CUDA Graphs (enforce_eager=False)
            lm_status = self.llm_handler._initialize_5hz_lm_vllm(
                lm_full_path,
                enforce_eager=False,
                has_triton=True,
            )
            if not self.llm_handler.llm_initialized:
                raise RuntimeError(f"5Hz LM nano-vllm failed to initialize: {lm_status}")
        else:
            lm_status, lm_ok = self.llm_handler.initialize(
                checkpoint_dir=WEIGHTS_DIR,
                lm_model_path=DEFAULT_LM_MODEL,
                backend=LM_BACKEND,
                device="cuda",
                offload_to_cpu=False,
                dtype=torch.bfloat16,
            )
            if not lm_ok or not self.llm_handler.llm_initialized:
                raise RuntimeError(f"5Hz LM failed to initialize: {lm_status}")

        self.lm_load_s = round(time.perf_counter() - t1, 3)
        self.lm_ready = True
        assert_no_silent_cpu_downgrade(
            dit_device=str(self.dit_handler.device),
            dit_dtype=self.dit_handler.dtype,
            offload_to_cpu=bool(self.dit_handler.offload_to_cpu),
            offload_dit_to_cpu=bool(self.dit_handler.offload_dit_to_cpu),
            attn_impl=self.attn_impl,
            lm_device=str(self.llm_handler.device),
            lm_offload_to_cpu=bool(self.llm_handler.offload_to_cpu),
            cuda_available=torch.cuda.is_available(),
        )
        vram_alloc, vram_res = _get_cuda_vram_mib()
        print(
            f"[ace-step-1.5][lm_ready] lm_backend={self.llm_handler.llm_backend} cudagraph=True "
            f"lm_load={self.lm_load_s:.2f}s vram_alloc={vram_alloc:.0f}MiB vram_res={vram_res:.0f}MiB "
            f"host_rss={_get_host_rss_gib():.2f}GiB",
            flush=True,
        )
        return self.lm_load_s

    def generate_to_file(
        self,
        spec: Dict[str, Any],
        out_path: Path,
        *,
        job_label: str = "job",
        on_progress: Optional[Callable[[int], None]] = None,
    ) -> Dict[str, Any]:
        import torch
        from acestep.inference import GenerationConfig, GenerationParams, generate_music

        stage = {"name": "prepare"}

        def _set_stage(name: str, pct: Optional[int] = None) -> None:
            stage["name"] = name
            if pct is not None and on_progress is not None:
                on_progress(pct)

        torch.cuda.reset_peak_memory_stats()
        t_wall_start = time.perf_counter()
        peak_rss_gib = _get_peak_host_rss_gib()

        safe_label = re.sub(r"[^A-Za-z0-9_-]+", "_", str(job_label or "job"))[:64] or "job"
        ref_work_dir = Path("/tmp") / f"ace_step_ref_{safe_label}"
        ref_info: Optional[Dict[str, Any]] = None
        ref_prep_s = 0.0
        dit_swap_s = 0.0

        try:
            if spec.get("reference_audio"):
                _set_stage("prepare_reference_audio", 8)
                t_ref0 = time.perf_counter()
                ref_info = prepare_reference_audio_wav(
                    str(spec["reference_audio"]),
                    ref_work_dir,
                    inputs_root=INPUTS_DIR,
                    max_duration_sec=MAX_REF_AUDIO_DURATION_SEC,
                )
                ref_prep_s = time.perf_counter() - t_ref0

            effective_timeout_dur = float(spec["duration"])
            if ref_info is not None and spec.get("reference_mode") in COVER_REFERENCE_MODES:
                effective_timeout_dur = max(effective_timeout_dur, float(ref_info["duration_seconds"]))

            with _InferenceWatchdog(
                job_label=job_label,
                stage_getter=lambda: stage["name"],
                timeout_sec=compute_inference_hard_timeout_sec(effective_timeout_dur),
                heartbeat_sec=HEARTBEAT_INTERVAL_SEC,
            ):
                _set_stage("infer_lm_and_dit", 20)
                gen_kwargs = build_generation_params_kwargs(
                    spec,
                    ref_wav_path=ref_info["wav_path"] if ref_info is not None else None,
                )
                gen_params = GenerationParams(**gen_kwargs)
                gen_config = GenerationConfig(
                    batch_size=1,
                    use_random_seed=(int(spec["seed"]) < 0),
                    seeds=None if int(spec["seed"]) < 0 else [int(spec["seed"])],
                    audio_format="wav",
                )

                t_gen0 = time.perf_counter()
                result = generate_music(
                    self.dit_handler,
                    self.llm_handler,
                    gen_params,
                    gen_config,
                    save_dir=None,
                )
                torch.cuda.synchronize()
                infer_total_s = time.perf_counter() - t_gen0
                peak_rss_gib = max(peak_rss_gib, _get_peak_host_rss_gib())

                if not result.success or not result.audios:
                    raise RuntimeError(result.error or result.status_message or "ACE-Step generate_music returned empty audio")

                audio_item = result.audios[0]
                tensor = audio_item.get("tensor")
                if tensor is None:
                    raise RuntimeError("ACE-Step output missing audio tensor")
                sr = int(audio_item.get("sample_rate") or SAMPLE_RATE)

                _set_stage("encode_audio", 85)
                t_enc0 = time.perf_counter()
                encode_audio_file(tensor.detach().cpu().float().numpy(), sr, out_path, spec["audio_format"])
                encode_s = time.perf_counter() - t_enc0

                _set_stage("ffprobe", 93)
                t_probe0 = time.perf_counter()
                audio_metrics = probe_audio_metrics(out_path)
                probe_s = time.perf_counter() - t_probe0
                peak_rss_gib = max(peak_rss_gib, _get_peak_host_rss_gib())
        finally:
            shutil.rmtree(ref_work_dir, ignore_errors=True)

        wall_s = time.perf_counter() - t_wall_start
        peak_vram_alloc_mib = round(torch.cuda.max_memory_allocated() / (1024.0 * 1024.0), 1)
        peak_vram_res_mib = round(torch.cuda.max_memory_reserved() / (1024.0 * 1024.0), 1)

        raw_tc = (result.extra_outputs or {}).get("time_costs") or {}
        lm_s = round(float(raw_tc.get("lm_total_time", raw_tc.get("lm_time", 0.0)) or 0.0), 3)
        dit_s = round(float(raw_tc.get("dit_diffusion_time_cost", raw_tc.get("diffusion_time_cost", 0.0)) or 0.0), 3)
        vae_s = round(float(raw_tc.get("dit_vae_decode_time_cost", raw_tc.get("vae_decode_time_cost", 0.0)) or 0.0), 3)

        rate_usd = compute_true_container_rate_usd_per_sec()
        true_cost_usd = round(wall_s * rate_usd, 6)
        ref_mode_used = spec.get("reference_mode") if ref_info is not None else None
        is_cover_used = ref_mode_used in COVER_REFERENCE_MODES
        ref_tag = (
            f" ref_mode={ref_mode_used}"
            + (
                f"(task={gen_kwargs['task_type']},strength={gen_kwargs['audio_cover_strength']},noise={gen_kwargs['cover_noise_strength']})"
                if is_cover_used
                else f"(thinking={bool(gen_kwargs.get('thinking'))},acs={gen_kwargs.get('audio_cover_strength')})"
            )
            if ref_info is not None
            else f" expand_prompt={bool(gen_kwargs.get('use_cot_caption'))}"
        )

        print(
            f"[ace-step-1.5][done] job={job_label} variant={DIT_CONFIG_PATH}{ref_tag} dur={audio_metrics['duration_seconds']}s "
            f"wall={wall_s:.2f}s (ref={ref_prep_s:.2f}s swap={dit_swap_s:.2f}s infer={infer_total_s:.2f}s "
            f"[lm={lm_s:.2f}s dit={dit_s:.2f}s vae={vae_s:.2f}s] enc={encode_s:.2f}s) "
            f"vram_peak={peak_vram_alloc_mib:.0f}/{peak_vram_res_mib:.0f}MiB rss_peak={peak_rss_gib:.2f}GiB "
            f"sr={audio_metrics['sample_rate']}Hz ch={audio_metrics['channels']} "
            f"peak={audio_metrics['true_peak_dbtp']}dBTP cost=${true_cost_usd:.6f}",
            flush=True,
        )

        return {
            "model_variant": DIT_CONFIG_PATH,
            "dit_params": DIT_PARAMS_LABEL,
            "task_type": gen_kwargs["task_type"],
            "lm_model": DEFAULT_LM_MODEL,
            "lm_backend": str(self.llm_handler.llm_backend),
            "attn_impl": self.attn_impl,
            "gpu_name": self.gpu_name,
            "gpu_spec": GPU_SPEC,
            "container_cpu": WORKER_CPU,
            "container_memory_mib": WORKER_MEMORY_MIB,
            "container_rate_usd_per_sec": rate_usd,
            "gpu_seconds": round(wall_s, 3),
            "wall_s": round(wall_s, 3),
            "true_container_cost_usd": true_cost_usd,
            "upstream_cost_usd": true_cost_usd,
            "true_container_cost_cny": round(true_cost_usd * 7.2, 5),
            "peak_vram_mib": peak_vram_alloc_mib,
            "peak_vram_reserved_mib": peak_vram_res_mib,
            "peak_host_rss_gib": round(peak_rss_gib, 3),
            "duration_seconds": audio_metrics["duration_seconds"],
            "requested_duration_seconds": spec["duration"],
            "audio_format": spec["audio_format"],
            "mime_type": AUDIO_FORMAT_MIME[spec["audio_format"]],
            "reference_mode": ref_mode_used,
            "audio_cover_strength": (
                gen_kwargs.get("audio_cover_strength") if ref_info is not None else None
            ),
            "cover_noise_strength": (
                gen_kwargs.get("cover_noise_strength") if is_cover_used else None
            ),
            "thinking_used": bool(gen_kwargs.get("thinking")),
            "use_cot_caption": bool(gen_kwargs.get("use_cot_caption")),
            "reference_duration_seconds": ref_info["duration_seconds"] if ref_info is not None else None,
            "ffprobe": audio_metrics,
            "stages": {
                "ref_prep_s": round(ref_prep_s, 3),
                "dit_swap_s": round(dit_swap_s, 3),
                "infer_total_s": round(infer_total_s, 3),
                "lm_s": lm_s,
                "dit_s": dit_s,
                "vae_s": vae_s,
                "encode_s": round(encode_s, 3),
                "ffprobe_s": round(probe_s, 3),
                "raw_time_costs": {k: round(float(v), 3) for k, v in raw_tc.items() if isinstance(v, (int, float))},
            },
            "seed_used": (audio_item.get("params") or {}).get("seed", spec["seed"]),
        }


# ---------------------------------------------------------------------------
# Tier-2 GPU Worker (AceStep15Worker)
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
)
@modal.concurrent(max_inputs=1)
class AceStep15Worker:
    @modal.enter(snap=ENABLE_GPU_SNAPSHOT)
    def start_engine(self) -> None:
        t0 = time.perf_counter()
        weights_vol.reload()
        os.makedirs(OUTPUTS_DIR, exist_ok=True)
        os.makedirs(INPUTS_DIR, exist_ok=True)
        os.makedirs(BENCH_DIR, exist_ok=True)
        self.engine = _AceStep15Engine()
        self.snap_load_s = round(time.perf_counter() - t0, 3)

    @modal.enter(snap=False)
    def activate_lm_runtime(self) -> None:
        t0 = time.perf_counter()
        self.engine.init_lm_runtime()
        self.post_snap_load_s = round(time.perf_counter() - t0, 3)
        self.enter_load_s = round(float(getattr(self, "snap_load_s", 0.0)) + self.post_snap_load_s, 3)
        self._cold_start_pending = True
        print(
            f"[ace-step-1.5] Worker READY (snap_load={self.snap_load_s:.2f}s post_snap_lm={self.post_snap_load_s:.2f}s "
            f"snap={ENABLE_GPU_SNAPSHOT}, gpu={self.engine.gpu_name} {self.engine.total_vram_gib}GiB, "
            f"model_variant={DIT_CONFIG_PATH}, lm={DEFAULT_LM_MODEL}/{self.engine.llm_handler.llm_backend})",
            flush=True,
        )

    @modal.method()
    def generate_music_job(self, job_id: str, spec: Dict[str, Any]) -> Dict[str, Any]:
        rec = jobs_dict.get(job_id) or {
            "id": job_id,
            "object": "audio.music",
            "model": PUBLIC_MODEL_ID,
            "created_at": int(time.time()),
        }
        has_ref = bool(spec.get("reference_audio"))
        ref_uri = str(spec.get("reference_audio") or "")
        if rec.get("status") == "cancelled":
            if has_ref:
                weights_vol.reload()
                cleaned_cancel = cleanup_staged_reference(job_id) or cleanup_uploaded_volume_input(ref_uri)
                if cleaned_cancel:
                    weights_vol.commit()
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

        staged_cleaned = False
        try:
            if has_ref:
                weights_vol.reload()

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

            if has_ref:
                staged_cleaned = cleanup_staged_reference(job_id) or cleanup_uploaded_volume_input(ref_uri)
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
                    "usage": {
                        **stats,
                        "cold_start_seconds": round(cold_s, 3),
                        "snap_load_seconds": round(float(getattr(self, "snap_load_s", 0.0)), 3),
                        "post_snap_load_seconds": round(float(getattr(self, "post_snap_load_s", 0.0)), 3),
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
            print(f"[ace-step-1.5] job={job_id} FAILED: {safe_err}", flush=True)
            return rec
        finally:
            if has_ref and not staged_cleaned:
                cleaned_fin = cleanup_staged_reference(job_id) or cleanup_uploaded_volume_input(ref_uri)
                if cleaned_fin:
                    try:
                        weights_vol.commit()
                    except Exception:
                        pass

    @modal.method()
    def benchmark_case(self, case_name: str, payload: Dict[str, Any]) -> Dict[str, Any]:
        """Isolated real-machine benchmark case saving audio to /models/ace-step-1.5-bench/."""
        t_call = time.perf_counter()
        weights_vol.reload()
        spec = normalize_music_spec(payload)
        safe_name = re.sub(r"[^A-Za-z0-9_-]+", "_", str(case_name or "probe"))[:64]
        out_file = Path(BENCH_DIR) / f"{safe_name}.{spec['audio_format']}"
        cold_s = float(getattr(self, "enter_load_s", 0.0)) if getattr(self, "_cold_start_pending", False) else 0.0
        self._cold_start_pending = False

        stats = self.engine.generate_to_file(spec, out_file, job_label=f"bench_{safe_name}")
        weights_vol.commit()
        return {
            "case": safe_name,
            "cold_start_s": round(cold_s, 3),
            "enter_load_s": self.enter_load_s,
            "enable_gpu_snapshot": ENABLE_GPU_SNAPSHOT,
            "output_rel_path": str(out_file.relative_to(Path(WEIGHTS_ROOT))),
            "rpc_wall_s": round(time.perf_counter() - t_call, 3),
            **stats,
        }
