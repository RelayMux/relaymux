def normalize_music_spec(body: Dict[str, Any]) -> Dict[str, Any]:
    """Validate and normalize a `/v1/audio/music` JSON payload into canonical YuE2 worker spec."""
    if not isinstance(body, dict):
        raise ValueError("Request body must be a JSON object")

    prompt = str(body.get("prompt") or body.get("style") or body.get("tags") or "").strip()
    raw_lyrics = str(body.get("lyrics") or "").strip()
    raw_inst = body.get("instrumental")
    raw_is_inst = body.get("is_instrumental")
    if raw_inst is not None and not isinstance(raw_inst, bool):
        raise ValueError("Parameter 'instrumental' must be a boolean")
    if raw_is_inst is not None and not isinstance(raw_is_inst, bool):
        raise ValueError("Parameter 'is_instrumental' must be a boolean")
    if raw_inst is not None and raw_is_inst is not None and raw_inst != raw_is_inst:
        raise ValueError("Conflicting 'instrumental' and 'is_instrumental' values")
    instrumental = bool(raw_inst if raw_inst is not None else (raw_is_inst if raw_is_inst is not None else False))

    if not prompt and not raw_lyrics:
        raise ValueError("Missing required parameter 'prompt' (or 'lyrics')")
    if len(prompt) > 2000:
        raise ValueError("Parameter 'prompt' exceeds 2000 characters")
    if len(raw_lyrics) > 8192:
        raise ValueError("Parameter 'lyrics' exceeds 8192 characters")

    raw_dur = body.get("duration")
    if raw_dur is None:
        raw_dur = body.get("seconds")
    if raw_dur is None:
        raw_dur = body.get("duration_seconds")
    if raw_dur is None or str(raw_dur).strip() == "":
        duration = DEFAULT_DURATION_SEC
    else:
        try:
            duration = float(raw_dur)
        except Exception as exc:
            raise ValueError(f"Invalid duration '{raw_dur}'") from exc
        if duration < MIN_DURATION_SEC or duration > MAX_DURATION_SEC:
            raise ValueError(f"Duration {duration}s out of supported range [{MIN_DURATION_SEC}, {MAX_DURATION_SEC}]")

    bpm: Optional[int] = None
    if body.get("bpm") is not None and str(body.get("bpm")).strip() != "":
        try:
            bpm_val = int(round(float(body["bpm"])))
        except Exception as exc:
            raise ValueError(f"Invalid bpm '{body.get('bpm')}'") from exc
        if bpm_val < MIN_BPM or bpm_val > MAX_BPM:
            raise ValueError(f"BPM {bpm_val} out of range [{MIN_BPM}, {MAX_BPM}]")
        bpm = bpm_val

    key_scale = normalize_key_scale(body.get("key_scale") or body.get("keyscale"))
    audio_format = normalize_audio_format(body.get("audio_format") or body.get("response_format") or "mp3")
    cot = normalize_cot_mode(body.get("cot"))

    raw_abc = body.get("abc")
    if raw_abc is None:
        raw_abc = body.get("abc_score")
    abc_input: Optional[str] = None
    if raw_abc is not None and str(raw_abc).strip():
        if cot == "off":
            raise ValueError("Supplied 'abc' / 'abc_score' requires cot='full' or cot='melody'")
        abc_input = str(raw_abc).strip()
        if len(abc_input) > 32768:
            raise ValueError("Parameter 'abc' exceeds 32768 characters")

    include_abc_raw = body.get("include_abc_score")
    include_abc_score = (cot != "off") if include_abc_raw is None else bool(include_abc_raw)

    effective_instrumental = instrumental or (not raw_lyrics)
    if effective_instrumental:
        lyrics = build_instrumental_section_lyrics(duration)
        vocal_language = "unknown"
    else:
        lyrics = raw_lyrics.replace("\r\n", "\n").replace("\r", "\n")
        vocal_language = normalize_vocal_language(body.get("vocal_language"))

    style = build_yue2_style(
        prompt,
        instrumental=effective_instrumental,
        bpm=bpm,
        key_scale=key_scale,
        vocal_language=vocal_language,
    )

    seed: int
    if body.get("seed") is not None and str(body.get("seed")).strip() != "":
        try:
            parsed_seed = int(body["seed"])
        except Exception as exc:
            raise ValueError(f"Invalid seed '{body.get('seed')}'") from exc
        if parsed_seed < -1 or parsed_seed >= (1 << 63):
            raise ValueError("Seed out of range [-1, 2^63 - 1]")
        seed = (secrets.randbelow((1 << 31) - 1) + 1) if parsed_seed < 0 else parsed_seed
    else:
        seed = secrets.randbelow((1 << 31) - 1) + 1

    cfg_scale: Optional[float] = None
    if body.get("cfg_scale") is not None and str(body.get("cfg_scale")).strip() != "":
        cfg_val = float(body["cfg_scale"])
        if cfg_val < 0.0 or cfg_val > 5.0:
            raise ValueError("cfg_scale out of range [0.0, 5.0]")
        cfg_scale = round(cfg_val, 3)

    ode_steps = DEFAULT_ODE_STEPS
    if body.get("ode_steps") is not None and str(body.get("ode_steps")).strip() != "":
        ode_steps = max(8, min(64, int(round(float(body["ode_steps"])))))

    semantic_max_tokens = max(MIN_SEMANTIC_TOKENS, min(MAX_SEMANTIC_TOKENS, int(round(duration * AUDIO_FRAME_RATE))))
    semantic_min_tokens = min(200, max(50, semantic_max_tokens // 2))
    abc_max_tokens = 2048 if duration <= 90.0 else 4096
    if body.get("abc_max_tokens") is not None and str(body.get("abc_max_tokens")).strip() != "":
        abc_max_tokens = max(64, min(4096, int(round(float(body["abc_max_tokens"])))))

    return {
        "prompt": prompt or style,
        "style": style,
        "lyrics": lyrics,
        "instrumental": effective_instrumental,
        "duration": round(duration, 2),
        "semantic_max_tokens": semantic_max_tokens,
        "semantic_min_tokens": semantic_min_tokens,
        "abc_max_tokens": abc_max_tokens,
        "cot": cot,
        "abc": abc_input,
        "include_abc_score": include_abc_score,
        "cfg_scale": cfg_scale,
        "ode_steps": ode_steps,
        "bpm": bpm,
        "key_scale": key_scale,
        "vocal_language": vocal_language,
        "audio_format": audio_format,
        "seed": seed,
        "output_upload_urls": body.get("output_upload_urls") if isinstance(body.get("output_upload_urls"), list) else None,
    }


def assert_real_module(mod: Any, name: str) -> str:
    if mod is None:
        raise RuntimeError(f"Required module '{name}' is None")
    mod_file = getattr(mod, "__file__", None)
    mod_path = getattr(mod, "__path__", None)
    if not mod_file and not mod_path:
        raise RuntimeError(f"Detected fake/stub module '{name}' without __file__ or __path__")
    resolved = str(mod_file or (list(mod_path)[0] if mod_path else ""))
    if not resolved:
        raise RuntimeError(f"Module '{name}' resolved to empty path")
    return resolved


def assert_weights_prepopulated(
    mot_dir: Union[Path, str] = MOT_WEIGHTS_DIR,
    vae_dir: Union[Path, str] = VAE_WEIGHTS_DIR,
) -> None:
    """Verify pre-downloaded YuE2-3B + YuE2-Vae weights exist on shared Volume (never download on GPU)."""
    mot_root = Path(mot_dir)
    vae_root = Path(vae_dir)
    missing: List[str] = []
    for rel in REQUIRED_MOT_FILES:
        p = mot_root / rel
        if not p.is_file() or p.stat().st_size <= 0:
            missing.append(f"YuE2-3B/{rel}")
    for rel in REQUIRED_VAE_FILES:
        p = vae_root / rel
        if not p.is_file() or p.stat().st_size <= 0:
            missing.append(f"YuE2-Vae/{rel}")
    if missing:
        raise RuntimeError(
            f"Missing pre-downloaded YuE2 weights ({missing}). "
            "Run pure-CPU `download_weights` first (downloading on GPU is forbidden)."
        )


def assert_no_silent_cpu_downgrade(
    *,
    device: str,
    model_dtype: Any,
    backend: str,
    offload_ar: bool = False,
    cuda_available: bool = True,
) -> None:
    """Fail fast if YuE2 downgraded to CPU, FP32 MoT, eager backend, or AR CPU offload."""
    if not cuda_available:
        raise RuntimeError("CUDA device unavailable; refusing silent CPU downgrade")
    if not str(device or "").startswith("cuda"):
        raise RuntimeError(f"YuE2 resolved to non-CUDA device '{device}'; refusing silent CPU downgrade")
    dtype_str = str(model_dtype or "").lower()
    if "bfloat16" not in dtype_str and "bf16" not in dtype_str:
        raise RuntimeError(f"Expected bfloat16 YuE2-3B execution on CUDA, got '{model_dtype}'")
    if str(backend or "").lower() == "torch-eager":
        raise RuntimeError("YuE2 degraded to 'torch-eager' without CUDA graphs; refusing slow path")
    if offload_ar:
        raise RuntimeError("Unexpected offload_ar=True on 24GB GPU; refusing slow CPU offload")


# ---------------------------------------------------------------------------
# Resource Monitors & Watchdog (SIGALRM=180s + 15s tok/s / VRAM / RSS Heartbeat)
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


def _get_cgroup_memory_gib() -> Tuple[float, float]:
    cur_gib = 0.0
    peak_gib = 0.0
    for cur_path, peak_path in (
        ("/sys/fs/cgroup/memory.current", "/sys/fs/cgroup/memory.peak"),
        ("/sys/fs/cgroup/memory/memory.usage_in_bytes", "/sys/fs/cgroup/memory/memory.max_usage_in_bytes"),
    ):
        cp = Path(cur_path)
        if cp.is_file():
            try:
                cur_gib = int(cp.read_text(encoding="utf-8").strip()) / (1024.0 ** 3)
            except Exception:
                pass
        pp = Path(peak_path)
        if pp.is_file():
            try:
                peak_gib = int(pp.read_text(encoding="utf-8").strip()) / (1024.0 ** 3)
            except Exception:
                pass
        if cur_gib > 0.0 or peak_gib > 0.0:
            break
    return cur_gib, max(cur_gib, peak_gib)


def _get_host_rss_gib() -> float:
    try:
        import psutil

        rss = psutil.Process(os.getpid()).memory_info().rss / (1024.0 ** 3)
        if rss > 0.05:
            return rss
    except Exception:
        pass
    cg_cur, _ = _get_cgroup_memory_gib()
    return cg_cur


def _get_peak_host_rss_gib() -> float:
    cur = _get_host_rss_gib()
    _, cg_peak = _get_cgroup_memory_gib()
    hwm = 0.0
    try:
        import resource

        raw = float(resource.getrusage(resource.RUSAGE_SELF).ru_maxrss)
        hwm = raw / (1024.0 ** 3) if sys.platform == "darwin" else raw / (1024.0 * 1024.0)
    except Exception:
        pass
    return max(cur, hwm, cg_peak)


class _InferenceWatchdog:
    """Enforces single-inference SIGALRM=180s hard fuse + cooperative cancellation + 15s tok/s heartbeat."""

    def __init__(
        self,
        *,
        job_label: str,
        status_getter: Callable[[], str],
        timeout_sec: int = INFERENCE_HARD_TIMEOUT_SEC,
        heartbeat_sec: float = HEARTBEAT_INTERVAL_SEC,
    ) -> None:
        self.job_label = job_label
        self.status_getter = status_getter
        self.timeout_sec = int(timeout_sec)
        self.heartbeat_sec = float(heartbeat_sec)
        self._stop_event = threading.Event()
        self.cancelled_flag = threading.Event()
        self._thread: Optional[threading.Thread] = None
        self._t0 = 0.0
        self._prev_handler = None
        self._alarm_armed = False
        self.peak_rss_gib = 0.0

    def is_cancelled(self) -> bool:
        return self.cancelled_flag.is_set()

    def _on_alarm(self, _signum: int, _frame: Any) -> None:
        self.cancelled_flag.set()
        elapsed = time.perf_counter() - self._t0
        raise TimeoutError(
            f"YuE2 hard fuse triggered after {elapsed:.1f}s "
            f"(limit={self.timeout_sec}s, {self.status_getter()})"
        )

    def _heartbeat_loop(self) -> None:
        while not self._stop_event.wait(self.heartbeat_sec):
            elapsed = time.perf_counter() - self._t0
            vram_alloc, vram_res = _get_cuda_vram_mib()
            rss_gib = _get_peak_host_rss_gib()
            if rss_gib > self.peak_rss_gib:
                self.peak_rss_gib = rss_gib
            print(
                f"[yue2][heartbeat] job={self.job_label} {self.status_getter()} "
                f"elapsed={elapsed:.1f}s vram_alloc={vram_alloc:.0f}MiB "
                f"vram_res={vram_res:.0f}MiB host_rss_peak={self.peak_rss_gib:.2f}GiB",
                flush=True,
            )

    def __enter__(self) -> "_InferenceWatchdog":
        self._t0 = time.perf_counter()
        self.peak_rss_gib = _get_peak_host_rss_gib()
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


# ---------------------------------------------------------------------------
# Audio Encoding (48kHz Stereo), ffprobe / ebur128 & Presigned Upload
# ---------------------------------------------------------------------------


def encode_audio_file(audio_np: Any, sample_rate: int, out_path: Path, audio_format: str) -> Path:
    """Encode float32 audio [samples, channels] (or [channels, samples]) to 48kHz stereo MP3/WAV/FLAC."""
    import numpy as np
    import soundfile as sf

    fmt = normalize_audio_format(audio_format)
    out_path.parent.mkdir(parents=True, exist_ok=True)
    arr = np.asarray(audio_np, dtype=np.float32)
    if arr.ndim == 1:
        interleaved = np.stack([arr, arr], axis=1)
    elif arr.ndim == 2 and arr.shape[0] <= 2 and arr.shape[1] > 2:
        interleaved = np.ascontiguousarray(arr.T, dtype=np.float32)
    else:
        interleaved = np.ascontiguousarray(arr, dtype=np.float32)
    interleaved = np.clip(interleaved, -1.0, 1.0)
    channels = int(interleaved.shape[1])

    if fmt == "wav":
        sf.write(str(out_path), interleaved, int(sample_rate), format="WAV", subtype="PCM_16")
        return out_path
    if fmt == "flac":
        sf.write(str(out_path), interleaved, int(sample_rate), format="FLAC", subtype="PCM_16")
        return out_path

    cmd = [
        "ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
        "-f", "f32le", "-ar", str(int(sample_rate)), "-ac", str(channels),
        "-i", "pipe:0",
        "-c:a", "libmp3lame", "-b:a", "320k", "-q:a", "0",
        "-metadata", f"artist={UPSTREAM_MODEL_NAME}",
        "-metadata", f"comment={AI_GENERATED_DISCLOSURE}",
        str(out_path),
    ]
    proc = subprocess.Popen(cmd, stdin=subprocess.PIPE, stderr=subprocess.PIPE)
    assert proc.stdin is not None
    try:
        proc.stdin.write(interleaved.tobytes())
        proc.stdin.close()
    except BrokenPipeError:
        pass
    stderr_bytes = proc.stderr.read() if proc.stderr else b""
    rc = proc.wait(timeout=60)
    if rc != 0 or not out_path.is_file() or out_path.stat().st_size <= 0:
        raise RuntimeError(f"ffmpeg MP3 encode failed (rc={rc}): {stderr_bytes.decode('utf-8', 'replace')[:300]}")
    return out_path


def probe_audio_metrics(audio_path: Path) -> Dict[str, Any]:
    ffprobe_cmd = [
        "ffprobe", "-v", "error",
        "-show_entries", "format=duration,bit_rate,size:stream=codec_name,sample_rate,channels,channel_layout",
        "-of", "json",
        str(audio_path),
    ]
    pr = subprocess.run(ffprobe_cmd, capture_output=True, text=True, timeout=30)
    if pr.returncode != 0:
        raise RuntimeError(f"ffprobe failed: {pr.stderr[:300]}")
    info = json.loads(pr.stdout or "{}")
    streams = [s for s in (info.get("streams") or []) if s.get("sample_rate")]
    stream = streams[0] if streams else {}
    fmt_info = info.get("format") or {}

    ebur_cmd = [
        "ffmpeg", "-hide_banner", "-nostats",
        "-i", str(audio_path),
        "-af", "ebur128=peak=true",
        "-f", "null", "-",
    ]
    er = subprocess.run(ebur_cmd, capture_output=True, text=True, timeout=30)
    ebur_out = (er.stderr or "") + "\n" + (er.stdout or "")
    true_peak_dbtp: Optional[float] = None
    integrated_lufs: Optional[float] = None
    m_peak = re.findall(r"Peak:\s*(-?\d+(?:\.\d+)?)\s*dBFS", ebur_out)
    if m_peak:
        true_peak_dbtp = float(m_peak[-1])
    m_lufs = re.findall(r"I:\s*(-?\d+(?:\.\d+)?)\s*LUFS", ebur_out)
    if m_lufs:
        integrated_lufs = float(m_lufs[-1])

    sample_rate = int(stream.get("sample_rate") or SAMPLE_RATE)
    channels = int(stream.get("channels") or 2)
    decoded_frames = 0
    dec_cmd = [
        "ffmpeg", "-nostdin", "-hide_banner", "-v", "error",
        "-i", str(audio_path), "-vn", "-map", "0:a:0",
        "-ar", str(sample_rate), "-ac", str(channels), "-f", "s16le", "pipe:1",
    ]
    dec = subprocess.Popen(dec_cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    assert dec.stdout is not None
    total_pcm_bytes = 0
    try:
        while True:
            chunk = dec.stdout.read(65536)
            if not chunk:
                break
            total_pcm_bytes += len(chunk)
    finally:
        dec.stdout.close()
    dec_err = dec.stderr.read() if dec.stderr else b""
    if dec.wait(timeout=30) != 0 or total_pcm_bytes <= 0:
        raise RuntimeError(f"ffmpeg PCM decode failed: {dec_err.decode('utf-8', 'replace')[:300]}")
    decoded_frames = total_pcm_bytes // (channels * 2)
    duration_ms = int(round((decoded_frames * 1000.0) / float(sample_rate)))
    duration_seconds = round(duration_ms / 1000.0, 3)

    bit_rate_raw = fmt_info.get("bit_rate")
    bitrate_kbps = round(float(bit_rate_raw) / 1000.0, 1) if bit_rate_raw else None
    return {
        "codec": str(stream.get("codec_name") or ""),
        "sample_rate": sample_rate,
        "channels": channels,
        "decoded_frames": decoded_frames,
        "duration_ms": duration_ms,
        "duration_seconds": duration_seconds,
        "bitrate_kbps": bitrate_kbps,
        "size_bytes": int(fmt_info.get("size") or audio_path.stat().st_size),
        "true_peak_dbtp": true_peak_dbtp,
        "integrated_lufs": integrated_lufs,
    }


def _upload_to_presigned_url(file_path: Path, upload_slot: Any, content_type: str) -> Optional[Dict[str, Any]]:
    if not isinstance(upload_slot, dict):
        return None
    put_url = str(upload_slot.get("put_url") or upload_slot.get("upload_url") or "").strip()
    if not put_url.startswith("http"):
        return None
    payload = file_path.read_bytes()
    req = urllib.request.Request(
        put_url,
        data=payload,
        method="PUT",
        headers={"Content-Type": content_type, "Content-Length": str(len(payload))},
    )
    with urllib.request.urlopen(req, timeout=120) as resp:
        if resp.status < 200 or resp.status >= 300:
            raise RuntimeError(f"Presigned audio upload failed with HTTP {resp.status}")
    return {
        "storage_key": str(upload_slot.get("storage_key") or ""),
        "storage_backend": str(upload_slot.get("storage_backend") or "s3"),
        "url": str(upload_slot.get("public_url") or upload_slot.get("url") or ""),
        "size_bytes": len(payload),
    }


# ---------------------------------------------------------------------------
# Pure-CPU Weight Downloader (gpu=None; NEVER run downloads on GPU!)
# ---------------------------------------------------------------------------


def _verify_manifest_sha256(model_dir: Path) -> int:
    import hashlib

    manifest_path = model_dir / "weights_manifest.json"
    if not manifest_path.is_file():
        return 0
    manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
    files_map = manifest.get("files") if isinstance(manifest, dict) else None
    if not isinstance(files_map, dict):
        return 0
    checked = 0
    for rel, expected in files_map.items():
        fp = model_dir / rel
        if not fp.is_file():
            raise RuntimeError(f"Missing manifest file {fp}")
        exp_sha = expected.get("sha256") if isinstance(expected, dict) else str(expected)
        if not exp_sha:
            continue
        h = hashlib.sha256()
        with fp.open("rb") as f:
            for chunk in iter(lambda: f.read(8 * 1024 * 1024), b""):
                h.update(chunk)
        got = h.hexdigest()
        if got != exp_sha:
            raise RuntimeError(f"SHA-256 mismatch for {fp}: got {got[:12]} expected {exp_sha[:12]}")
        checked += 1
    return checked


@app.function(
    image=cpu_download_image,
    gpu=None,
    secrets=[auth_secret],
    cpu=4.0,
    memory=16384,
    volumes={WEIGHTS_ROOT: weights_vol},
    timeout=300,
    min_containers=0,
)
def download_music_weights() -> Dict[str, Any]:
    """Pure-CPU downloader populating YuE2-3B (~6.76 GiB) + YuE2-Vae (~0.49 GiB) into shared Volume."""
    from huggingface_hub import snapshot_download

    t0 = time.perf_counter()
    weights_vol.reload()
    mot_dir = Path(MOT_WEIGHTS_DIR)
    vae_dir = Path(VAE_WEIGHTS_DIR)
    mot_dir.mkdir(parents=True, exist_ok=True)
    vae_dir.mkdir(parents=True, exist_ok=True)
    Path(OUTPUTS_DIR).mkdir(parents=True, exist_ok=True)
    Path(BENCH_DIR).mkdir(parents=True, exist_ok=True)

    print(f"[yue2][download] syncing {HF_MODEL_REPO} -> {mot_dir}...", flush=True)
    t_mot = time.perf_counter()
    snapshot_download(
        repo_id=HF_MODEL_REPO,
        local_dir=str(mot_dir),
        allow_patterns=list(ALLOW_MODEL_PATTERNS),
    )
    mot_checked = _verify_manifest_sha256(mot_dir)
    weights_vol.commit()
    print(f"[yue2][download] YuE2-3B ready in {time.perf_counter() - t_mot:.1f}s (sha256 verified={mot_checked})", flush=True)

    print(f"[yue2][download] syncing {HF_VAE_REPO} -> {vae_dir}...", flush=True)
    t_vae = time.perf_counter()
    snapshot_download(
        repo_id=HF_VAE_REPO,
        local_dir=str(vae_dir),
        allow_patterns=list(ALLOW_MODEL_PATTERNS),
    )
    vae_checked = _verify_manifest_sha256(vae_dir)
    weights_vol.commit()
    print(f"[yue2][download] YuE2-Vae ready in {time.perf_counter() - t_vae:.1f}s (sha256 verified={vae_checked})", flush=True)

    lora_info = sync_instrumental_lora_weights()
    assert_weights_prepopulated(mot_dir, vae_dir)
    total_bytes = sum(
        p.stat().st_size for d in (mot_dir, vae_dir) for p in d.rglob("*") if p.is_file()
    )
    summary = {
        "ok": True,
        "mot_repo": HF_MODEL_REPO,
        "vae_repo": HF_VAE_REPO,
        "weights_dir": WEIGHTS_DIR,
        "total_gib": round(total_bytes / (1024.0 ** 3), 3),
        "elapsed_s": round(time.perf_counter() - t0, 2),
        "sha256_verified_files": mot_checked + vae_checked,
        "instrumental_lora": lora_info,
    }
    print(f"[yue2][download] READY: {json.dumps(summary)}", flush=True)
    return summary


# ---------------------------------------------------------------------------
# YuE2 GPU Engine Wrapper (BF16 AR/NAR + CUDA Graphs + FP32 48kHz VAE)
# ---------------------------------------------------------------------------


class _YuE2Engine:
