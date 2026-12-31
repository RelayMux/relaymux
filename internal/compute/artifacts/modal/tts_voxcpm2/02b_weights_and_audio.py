# ---------------------------------------------------------------------------
# Pure-Python Safetensors Verification & CPU Weight Downloader
# ---------------------------------------------------------------------------


def _count_safetensors_tensors(path: Path) -> int:
    with path.open("rb") as fh:
        hdr_len_bytes = fh.read(8)
        if len(hdr_len_bytes) != 8:
            raise RuntimeError(f"Corrupt safetensors file (short header length): {path}")
        hdr_len = struct.unpack("<Q", hdr_len_bytes)[0]
        if hdr_len == 0 or hdr_len > 64 * 1024 * 1024:
            raise RuntimeError(f"Corrupt safetensors header length ({hdr_len}): {path}")
        hdr = json.loads(fh.read(hdr_len).decode("utf-8"))
    return sum(1 for k in hdr.keys() if k != "__metadata__")


def assert_weights_prepopulated(model_dir: str = MODEL_DIR) -> Dict[str, Any]:
    root = Path(model_dir)
    if not root.is_dir():
        raise RuntimeError(
            f"VoxCPM2 weights directory missing at {root}. "
            "Run pure-CPU `download_weights` first (downloading on GPU is forbidden)."
        )
    missing = [f for f in REQUIRED_MODEL_FILES if not (root / f).is_file()]
    if missing:
        raise RuntimeError(
            f"VoxCPM2 weights incomplete in {root}: missing {missing}. "
            "Run pure-CPU `download_weights` first."
        )
    st_files = sorted(root.glob("*.safetensors"))
    if not st_files:
        raise RuntimeError(f"No safetensors files found in {root}")
    tensor_count = sum(_count_safetensors_tensors(sf) for sf in st_files)
    if tensor_count <= 0:
        raise RuntimeError(f"Invalid empty safetensors weights in {root}")
    total_bytes = sum(p.stat().st_size for p in root.rglob("*") if p.is_file())
    return {
        "model_dir": str(root),
        "safetensors_files": len(st_files),
        "tensor_count": tensor_count,
        "total_gib": round(total_bytes / (1024.0 ** 3), 3),
    }


@app.function(
    image=cpu_download_image,
    gpu=None,
    secrets=[auth_secret],
    cpu=4.0,
    memory=16384,
    volumes={WEIGHTS_ROOT: weights_vol},
    timeout=360,
    scaledown_window=15,
    min_containers=0,
)
def download_weights() -> Dict[str, Any]:
    """Pure-CPU downloader populating openbmb/VoxCPM2 into /models/voxcpm2/VoxCPM2."""
    from huggingface_hub import snapshot_download

    t0 = time.perf_counter()
    weights_vol.reload()
    target = Path(MODEL_DIR)
    target.mkdir(parents=True, exist_ok=True)
    Path(OUTPUTS_DIR).mkdir(parents=True, exist_ok=True)

    print(f"[voxcpm2][download] syncing {HF_MODEL_REPO} -> {target} ...", flush=True)
    snapshot_download(
        repo_id=HF_MODEL_REPO,
        local_dir=str(target),
        ignore_patterns=list(MODEL_IGNORE_PATTERNS),
    )
    verified = assert_weights_prepopulated(str(target))
    weights_vol.commit()
    elapsed = round(time.perf_counter() - t0, 2)
    summary = {
        "ok": True,
        "repo": HF_MODEL_REPO,
        "elapsed_s": elapsed,
        **verified,
        **build_compliance_metadata(),
    }
    print(f"[voxcpm2][download] READY: {json.dumps(summary)}", flush=True)
    return summary


# ---------------------------------------------------------------------------
# Audio Stitching, Speed/Loudness Mastering, Encoding & PCM Duration Probing
# ---------------------------------------------------------------------------


def _build_atempo_chain(speed: float) -> str:
    """Build valid ffmpeg atempo filter chain for speeds in [0.5, 2.0]."""
    val = float(speed)
    if abs(val - 1.0) < 1e-3:
        return ""
    filters: List[str] = []
    while val > 2.0:
        filters.append("atempo=2.0")
        val /= 2.0
    while val < 0.5:
        filters.append("atempo=0.5")
        val /= 0.5
    filters.append(f"atempo={val:.4f}")
    return ",".join(filters)


