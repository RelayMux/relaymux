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
    max_containers=4,
    timeout=WORKER_TIMEOUT,
)
@modal.concurrent(max_inputs=1)
class TBDubLipSyncWorker:
    @modal.enter(snap=ENABLE_GPU_SNAPSHOT)
    def start_engine(self) -> None:
        import torch

        t0 = time.perf_counter()
        weights_vol.reload()
        os.makedirs(OUTPUTS_DIR, exist_ok=True)
        if not torch.cuda.is_available():
            raise RuntimeError("CUDA is unavailable in TBDubLipSyncWorker; refusing silent CPU fallback")

        self.verified = assert_weights_prepopulated(WEIGHTS_DIR, require_teacher=False)
        props = torch.cuda.get_device_properties(0)
        self.gpu_name = str(props.name)
        self.total_vram_gib = round(props.total_memory / (1024.0 ** 3), 2)

        # Warm the default 2-step Student pipeline inside GPU Snapshot for fast cold start.
        if "/opt/tbdub" not in sys.path:
            sys.path.insert(0, "/opt/tbdub")
        import inference as tbdub_inf

        self.tbdub_inf = tbdub_inf
        self.loaded_mode: Optional[str] = None
        self.loaded_offload: Optional[bool] = None
        self.pipeline = None
        self.prompt_embedding = None
        self._ensure_pipeline_loaded(mode="student", cpu_offload=False)

        torch.cuda.synchronize()
        self.load_s = round(time.perf_counter() - t0, 3)
        self._cold_start_pending = True
        v_alloc, v_res = _get_cuda_vram_mib()
        print(
            f"[tbdub][ready] gpu={self.gpu_name} ({self.total_vram_gib}GiB) "
            f"mode={self.loaded_mode} teacher_ready={self.verified['teacher_ready']} "
            f"load={self.load_s:.2f}s vram_alloc={v_alloc:.0f}MiB vram_res={v_res:.0f}MiB",
            flush=True,
        )

    def _ensure_pipeline_loaded(self, *, mode: str, cpu_offload: bool) -> None:
        import torch

        if self.pipeline is not None and self.loaded_mode == mode and self.loaded_offload == cpu_offload:
            return
        if mode == "teacher":
            assert_weights_prepopulated(WEIGHTS_DIR, require_teacher=True)

        # Release previous variant before loading the requested variant to keep peak VRAM clean.
        if self.pipeline is not None:
            self.pipeline = None
            self.prompt_embedding = None
            gc.collect()
            torch.cuda.empty_cache()

        argv = [
            "--video", "/dev/null",
            "--audio", "/dev/null",
            "--checkpoint-dir", WEIGHTS_DIR,
            "--inference-mode", mode,
        ]
        if cpu_offload:
            argv.append("--cpu-offload")
        args = self.tbdub_inf.parse_args(argv)
        self.pipeline, self.prompt_embedding = self.tbdub_inf.build_pipeline(args)
        self.loaded_mode = mode
        self.loaded_offload = cpu_offload

    def _run_tbdub_on_clip(
        self,
        video_path: Path,
        audio_path: Path,
        out_dir: Path,
        sample_name: str,
        spec: Dict[str, Any],
    ) -> Path:
        mode = str(spec["inference_mode"])
        self._ensure_pipeline_loaded(mode=mode, cpu_offload=bool(spec.get("cpu_offload", False)))

        argv = [
            "--video", str(video_path),
            "--audio", str(audio_path),
            "--checkpoint-dir", WEIGHTS_DIR,
            "--inference-mode", mode,
            "--sigma-shift", str(spec["sigma_shift"]),
            "--seed", str(spec["seed"]),
            "--sample-name", sample_name,
            "--output-dir", str(out_dir),
        ]
        if mode == "student":
            argv += ["--num-student-steps", str(spec["num_steps"])]
            if not spec.get("student_first_clip_padding", True):
                argv.append("--no-student-first-clip-padding")
        else:
            argv += [
                "--num-inference-steps", str(spec["num_steps"]),
                "--ref-cfg-scale", str(spec["ref_cfg_scale"]),
                "--audio-cfg-scale", str(spec["audio_cfg_scale"]),
            ]
        argv.append("--motion-from-latents" if spec.get("motion_from_latents", mode == "student") else "--no-motion-from-latents")
        if spec.get("per_chunk_audio"):
            argv.append("--per-chunk-audio")
        if spec.get("cropped_input"):
            argv.append("--cropped-input")
        if spec.get("cpu_offload"):
            argv.append("--cpu-offload")

        args = self.tbdub_inf.parse_args(argv)
        args.video = str(video_path)
        args.audio = str(audio_path)
        sample = (
            self.tbdub_inf.load_cropped_inputs(args.video, args.audio)
            if args.cropped_input
            else self.tbdub_inf.preprocess_inputs(args.video, args.audio, args)
        )
        return Path(self.tbdub_inf.run_inference(self.pipeline, self.prompt_embedding, sample, sample_name, args))

    @modal.method()
    def lipsync_video_job(self, job_id: str, spec: Dict[str, Any]) -> Dict[str, Any]:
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

        weights_vol.reload()
        tmp_root = Path(tempfile.mkdtemp(prefix=f"tbdub_{job_id}_"))
        try:
            stage["name"] = "prepare_inputs"
            if spec.get("source_video_uri"):
                src_video = _resolve_volume_path(spec["source_video_uri"])
            else:
                src_video = tmp_root / "source.mp4"
                src_video.write_bytes(_decode_inline_b64(spec["source_video_b64"], MAX_INLINE_VIDEO_BYTES, "source_video_b64"))

            vinfo = _probe_video_info(src_video)
            if vinfo["duration_s"] <= 0.1 or vinfo["duration_s"] > MAX_VIDEO_DURATION_SEC:
                raise ValueError(f"Video duration {vinfo['duration_s']}s outside supported range (0.1s..{MAX_VIDEO_DURATION_SEC}s)")

            # Normalize source video to 25fps H.264 for deterministic frame-accurate slicing/concat.
            norm_video = tmp_root / "source_25fps.mp4"
            subprocess.run(
                [
                    "ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
                    "-i", str(src_video),
                    "-r", "25", "-c:v", "libx264", "-crf", str(spec["output_crf"]),
                    "-preset", "fast", "-pix_fmt", "yuv420p", "-an",
                    str(norm_video),
                ],
                check=True,
                capture_output=True,
            )

            # Prepare both 48kHz mastering audio (for final mux) and 16kHz mono WAV (for HuBERT/TBDub).
            raw_audio = tmp_root / "driving_raw"
            if spec.get("driving_audio_uri"):
                raw_audio = _resolve_volume_path(spec["driving_audio_uri"])
            elif spec.get("driving_audio_b64"):
                raw_audio = tmp_root / "driving_input.bin"
                raw_audio.write_bytes(_decode_inline_b64(spec["driving_audio_b64"], MAX_INLINE_AUDIO_BYTES, "driving_audio_b64"))
            else:
                if not vinfo["has_audio"]:
                    raise ValueError("Source video has no audio stream and no driving_audio was provided")
                raw_audio = src_video

            master_audio = tmp_root / "driving_48k.wav"
            tbdub_audio = tmp_root / "driving_16k.wav"
            subprocess.run(
                ["ffmpeg", "-y", "-hide_banner", "-loglevel", "error", "-i", str(raw_audio), "-vn", "-ar", "48000", "-ac", "2", "-c:a", "pcm_s16le", str(master_audio)],
                check=True, capture_output=True,
            )
            subprocess.run(
                ["ffmpeg", "-y", "-hide_banner", "-loglevel", "error", "-i", str(master_audio), "-ar", "16000", "-ac", "1", "-c:a", "pcm_s16le", str(tbdub_audio)],
                check=True, capture_output=True,
            )

            with _InferenceWatchdog(
                job_label=job_id,
                stage_getter=lambda: stage["name"],
                timeout_sec=INFERENCE_HARD_TIMEOUT_SEC,
                heartbeat_sec=HEARTBEAT_INTERVAL_SEC,
            ):
                gate_plan: Dict[str, Any]
                if spec.get("face_gate_enabled", True) and not spec.get("cropped_input", False):
                    stage["name"] = "face_gate_scan"
                    eligible, fps_scanned = scan_face_eligibility_cpu(
                        norm_video,
                        min_face_ratio=float(spec["min_face_ratio"]),
                        max_yaw_deg=float(spec["max_yaw_deg"]),
                    )
                    gate_plan = plan_lipsync_windows(
                        eligible,
                        fps_scanned,
                        min_window_sec=float(spec["min_window_sec"]),
                        merge_gap_sec=float(spec["window_merge_gap_sec"]),
                    )
                else:
                    total_frames = max(1, int(round(vinfo["duration_s"] * 25.0)))
                    gate_plan = {
                        "total_frames": total_frames,
                        "gated_frames": total_frames,
                        "gated_in_count": 1,
                        "passthrough_count": 0,
                        "gpu_frames_saved_pct": 0.0,
                        "segments": [{"kind": "lipsync", "start_frame": 0, "end_frame": total_frames, "start_s": 0.0, "end_s": vinfo["duration_s"], "frames": total_frames}],
                    }

                Path(OUTPUTS_DIR).mkdir(parents=True, exist_ok=True)
                final_mp4 = Path(OUTPUTS_DIR) / f"{job_id}.mp4"
                tmp_final = tmp_root / "final_out.mp4"

                segs = gate_plan["segments"]
                if gate_plan["gated_frames"] == 0:
                    # Zero eligible close-up faces: lossless -c:v copy passthrough (zero GPU denoising!).
                    stage["name"] = "lossless_passthrough"
                    _remux_with_full_bandwidth_audio(src_video, master_audio, tmp_final, copy_video=True)
                elif len(segs) == 1 and segs[0]["kind"] == "lipsync":
                    # Continuous single-shot talking head: direct full-clip TBDub inference.
                    stage["name"] = f"tbdub_{spec['inference_mode']}_full"
                    raw_out = self._run_tbdub_on_clip(norm_video, tbdub_audio, tmp_root / "tbdub_full", job_id, spec)
                    if spec.get("audio_preserve_mix", True):
                        _remux_with_full_bandwidth_audio(raw_out, master_audio, tmp_final, copy_video=True)
                    else:
                        shutil.copy2(raw_out, tmp_final)
                else:
                    # Multi-shot drama: run TBDub ONLY on gated-in face windows; keep B-roll crisp!
                    part_files: List[Path] = []
                    for idx, seg in enumerate(segs):
                        s_t, e_t = float(seg["start_s"]), float(seg["end_s"])
                        dur = max(0.04, e_t - s_t)
                        seg_v = tmp_root / f"seg_{idx:03d}_in.mp4"
                        subprocess.run(
                            [
                                "ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
                                "-ss", f"{s_t:.4f}", "-t", f"{dur:.4f}", "-i", str(norm_video),
                                "-r", "25", "-c:v", "libx264", "-crf", str(spec["output_crf"]),
                                "-preset", "fast", "-pix_fmt", "yuv420p", "-an", str(seg_v),
                            ],
                            check=True, capture_output=True,
                        )
                        if seg["kind"] == "passthrough":
                            part_files.append(seg_v)
                            continue
                        stage["name"] = f"tbdub_{spec['inference_mode']}_seg_{idx + 1}_of_{len(segs)}"
                        seg_a = tmp_root / f"seg_{idx:03d}_16k.wav"
                        subprocess.run(
                            [
                                "ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
                                "-ss", f"{s_t:.4f}", "-t", f"{dur:.4f}", "-i", str(tbdub_audio),
                                "-ar", "16000", "-ac", "1", "-c:a", "pcm_s16le", str(seg_a),
                            ],
                            check=True, capture_output=True,
                        )
                        dubbed_seg = self._run_tbdub_on_clip(seg_v, seg_a, tmp_root / f"tbdub_seg_{idx:03d}", f"{job_id}_s{idx}", spec)
                        norm_seg = tmp_root / f"seg_{idx:03d}_out.mp4"
                        subprocess.run(
                            [
                                "ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
                                "-i", str(dubbed_seg), "-r", "25",
                                "-c:v", "libx264", "-crf", str(spec["output_crf"]),
                                "-preset", "fast", "-pix_fmt", "yuv420p", "-an", str(norm_seg),
                            ],
                            check=True, capture_output=True,
                        )
                        part_files.append(norm_seg)

                    stage["name"] = "concat_and_mux"
                    concat_list = tmp_root / "concat.txt"
                    concat_list.write_text("\n".join(f"file '{p.as_posix()}'" for p in part_files) + "\n", encoding="utf-8")
                    stitched_v = tmp_root / "stitched_video.mp4"
                    subprocess.run(
                        ["ffmpeg", "-y", "-hide_banner", "-loglevel", "error", "-f", "concat", "-safe", "0", "-i", str(concat_list), "-c:v", "copy", str(stitched_v)],
                        check=True, capture_output=True,
                    )
                    _remux_with_full_bandwidth_audio(stitched_v, master_audio, tmp_final, copy_video=True)

                if torch.cuda.is_available():
                    torch.cuda.synchronize()
                os.replace(tmp_final, final_mp4)
                out_info = _probe_video_info(final_mp4)
                weights_vol.commit()

            wall_s = round(time.perf_counter() - t_wall0, 3)
            peak_vram_mib = round(torch.cuda.max_memory_allocated() / (1024.0 * 1024.0), 1) if torch.cuda.is_available() else 0.0
            rate = compute_true_container_rate_usd_per_sec()
            cost_usd = round(wall_s * rate, 6)

            rel_out = final_mp4.resolve().relative_to(Path(WEIGHTS_ROOT).resolve()).as_posix()
            done_rec: Dict[str, Any] = {
                "id": job_id,
                "object": "video.dubbing",
                "action": "lipsync",
                "model": PUBLIC_MODEL_ID,
                "status": "completed",
                "progress": 100,
                "created_at": int((rec or {}).get("created_at") or time.time()),
                "completed_at": int(time.time()),
                "duration_seconds": out_info["duration_s"],
                "duration_ms": out_info["duration_ms"],
                "video_url": f"/v1/videos/dubbing/{job_id}/content",
                "output_video_uri": f"volume://{rel_out}",
                "metadata": {
                    **build_compliance_metadata(),
                    "action": "lipsync",
                    "duration_ms": out_info["duration_ms"],
                    "width": out_info["width"],
                    "height": out_info["height"],
                    "inference_mode": spec["inference_mode"],
                    "num_steps": spec["num_steps"],
                    "gated_in_count": gate_plan["gated_in_count"],
                    "passthrough_count": gate_plan["passthrough_count"],
                    "gpu_frames_saved_pct": gate_plan["gpu_frames_saved_pct"],
                },
                "usage": {
                    "calls": 1,
                    "output_video_ms": out_info["duration_ms"],
                    "gpu_seconds": wall_s,
                    "cold_start_seconds": cold_s,
                    "peak_vram_mib": peak_vram_mib,
                    "true_container_cost_usd": cost_usd,
                },
                "error": None,
            }
            jobs_dict[job_id] = done_rec
            print(
                f"[tbdub][done] job={job_id} mode={spec['inference_mode']} steps={spec['num_steps']} "
                f"dur={out_info['duration_s']}s saved_pct={gate_plan['gpu_frames_saved_pct']}% "
                f"wall={wall_s}s cost=${cost_usd}",
                flush=True,
            )
            return done_rec
        except Exception as exc:
            err_msg = str(exc).strip()[:300] or "Lip-sync job failed"
            fail_rec: Dict[str, Any] = {
                **(rec if isinstance(rec, dict) else {"id": job_id, "object": "video.dubbing", "action": "lipsync", "model": PUBLIC_MODEL_ID}),
                "status": "failed",
                "completed_at": int(time.time()),
                "error": {"code": "lipsync_failed", "message": err_msg},
            }
            jobs_dict[job_id] = fail_rec
            print(f"[tbdub][failed] job={job_id} stage={stage['name']} err={err_msg}", flush=True)
            raise
        finally:
            shutil.rmtree(tmp_root, ignore_errors=True)
            gc.collect()
            if torch.cuda.is_available():
                torch.cuda.empty_cache()
