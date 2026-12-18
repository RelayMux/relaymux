    def upscale_mp4(
        self,
        src_mp4: Path,
        out_mp4: Path,
        *,
        mode: str = DEFAULT_MODE,
        target_short: int = 1440,
        max_long: int = MAX_OUTPUT_LONG_EDGE,
        color_correction: str = "wavelet",
        decode_every: int = DEFAULT_DECODE_EVERY,
        seed: int = 1,
        on_progress: Optional[Callable[[int], None]] = None,
    ) -> Dict[str, Any]:
        import psutil
        import torch
        from inference.preprocessing import TemporalVideoStream
        from inference.randomness import set_inference_seed

        t0 = time.perf_counter()
        meta = probe_video_metadata(src_mp4)
        if meta["duration_s"] > MAX_DURATION_SEC:
            raise ValueError(f"Input video duration {meta['duration_s']}s exceeds max limit {MAX_DURATION_SEC}s")
        if meta["nb_frames"] > MAX_FRAMES_HARD:
            raise ValueError(f"Input video has {meta['nb_frames']} frames (max {MAX_FRAMES_HARD})")

        out_w, out_h = compute_even_target_dims(meta["width"], meta["height"], target_short, max_long)
        pad_w, pad_h = ceil_multiple(out_w, 128), ceil_multiple(out_h, 128)
        decode_every = snap_decode_every(decode_every, default_val=DEFAULT_DECODE_EVERY)

        self._load_mode(mode, decode_every=decode_every, seed=seed)
        set_inference_seed(int(seed))

        if torch.cuda.is_available():
            torch.cuda.reset_peak_memory_stats()

        proc_ps = psutil.Process(os.getpid())
        peak_rss_gib = proc_ps.memory_info().rss / (1024**3)
        stop_mon = threading.Event()

        def _poll_rss() -> None:
            nonlocal peak_rss_gib
            while not stop_mon.is_set():
                try:
                    rss = proc_ps.memory_info().rss / (1024**3)
                    if rss > peak_rss_gib:
                        peak_rss_gib = rss
                except Exception:
                    pass
                stop_mon.wait(0.25)

        mon_thread = threading.Thread(target=_poll_rss, daemon=True)
        mon_thread.start()

        ref_queue = _RefFrameQueue()
        mux_writer = StreamingMp4MuxWriter(
            out_mp4=out_mp4,
            width=out_w,
            height=out_h,
            fps_expr=meta["fps_expr"],
            src_video_path=src_mp4,
            has_audio=bool(meta["has_audio"]),
            audio_codec=meta["audio_codec"],
            encoder=self.video_encoder,
        )
        seg_writer = _GpuWaveletNvencSegmentWriter(
            mux_writer=mux_writer,
            ref_queue=ref_queue,
            out_w=out_w,
            out_h=out_h,
            device=self.device,
            color_correction=color_correction,
            wavelet_levels=5,
            gpu_chunk_size=16,
            total_source_frames=max(1, int(meta["nb_frames"])),
            on_progress=on_progress,
        )

        chunk_frames = decode_every * 4
        input_stream = TemporalVideoStream(
            _iter_resized_padded_chunks(
                src_mp4,
                meta["width"],
                meta["height"],
                out_w,
                out_h,
                pad_w,
                pad_h,
                chunk_frames=chunk_frames,
                first_chunk_frames=chunk_frames + 1,
                device=self.device,
                ref_queue=ref_queue,
            ),
            compression=4,
            model_compression=4,
        )
        try:
            with torch.inference_mode():
                runner_out = self.pipeline.runner.run(
                    input_stream,
                    None,
                    segment_writer=seg_writer,
                )
            mux_writer.finalize()
        except Exception:
            mux_writer.abort()
            raise
        finally:
            input_stream.close()
            ref_queue.clear()
            stop_mon.set()
            mon_thread.join(timeout=2.0)
            gc.collect()
            if torch.cuda.is_available():
                torch.cuda.empty_cache()

        out_meta = probe_video_metadata(out_mp4)
        peak_vram_mib = (
            round(torch.cuda.max_memory_allocated() / (1024 * 1024), 1) if torch.cuda.is_available() else 0.0
        )
        gpu_seconds = round(time.perf_counter() - t0, 3)
        total_frames = int(input_stream.source_frames)
        # Protect per-second billing against high-FPS (e.g. 60fps) inputs
        effective_billing_seconds = round(max(float(meta["duration_s"]), float(total_frames) / 24.0), 2)

        return {
            "gpu_seconds": gpu_seconds,
            "duration_seconds": round(float(meta["duration_s"]), 2),
            "effective_billing_seconds": effective_billing_seconds,
            "input_frames": total_frames,
            "output_frames": int(out_meta["nb_frames"]),
            "fps": meta["fps"],
            "input_size": f"{meta['width']}x{meta['height']}",
            "output_size": f"{out_meta['width']}x{out_meta['height']}",
            "padded_infer_size": f"{pad_w}x{pad_h}",
            "video_bitrate_kbps": out_meta["video_bitrate_kbps"],
            "has_audio": out_meta["has_audio"],
            "audio_codec": out_meta["audio_codec"],
            "mode": mode,
            "attention_mode": self.attn_kernel,
            "decode_every": decode_every,
            "tiny_decoder_mode": runner_out.metadata.get("tiny_decoder_execution_mode"),
            "video_encoder": self.video_encoder,
            "color_correction": color_correction,
            "gpu_wavelet_and_pack_s": round(seg_writer.color_and_pack_s, 3),
            "nvenc_write_s": round(seg_writer.nvenc_write_s, 3),
            "peak_vram_mib": peak_vram_mib,
            "peak_host_rss_gib": round(peak_rss_gib, 2),
        }