def concat_audio_chunks(
    wav_arrays: List[Any],
    sample_rate: int = NATIVE_SAMPLE_RATE,
    pause_ms: int = 200,
    fade_ms: int = 12,
) -> Any:
    """Concatenate mono float32 chunk arrays with smooth edge fades and natural inter-chunk pause."""
    import numpy as np

    if not wav_arrays:
        raise RuntimeError("No audio chunks produced")
    fade_n = max(1, int(sample_rate * fade_ms / 1000.0))
    pause = np.zeros(max(0, int(sample_rate * pause_ms / 1000.0)), dtype=np.float32)

    pieces: List[Any] = []
    for idx, arr in enumerate(wav_arrays):
        x = np.asarray(arr, dtype=np.float32).reshape(-1)
        if x.size == 0:
            continue
        f = min(fade_n, x.size // 4)
        if f > 1:
            ramp = 0.5 * (1.0 - np.cos(np.linspace(0.0, math.pi, f, dtype=np.float32)))
            x = x.copy()
            x[:f] *= ramp
            x[-f:] *= ramp[::-1]
        if pieces and pause.size > 0:
            pieces.append(pause)
        pieces.append(x)
    if not pieces:
        raise RuntimeError("All generated audio chunks were empty")
    return np.concatenate(pieces, axis=0)


def finalize_and_encode_audio(
    raw_wav_path: Path,
    out_path: Path,
    *,
    audio_format: str,
    speed: float = 1.0,
    normalize_loudness: bool = True,
    target_lufs: float = -16.0,
    sample_rate: int = NATIVE_SAMPLE_RATE,
) -> None:
    """Apply optional speed/loudness mastering and encode final 48kHz output cleanly."""
    filters: List[str] = []
    atempo = _build_atempo_chain(speed)
    if atempo:
        filters.append(atempo)
    if normalize_loudness:
        filters.append(f"loudnorm=I={float(target_lufs):.1f}:TP=-1.5:LRA=11")

    cmd = ["ffmpeg", "-y", "-hide_banner", "-loglevel", "error", "-i", str(raw_wav_path)]
    if filters:
        cmd += ["-af", ",".join(filters)]
    cmd += ["-ac", "1", "-ar", str(sample_rate)]
    if audio_format == "mp3":
        cmd += ["-c:a", "libmp3lame", "-b:a", "256k"]
    elif audio_format == "wav":
        cmd += ["-c:a", "pcm_s16le"]
    elif audio_format == "flac":
        cmd += ["-c:a", "flac", "-compression_level", "5"]
    else:
        raise ValueError(f"Unsupported output format: {audio_format}")

    tmp_out = out_path.with_suffix(f".tmp.{audio_format}")
    cmd.append(str(tmp_out))
    proc = subprocess.run(cmd, capture_output=True, text=True)
    if proc.returncode != 0:
        tmp_out.unlink(missing_ok=True)
        raise RuntimeError(f"ffmpeg encode failed: {(proc.stderr or '')[:300]}")
    os.replace(tmp_out, out_path)


def probe_audio_metrics(audio_path: Path) -> Dict[str, Any]:
    """Probe exact decoded PCM frame duration_ms plus EBU R128 loudness & true peak."""
    ffp = subprocess.run(
        [
            "ffprobe",
            "-v",
            "error",
            "-show_entries",
            "stream=codec_name,sample_rate,channels:format=duration,bit_rate,size",
            "-of",
            "json",
            str(audio_path),
        ],
        capture_output=True,
        text=True,
    )
    if ffp.returncode != 0:
        raise RuntimeError(f"ffprobe failed: {(ffp.stderr or '')[:200]}")
    info = json.loads(ffp.stdout or "{}")
    stream = (info.get("streams") or [{}])[0]
    fmt = info.get("format") or {}
    sr = int(stream.get("sample_rate") or NATIVE_SAMPLE_RATE)
    ch = int(stream.get("channels") or 1)

    # Measure exact decoded PCM frames (immune to VBR/MP3 container duration drift).
    dec = subprocess.Popen(
        [
            "ffmpeg",
            "-v",
            "error",
            "-i",
            str(audio_path),
            "-f",
            "s16le",
            "-acodec",
            "pcm_s16le",
            "-ac",
            str(ch),
            "-ar",
            str(sr),
            "pipe:1",
        ],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
    )
    total_bytes = 0
    assert dec.stdout is not None
    while True:
        buf = dec.stdout.read(65536)
        if not buf:
            break
        total_bytes += len(buf)
    stderr_dec = dec.stderr.read() if dec.stderr is not None else b""
    rc = dec.wait()
    if rc != 0:
        raise RuntimeError(f"PCM decode duration probe failed: {stderr_dec.decode('utf-8', 'replace')[:200]}")
    bytes_per_frame = max(1, ch * 2)
    decoded_frames = total_bytes // bytes_per_frame
    duration_ms = max(1, int(round(decoded_frames * 1000.0 / max(1, sr))))
    duration_seconds = round(duration_ms / 1000.0, 3)

    ebur = subprocess.run(
        ["ffmpeg", "-hide_banner", "-i", str(audio_path), "-af", "ebur128=peak=true", "-f", "null", "-"],
        capture_output=True,
        text=True,
    )
    stderr_e = ebur.stderr or ""
    lufs_m = re.findall(r"I:\s*(-?\d+(?:\.\d+)?)\s*LUFS", stderr_e)
    peak_m = re.findall(r"Peak:\s*(-?\d+(?:\.\d+)?)\s*dBFS", stderr_e)
    return {
        "sample_rate": sr,
        "channels": ch,
        "decoded_frames": decoded_frames,
        "duration_ms": duration_ms,
        "duration_seconds": duration_seconds,
        "size_bytes": int(audio_path.stat().st_size if audio_path.is_file() else (fmt.get("size") or 0)),
        "integrated_lufs": float(lufs_m[-1]) if lufs_m else None,
        "true_peak_dbtp": float(peak_m[-1]) if peak_m else None,
    }
