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
