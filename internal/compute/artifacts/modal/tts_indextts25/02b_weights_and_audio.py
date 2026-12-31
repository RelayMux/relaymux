# ---------------------------------------------------------------------------
# Pure-Python Weight Verification & CPU Downloader (4 Auxiliary HF Assets!)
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
            f"IndexTTS-2.5 weights directory missing at {root}. "
            "Run pure-CPU `download_weights` first (downloading on GPU is forbidden)."
        )
    missing = [rel for rel in REQUIRED_MODEL_FILES if not (root / rel).is_file()]
    if missing:
        raise RuntimeError(
            f"IndexTTS-2.5 weights incomplete in {root}: missing {missing}. "
            "Run pure-CPU `download_weights` first."
        )
    sc_path = root / "hf_cache" / "semantic_codec_model.safetensors"
    tensor_count = _count_safetensors_tensors(sc_path)
    if tensor_count <= 0:
        raise RuntimeError(f"Invalid empty semantic_codec safetensors at {sc_path}")
    total_bytes = sum(p.stat().st_size for p in root.rglob("*") if p.is_file())
    return {
        "model_dir": str(root),
        "semantic_codec_tensors": tensor_count,
        "total_gib": round(total_bytes / (1024.0 ** 3), 3),
    }


@app.function(
    image=cpu_download_image,
    gpu=None,
    secrets=[auth_secret],
    cpu=4.0,
    memory=16384,
    volumes={WEIGHTS_ROOT: weights_vol},
    timeout=900,
    scaledown_window=15,
    min_containers=0,
)
def download_weights() -> Dict[str, Any]:
    """Pure-CPU downloader populating IndexTTS-2.5 + all 4 offline hf_cache dependencies."""
    from huggingface_hub import hf_hub_download, snapshot_download

    t0 = time.perf_counter()
    weights_vol.reload()
    target = Path(MODEL_DIR)
    hf_cache = Path(HF_CACHE_DIR)
    target.mkdir(parents=True, exist_ok=True)
    hf_cache.mkdir(parents=True, exist_ok=True)
    Path(OUTPUTS_DIR).mkdir(parents=True, exist_ok=True)

    print(f"[indextts25][download] syncing {HF_MODEL_REPO} -> {target} ...", flush=True)
    snapshot_download(
        repo_id=HF_MODEL_REPO,
        local_dir=str(target),
        ignore_patterns=list(MODEL_IGNORE_PATTERNS),
    )

    w2v_dir = hf_cache / "w2v-bert-2.0"
    if not (w2v_dir / "config.json").is_file():
        print(f"[indextts25][download] syncing {HF_W2V_BERT_REPO} -> {w2v_dir} ...", flush=True)
        snapshot_download(
            repo_id=HF_W2V_BERT_REPO,
            local_dir=str(w2v_dir),
            ignore_patterns=["*.md", ".gitattributes"],
        )

    for repo_id, rfile, local_dst in (
        (HF_MASKGCT_REPO, "semantic_codec/model.safetensors", hf_cache / "semantic_codec_model.safetensors"),
        (HF_CAMPPLUS_REPO, "campplus_cn_common.bin", hf_cache / "campplus_cn_common.bin"),
        (HF_BIGVGAN_REPO, "config.json", hf_cache / "bigvgan" / "config.json"),
        (HF_BIGVGAN_REPO, "bigvgan_generator.pt", hf_cache / "bigvgan" / "bigvgan_generator.pt"),
    ):
        if not local_dst.is_file():
            local_dst.parent.mkdir(parents=True, exist_ok=True)
            print(f"[indextts25][download] downloading {repo_id}/{rfile} -> {local_dst} ...", flush=True)
            src = Path(hf_hub_download(repo_id=repo_id, filename=rfile))
            shutil.copy2(src, local_dst)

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
    print(f"[indextts25][download] READY: {json.dumps(summary)}", flush=True)
    return summary


# ---------------------------------------------------------------------------
# Audio Stitching, Mastering, Encoding & Decoded PCM Duration Probing
# ---------------------------------------------------------------------------


def _build_atempo_chain(speed: float) -> str:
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


def concat_wav_files(
    wav_paths: List[Path],
    out_wav: Path,
    *,
    pause_ms: int = 180,
    fade_ms: int = 10,
) -> int:
    import numpy as np
    import soundfile as sf

    if not wav_paths:
        raise RuntimeError("No chunk WAV files produced")
    pieces: List[Any] = []
    sr_out = NATIVE_SAMPLE_RATE
    for idx, p in enumerate(wav_paths):
        y, sr = sf.read(str(p), dtype="float32")
        if y.ndim > 1:
            y = y.mean(axis=1)
        if idx == 0:
            sr_out = int(sr)
        if y.size == 0:
            continue
        fade_n = min(max(1, int(sr_out * fade_ms / 1000.0)), y.size // 4)
        if fade_n > 1:
            ramp = 0.5 * (1.0 - np.cos(np.linspace(0.0, math.pi, fade_n, dtype=np.float32)))
            y = y.copy()
            y[:fade_n] *= ramp
            y[-fade_n:] *= ramp[::-1]
        if pieces and pause_ms > 0:
            pieces.append(np.zeros(int(sr_out * pause_ms / 1000.0), dtype=np.float32))
        pieces.append(y)
    if not pieces:
        raise RuntimeError("All generated chunks were empty")
    sf.write(str(out_wav), np.concatenate(pieces, axis=0), sr_out, subtype="PCM_16")
    return sr_out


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
        cmd += ["-c:a", "libmp3lame", "-b:a", "192k"]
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