# ---------------------------------------------------------------------------
# Tier-2 GPU Worker (FlashVSRVideoWorker)
# ---------------------------------------------------------------------------


@app.cls(
    image=gpu_image,
    gpu=GPU_SPEC,
    cpu=WORKER_CPU,
    memory=WORKER_MEMORY_MIB,
    volumes={WEIGHTS_ROOT: weights_vol},
    secrets=[auth_secret],
    scaledown_window=SCALEDOWN_WINDOW,
    timeout=900,
    enable_memory_snapshot=ENABLE_GPU_SNAPSHOT,
    experimental_options={"enable_gpu_snapshot": ENABLE_GPU_SNAPSHOT},
    max_containers=5,
)
@modal.concurrent(max_inputs=1)
class FlashVSRVideoWorker:
    @modal.enter(snap=ENABLE_GPU_SNAPSHOT)
    def start_engine(self) -> None:
        t0 = time.perf_counter()
        weights_vol.reload()
        os.makedirs(OUTPUTS_DIR, exist_ok=True)
        self.engine = _FlashVSREngine(initial_mode=DEFAULT_MODE)
        self.warmup_s = self.engine.warmup_triton_shapes() if ENABLE_GPU_SNAPSHOT else 0.0
        self.enter_load_s = round(time.perf_counter() - t0, 3)
        self._cold_start_pending = True
        print(
            f"[flashvsr-video] Worker READY in {self.enter_load_s:.2f}s (warmup={self.warmup_s:.2f}s, "
            f"snap={ENABLE_GPU_SNAPSHOT}, gpu={self.engine.gpu_name} {self.engine.total_vram_gib}GiB, "
            f"mode={DEFAULT_MODE}, attn={self.engine.attn_kernel}, enc={self.engine.video_encoder})",
            flush=True,
        )

    @modal.method()
    def upscale_video(self, job_id: str, spec: Dict[str, Any]) -> Dict[str, Any]:
        rec = jobs_dict.get(job_id) or {
            "id": job_id,
            "object": "video",
            "model": PUBLIC_MODEL_ID,
            "seconds": str(spec.get("seconds", 6)),
            "resolution": str(spec.get("resolution_label", "2k")),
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

        in_dir = Path(f"/tmp/fvsr_in_{job_id}")
        staged_dir = Path(INPUTS_DIR) / job_id
        out_mp4 = Path(OUTPUTS_DIR) / f"{job_id}.mp4"

        def _update_prog(pct: int) -> None:
            cur = jobs_dict.get(job_id)
            if isinstance(cur, dict) and cur.get("status") == "in_progress":
                cur["progress"] = max(int(cur.get("progress", 5)), min(96, int(pct)))
                jobs_dict[job_id] = cur

        try:
            if spec.get("uses_staged_inputs") or str(spec.get("video_src") or "").startswith("volume://"):
                weights_vol.reload()

            src_mp4 = materialize_video_input(str(spec["video_src"]), in_dir, "source")
            _update_prog(10)

            stats = self.engine.upscale_mp4(
                src_mp4,
                out_mp4,
                mode=str(spec.get("mode") or DEFAULT_MODE),
                target_short=int(spec["target_short"]),
                max_long=int(spec["max_long"]),
                color_correction=str(spec.get("color_correction") or "wavelet"),
                decode_every=int(spec.get("decode_every") or DEFAULT_DECODE_EVERY),
                seed=int(spec.get("seed", 1)),
                on_progress=_update_prog,
            )

            uploaded_url = None
            upload_slots = spec.get("output_upload_urls")
            if isinstance(upload_slots, list) and upload_slots:
                uploaded_url = _upload_to_presigned_url(out_mp4, upload_slots[0])

            weights_vol.commit()
            rec = jobs_dict.get(job_id) or rec
            rec.update(
                {
                    "status": "completed",
                    "progress": 100,
                    "seconds": str(max(1, int(round(stats["duration_seconds"])))),
                    "resolution": str(spec["resolution_label"]),
                    "completed_at": int(time.time()),
                    "video_url": uploaded_url or f"/v1/videos/{job_id}/content",
                    "usage": {
                        **stats,
                        "cold_start_seconds": round(cold_s, 3),
                        "quality_tier": spec.get("mode") or DEFAULT_MODE,
                    },
                    "error": None,
                }
            )
            jobs_dict[job_id] = rec
            print(
                f"[flashvsr-video] job={job_id} {stats['input_size']}->{stats['output_size']} "
                f"{stats['input_frames']}f@{stats['fps']}fps mode={stats['mode']} attn={stats['attention_mode']} "
                f"enc={stats['video_encoder']} done in {stats['gpu_seconds']:.2f}s "
                f"(vram={stats['peak_vram_mib']:.0f}MiB, rss={stats['peak_host_rss_gib']:.2f}GiB)",
                flush=True,
            )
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
            print(f"[flashvsr-video] job={job_id} FAILED: {safe_err}", flush=True)
            return rec
        finally:
            shutil.rmtree(in_dir, ignore_errors=True)
            vol_dirty = False
            if staged_dir.exists():
                shutil.rmtree(staged_dir, ignore_errors=True)
                vol_dirty = True
            if cleanup_uploaded_volume_input(str(spec.get("video_src") or "")):
                vol_dirty = True
            if vol_dirty:
                try:
                    weights_vol.commit()
                except Exception:
                    pass

    @modal.method()
    def self_test_volume_clip(
        self,
        rel_clip_path: str,
        resolution: str = "2k",
        mode: str = "turbo",
        decode_every: int = DEFAULT_DECODE_EVERY,
        color_correction: str = "wavelet",
    ) -> Dict[str, Any]:
        """Run isolated E2E verification on a clip inside relaymux-shared-models."""
        weights_vol.reload()
        src = (Path(WEIGHTS_ROOT) / rel_clip_path.lstrip("/")).resolve()
        if not src.is_relative_to(Path(WEIGHTS_ROOT).resolve()) or not src.is_file():
            raise ValueError(f"Clip not found in volume: {rel_clip_path}")
        target_short, max_long, res_label = resolve_target_resolution(resolution)
        out_dir = Path("/models/seedvr2-video-bench/opt_v2/flashvsr_prod_verify")
        out_dir.mkdir(parents=True, exist_ok=True)
        out_mp4 = out_dir / f"prod_{mode}_{res_label}_de{decode_every}_{src.stem}.mp4"
        stats = self.engine.upscale_mp4(
            src,
            out_mp4,
            mode=resolve_flashvsr_mode(mode),
            target_short=target_short,
            max_long=max_long,
            color_correction=normalize_color_correction(color_correction),
            decode_every=decode_every,
            seed=42,
        )
        weights_vol.commit()
        rate = compute_true_container_rate_usd_per_sec()
        cost_usd = stats["gpu_seconds"] * rate
        return json.loads(
            json.dumps(
                {
                    "gpu_name": self.engine.gpu_name,
                    "gpu_spec": GPU_SPEC,
                    "cpu": WORKER_CPU,
                    "memory_mib": WORKER_MEMORY_MIB,
                    "enable_gpu_snapshot": ENABLE_GPU_SNAPSHOT,
                    "enter_load_s": self.enter_load_s,
                    "warmup_s": self.warmup_s,
                    "resolution_label": res_label,
                    "output_rel_path": str(out_mp4.relative_to(Path(WEIGHTS_ROOT))),
                    "container_rate_usd_per_sec": rate,
                    "total_cost_usd": round(cost_usd, 6),
                    "total_cost_cny": round(cost_usd * 7.2, 4),
                    "cost_cny_per_vid_sec_nominal_5s": round((cost_usd / 5.0) * 7.2, 4),
                    "cost_cny_per_vid_sec_actual": round((cost_usd / max(0.1, stats["duration_seconds"])) * 7.2, 4),
                    **stats,
                }
            )
        )


# ---------------------------------------------------------------------------
# Tier-1 CPU FastAPI Gateway (web_app, zero GPU wake on /health & polling)
# ---------------------------------------------------------------------------


def _format_job_response(rec: Dict[str, Any]) -> Dict[str, Any]:
    job_id = str(rec["id"])
    status = str(rec.get("status") or "queued")
    out: Dict[str, Any] = {
        "id": job_id,
        "object": "video",
        "model": PUBLIC_MODEL_ID,
        "status": status,
        "progress": int(rec.get("progress") or 0),
        "seconds": str(rec.get("seconds") or "6"),
        "resolution": str(rec.get("resolution") or "2k"),
        "created_at": int(rec.get("created_at") or int(time.time())),
        "video_url": (rec.get("video_url") or f"/v1/videos/{job_id}/content") if status == "completed" else None,
        "usage": rec.get("usage"),
        "error": rec.get("error"),
    }
    if rec.get("completed_at") is not None:
        out["completed_at"] = int(rec["completed_at"])
    return out
