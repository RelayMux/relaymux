# ---------------------------------------------------------------------------
# Watchdog, Shot-Level MediaPipe Face Scanner & L40S TBDub GPU Worker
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
            f"TBDub hard fuse triggered after {elapsed:.1f}s "
            f"(limit={self.timeout_sec}s, stage={self.stage_getter()})"
        )

    def _heartbeat_loop(self) -> None:
        while not self._stop_event.wait(self.heartbeat_sec):
            elapsed = time.perf_counter() - self._t0
            v_alloc, v_res = _get_cuda_vram_mib()
            print(
                f"[tbdub][heartbeat] job={self.job_label} stage={self.stage_getter()} "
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


def _decode_inline_b64(raw: str, max_bytes: int, label: str) -> bytes:
    val = str(raw or "").strip()
    if val.startswith("data:"):
        _, sep, b64_part = val.partition(",")
        if not sep:
            raise ValueError(f"{label} data URI is malformed")
        val = b64_part.strip()
    data = base64.b64decode(val, validate=True)
    if not data or len(data) > max_bytes:
        raise ValueError(f"{label} exceeds maximum inline size of {max_bytes} bytes")
    return data


def _resolve_volume_path(uri: str) -> Path:
    rel = str(uri).split("volume://", 1)[1].lstrip("/")
    root = Path(WEIGHTS_ROOT).resolve()
    target = (root / rel).resolve()
    if not target.is_relative_to(root) or not target.is_file():
        raise FileNotFoundError(f"Volume asset not found: {uri}")
    return target


def _probe_video_info(video_path: Path) -> Dict[str, Any]:
    proc = subprocess.run(
        [
            "ffprobe",
            "-v",
            "error",
            "-show_entries",
            "stream=codec_type,width,height,r_frame_rate:format=duration",
            "-of",
            "json",
            str(video_path),
        ],
        capture_output=True,
        text=True,
    )
    if proc.returncode != 0:
        raise RuntimeError(f"ffprobe failed: {(proc.stderr or '')[:200]}")
    info = json.loads(proc.stdout or "{}")
    vstream = next((s for s in info.get("streams") or [] if s.get("codec_type") == "video"), {})
    has_audio = any(s.get("codec_type") == "audio" for s in info.get("streams") or [])
    dur_s = float((info.get("format") or {}).get("duration") or 0.0)
    rate_str = str(vstream.get("r_frame_rate") or "25/1")
    if "/" in rate_str:
        num, den = rate_str.split("/", 1)
        fps = float(num) / max(1.0, float(den))
    else:
        fps = float(rate_str or 25.0)
    return {
        "width": int(vstream.get("width") or 0),
        "height": int(vstream.get("height") or 0),
        "fps": round(fps, 3),
        "duration_s": round(dur_s, 3),
        "duration_ms": max(1, int(round(dur_s * 1000.0))),
        "has_audio": has_audio,
    }


def scan_face_eligibility_cpu(
    video_path: Path,
    *,
    min_face_ratio: float = 0.08,
    max_yaw_deg: float = 42.0,
) -> Tuple[List[bool], float]:
    """Run lightweight MediaPipe FaceDetection in an isolated CPU subprocess (Apache-2.0, zero GPU)."""
    script = r"""
import json, sys
import cv2
import mediapipe as mp

video_path, min_ratio, max_yaw = sys.argv[1], float(sys.argv[2]), float(sys.argv[3])
cap = cv2.VideoCapture(video_path)
fps = cap.get(cv2.CAP_PROP_FPS) or 25.0
eligible = []
with mp.solutions.face_detection.FaceDetection(model_selection=1, min_detection_confidence=0.5) as fd:
    while True:
        ok, bgr = cap.read()
        if not ok:
            break
        rgb = cv2.cvtColor(bgr, cv2.COLOR_BGR2RGB)
        res = fd.process(rgb)
        best_ok = False
        if res.detections:
            for det in res.detections:
                bb = det.location_data.relative_bounding_box
                h_ratio = max(0.0, float(bb.height))
                if h_ratio < min_ratio:
                    continue
                kps = det.location_data.relative_keypoints
                # Estimate yaw symmetry from right eye (0), left eye (1), nose tip (2).
                yaw_deg = 0.0
                if len(kps) >= 3:
                    eye_mid = 0.5 * (kps[0].x + kps[1].x)
                    eye_dist = max(1e-4, abs(kps[1].x - kps[0].x))
                    yaw_deg = min(85.0, abs(kps[2].x - eye_mid) / eye_dist * 90.0)
                if yaw_deg <= max_yaw:
                    best_ok = True
                    break
        eligible.append(best_ok)
cap.release()
print(json.dumps({"fps": fps, "eligible": eligible}))
"""
    env = os.environ.copy()
    env["CUDA_VISIBLE_DEVICES"] = ""
    proc = subprocess.run(
        [sys.executable, "-c", script, str(video_path), str(min_face_ratio), str(max_yaw_deg)],
        env=env,
        capture_output=True,
        text=True,
    )
    if proc.returncode != 0:
        raise RuntimeError(f"MediaPipe face scan failed: {(proc.stderr or '')[:300]}")
    payload = json.loads((proc.stdout or "").strip().splitlines()[-1])
    return list(payload["eligible"]), float(payload["fps"])


def build_tbdub_cli_args(
    video_path: Path,
    audio_path: Path,
    out_dir: Path,
    sample_name: str,
    spec: Dict[str, Any],
    ckpt_dir: str = WEIGHTS_DIR,
) -> List[str]:
    """Build exact TaoLiveAIGC/TBDub CLI invocation forwarding every open caller tuning parameter."""
    mode = str(spec.get("inference_mode") or "student")
    cmd = [
        sys.executable,
        "/opt/tbdub/inference.py",
        "--video", str(video_path),
        "--audio", str(audio_path),
        "--checkpoint-dir", ckpt_dir,
        "--inference-mode", mode,
        "--sigma-shift", str(spec["sigma_shift"]),
        "--seed", str(spec["seed"]),
        "--sample-name", sample_name,
        "--output-dir", str(out_dir),
    ]
    if mode == "student":
        cmd += ["--num-student-steps", str(spec["num_steps"])]
        if not spec.get("student_first_clip_padding", True):
            cmd.append("--no-student-first-clip-padding")
    else:
        cmd += [
            "--num-inference-steps", str(spec["num_steps"]),
            "--ref-cfg-scale", str(spec["ref_cfg_scale"]),
            "--audio-cfg-scale", str(spec["audio_cfg_scale"]),
        ]
    cmd.append("--motion-from-latents" if spec.get("motion_from_latents", mode == "student") else "--no-motion-from-latents")
    if spec.get("per_chunk_audio"):
        cmd.append("--per-chunk-audio")
    if spec.get("cropped_input"):
        cmd.append("--cropped-input")
    if spec.get("cpu_offload"):
        cmd.append("--cpu-offload")
    return cmd


def _remux_with_full_bandwidth_audio(video_in: Path, audio_in: Path, out_mp4: Path, *, copy_video: bool = True, crf: int = 16) -> None:
    cmd = [
        "ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
        "-i", str(video_in),
        "-i", str(audio_in),
        "-map", "0:v:0",
        "-map", "1:a:0",
    ]
    if copy_video:
        cmd += ["-c:v", "copy"]
    else:
        cmd += ["-c:v", "libx264", "-crf", str(crf), "-preset", "medium", "-pix_fmt", "yuv420p"]
    cmd += ["-c:a", "aac", "-b:a", "192k", "-shortest", "-movflags", "+faststart", str(out_mp4)]
    proc = subprocess.run(cmd, capture_output=True, text=True)
    if proc.returncode != 0:
        raise RuntimeError(f"ffmpeg remux failed: {(proc.stderr or '')[:300]}")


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
