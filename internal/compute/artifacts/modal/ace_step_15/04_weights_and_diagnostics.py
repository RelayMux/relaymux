def assert_real_module(mod: Any, name: str) -> str:
    """Reject fake/stub modules injected into sys.modules (must have real on-disk __file__ or __path__)."""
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


def assert_weights_prepopulated(weights_dir: Union[Path, str] = WEIGHTS_DIR) -> None:
    """Verify core shared weights and single-tier 4B XL-Turbo DiT are already present on Volume (never download on GPU)."""
    root = Path(weights_dir)
    missing: List[str] = []
    for rel in REQUIRED_CORE_WEIGHT_SUBPATHS:
        p = root / rel
        if not p.is_file() or p.stat().st_size <= 0:
            missing.append(rel)

    dit_dir = root / DIT_CONFIG_PATH
    has_single = (dit_dir / "model.safetensors").is_file()
    has_sharded = (dit_dir / "model.safetensors.index.json").is_file() and any(dit_dir.glob("model-*.safetensors"))
    has_silence = (dit_dir / "silence_latent.pt").is_file()
    if not (has_single or has_sharded) or not has_silence:
        missing.append(DIT_CONFIG_PATH)

    if missing:
        raise RuntimeError(
            f"Missing pre-downloaded ACE-Step 1.5 weights in {root}: {missing}. "
            "Run pure-CPU `download_weights` first (downloading on GPU is forbidden)."
        )


def assert_no_silent_cpu_downgrade(
    *,
    dit_device: str,
    dit_dtype: Any,
    offload_to_cpu: bool,
    offload_dit_to_cpu: bool,
    attn_impl: str,
    lm_device: Optional[str] = None,
    lm_offload_to_cpu: bool = False,
    cuda_available: bool = True,
) -> None:
    """Fail fast if ACE-Step silently downgraded to CPU, CPU offload, or non-BF16/non-CUDA execution."""
    if not cuda_available:
        raise RuntimeError("CUDA device unavailable; refusing silent CPU downgrade")
    if not str(dit_device or "").startswith("cuda"):
        raise RuntimeError(f"DiT resolved to non-CUDA device '{dit_device}'; refusing silent CPU downgrade")
    if offload_to_cpu or offload_dit_to_cpu:
        raise RuntimeError(
            f"Unexpected CPU offload enabled (offload_to_cpu={offload_to_cpu}, "
            f"offload_dit_to_cpu={offload_dit_to_cpu}); refusing slow silent offload"
        )
    dtype_str = str(dit_dtype or "").lower()
    if "bfloat16" not in dtype_str and "bf16" not in dtype_str:
        raise RuntimeError(f"Expected bfloat16 DiT execution on Ada/Ampere GPU, got '{dit_dtype}'")
    if str(attn_impl or "").lower() == "eager":
        raise RuntimeError("DiT attention degraded to 'eager'; expected 'flash_attention_2' or 'sdpa'")
    if lm_device is not None:
        if not str(lm_device).startswith("cuda"):
            raise RuntimeError(f"5Hz LM resolved to non-CUDA device '{lm_device}'; refusing silent CPU downgrade")
        if lm_offload_to_cpu:
            raise RuntimeError("5Hz LM CPU offload enabled; refusing silent offload")


# ---------------------------------------------------------------------------
# Watchdog (SIGALRM=90s Hard Fuse + 15s Stage/VRAM/RSS Heartbeat)
# ---------------------------------------------------------------------------


class _InferenceWatchdog:
    """Enforces single-inference SIGALRM hard fuse and prints 15s VRAM/RSS heartbeats."""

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
            f"ACE-Step 1.5 hard fuse triggered after {elapsed:.1f}s "
            f"(limit={self.timeout_sec}s, stage={self.stage_getter()})"
        )

    def _heartbeat_loop(self) -> None:
        while not self._stop_event.wait(self.heartbeat_sec):
            elapsed = time.perf_counter() - self._t0
            vram_alloc, vram_res = _get_cuda_vram_mib()
            rss_gib = _get_host_rss_gib()
            print(
                f"[ace-step-1.5][heartbeat] job={self.job_label} stage={self.stage_getter()} "
                f"elapsed={elapsed:.1f}s vram_alloc={vram_alloc:.0f}MiB "
                f"vram_res={vram_res:.0f}MiB host_rss={rss_gib:.2f}GiB",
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


def _get_peak_host_rss_gib() -> float:
    """Return kernel high-water RSS (VmHWM via ru_maxrss on Linux) so transient shard-load peaks are never missed."""
    cur = _get_host_rss_gib()
    try:
        import resource

        raw = float(resource.getrusage(resource.RUSAGE_SELF).ru_maxrss)
        # Linux reports KiB; macOS reports bytes.
        hwm_gib = raw / (1024.0 ** 3) if sys.platform == "darwin" else raw / (1024.0 * 1024.0)
        return max(cur, hwm_gib)
    except Exception:
        return cur


# ---------------------------------------------------------------------------
# Audio Encoding, ffprobe / True-Peak Verification & Presigned Upload
# ---------------------------------------------------------------------------


def encode_audio_file(audio_np: Any, sample_rate: int, out_path: Path, audio_format: str) -> Path:
    """Encode float32 audio [channels, samples] to 48kHz stereo MP3/WAV/FLAC."""
    import numpy as np
    import soundfile as sf

    fmt = normalize_audio_format(audio_format)
    out_path.parent.mkdir(parents=True, exist_ok=True)
    arr = np.asarray(audio_np, dtype=np.float32)
    if arr.ndim == 1:
        arr = np.stack([arr, arr], axis=0)
    elif arr.ndim == 2 and arr.shape[0] > arr.shape[1] and arr.shape[1] <= 2:
        arr = arr.T
    arr = np.clip(arr, -1.0, 1.0)
    interleaved = np.ascontiguousarray(arr.T, dtype=np.float32)  # [samples, channels]
    channels = int(interleaved.shape[1])

    if fmt == "wav":
        sf.write(str(out_path), interleaved, int(sample_rate), format="WAV", subtype="PCM_16")
        return out_path
    if fmt == "flac":
        sf.write(str(out_path), interleaved, int(sample_rate), format="FLAC", subtype="PCM_16")
        return out_path

    # MP3: stream raw float32 PCM directly into ffmpeg libmp3lame 320kbps (zero temp WAV I/O)
    cmd = [
        "ffmpeg",
        "-y",
        "-hide_banner",
        "-loglevel",
        "error",
        "-f",
        "f32le",
        "-ar",
        str(int(sample_rate)),
        "-ac",
        str(channels),
        "-i",
        "pipe:0",
        "-c:a",
        "libmp3lame",
        "-b:a",
        "320k",
        "-q:a",
        "0",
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
    """Run ffprobe + ffmpeg ebur128 true-peak measurement on the encoded audio artifact."""
    ffprobe_cmd = [
        "ffprobe",
        "-v",
        "error",
        "-show_entries",
        "format=duration,bit_rate,size:stream=codec_name,sample_rate,channels,channel_layout",
        "-of",
        "json",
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
        "ffmpeg",
        "-hide_banner",
        "-nostats",
        "-i",
        str(audio_path),
        "-af",
        "ebur128=peak=true",
        "-f",
        "null",
        "-",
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

    bit_rate_raw = fmt_info.get("bit_rate")
    bitrate_kbps = round(float(bit_rate_raw) / 1000.0, 1) if bit_rate_raw else None
    return {
        "codec": str(stream.get("codec_name") or ""),
        "sample_rate": int(stream.get("sample_rate") or 0),
        "channels": int(stream.get("channels") or 0),
        "duration_seconds": round(float(fmt_info.get("duration") or 0.0), 3),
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


def _sync_code_files_cpu(target_dir: Path, variant: str) -> List[str]:
    src_dir = Path(ACESTEP_CODE_DIR) / "acestep" / "models" / variant
    synced: List[str] = []
    if not src_dir.is_dir() or not target_dir.is_dir():
        return synced
    for src in src_dir.glob("*.py"):
        if src.name == "__init__.py":
            continue
        dst = target_dir / src.name
        shutil.copy2(src, dst)
        synced.append(src.name)
    return synced


def _download_and_convert_xl_shard_by_shard(
    xl_dir: Path,
    *,
    repo_id: str = HF_XL_TURBO_REPO,
    label: str = "XL",
) -> Dict[str, Any]:
    """Download sharded 4B DiT files onto local NVMe, cast any FP32 shard to BF16, then commit shard-by-shard to Volume."""
    import torch
    from huggingface_hub import HfApi, hf_hub_download
    from safetensors import safe_open
    from safetensors.torch import load_file, save_file

    xl_dir.mkdir(parents=True, exist_ok=True)
    safe_tag = re.sub(r"[^A-Za-z0-9_-]+", "_", label.lower()) or "xl"
    tmp_root = Path(f"/tmp/ace_step_{safe_tag}_stage")
    tmp_root.mkdir(parents=True, exist_ok=True)
    api = HfApi()
    repo_files = [
        f
        for f in api.list_repo_files(repo_id)
        if not f.endswith(".md") and f != ".gitattributes"
    ]
    small_files = [f for f in repo_files if not f.endswith(".safetensors")]
    shard_files = sorted(f for f in repo_files if f.endswith(".safetensors"))

    for rel in small_files:
        dst = xl_dir / rel
        if dst.is_file() and dst.stat().st_size > 0:
            continue
        local = Path(hf_hub_download(repo_id=repo_id, filename=rel, local_dir=str(tmp_root)))
        dst.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(local, dst)
        local.unlink(missing_ok=True)
    weights_vol.commit()
    print(f"[ace-step-1.5][download] {label} metadata ({len(small_files)} files) committed", flush=True)

    converted_shards = 0
    total_bytes_after = 0
    for idx, rel in enumerate(shard_files, start=1):
        dst = xl_dir / rel
        already_bf16 = False
        if dst.is_file() and dst.stat().st_size > 0:
            try:
                with safe_open(str(dst), framework="pt", device="cpu") as sf_handle:
                    dtypes = {str(sf_handle.get_slice(k).get_dtype()).upper() for k in sf_handle.keys()}
                already_bf16 = not any(dt in ("F32", "FLOAT32") for dt in dtypes)
            except Exception:
                already_bf16 = False
        if already_bf16:
            sz = dst.stat().st_size
            total_bytes_after += sz
            print(
                f"[ace-step-1.5][download] {label} shard {idx}/{len(shard_files)} ({rel}) already BF16 ({sz / 1e9:.2f} GB)",
                flush=True,
            )
            continue

        t_sh = time.perf_counter()
        print(f"[ace-step-1.5][download] {label} shard {idx}/{len(shard_files)}: fetching {rel} to NVMe...", flush=True)
        local_src = Path(hf_hub_download(repo_id=repo_id, filename=rel, local_dir=str(tmp_root)))
        t_dl = time.perf_counter() - t_sh

        with safe_open(str(local_src), framework="pt", device="cpu") as sf_handle:
            src_dtypes = {str(sf_handle.get_slice(k).get_dtype()).upper() for k in sf_handle.keys()}
        needs_cast = any(dt in ("F32", "FLOAT32") for dt in src_dtypes)

        if needs_cast:
            tensors = load_file(str(local_src), device="cpu")
            out_tensors = {
                k: (v.to(torch.bfloat16) if v.dtype == torch.float32 else v)
                for k, v in tensors.items()
            }
            local_bf16 = tmp_root / f"{Path(rel).name}.bf16"
            save_file(out_tensors, str(local_bf16), metadata={"format": "pt"})
            del tensors, out_tensors
            local_src.unlink(missing_ok=True)
            gc.collect()
            copy_src = local_bf16
        else:
            copy_src = local_src

        tmp_vol_dst = dst.with_suffix(".safetensors.tmp")
        shutil.copy2(copy_src, tmp_vol_dst)
        os.replace(tmp_vol_dst, dst)
        copy_src.unlink(missing_ok=True)
        weights_vol.commit()

        sz = dst.stat().st_size
        total_bytes_after += sz
        converted_shards += 1
        print(
            f"[ace-step-1.5][download] {label} shard {idx}/{len(shard_files)} ({rel}) committed BF16 "
            f"{sz / 1e9:.2f} GB (cast={needs_cast} dl={t_dl:.1f}s total={time.perf_counter() - t_sh:.1f}s)",
            flush=True,
        )

    idx_path = xl_dir / "model.safetensors.index.json"
    if idx_path.is_file():
        idx_data = json.loads(idx_path.read_text(encoding="utf-8"))
        if isinstance(idx_data.get("metadata"), dict):
            idx_data["metadata"]["total_size"] = total_bytes_after
            idx_path.write_text(json.dumps(idx_data, indent=2) + "\n", encoding="utf-8")

    (xl_dir / ".bf16_converted").write_text(
        json.dumps({"bf16": True, "repo_id": repo_id, "total_bytes": total_bytes_after}),
        encoding="utf-8",
    )
    shutil.rmtree(tmp_root, ignore_errors=True)
    return {"converted_shards": converted_shards, "total_gb": round(total_bytes_after / 1e9, 3)}


@app.function(
    image=cpu_download_image,
    gpu=None,
    cpu=4.0,
    memory=24576,
    volumes={WEIGHTS_ROOT: weights_vol},
    timeout=WORKER_TIMEOUT,
    scaledown_window=SCALEDOWN_WINDOW,
    min_containers=0,
)
def download_weights() -> Dict[str, Any]:
    """Pure-CPU downloader writing ACE-Step 1.5 core components + single-tier 4B XL-Turbo to relaymux-shared-models."""
    from huggingface_hub import snapshot_download

    t0 = time.perf_counter()
    weights_vol.reload()
    root = Path(WEIGHTS_DIR)
    root.mkdir(parents=True, exist_ok=True)
    Path(OUTPUTS_DIR).mkdir(parents=True, exist_ok=True)
    Path(INPUTS_DIR).mkdir(parents=True, exist_ok=True)
    Path(BENCH_DIR).mkdir(parents=True, exist_ok=True)

    summary: Dict[str, Any] = {"weights_dir": str(root), "model_variant": DIT_CONFIG_PATH, "steps": {}}

    t_core = time.perf_counter()
    print(f"[ace-step-1.5][download] Downloading core shared components from {HF_MAIN_REPO} -> {root}", flush=True)
    snapshot_download(
        repo_id=HF_MAIN_REPO,
        local_dir=str(root),
        ignore_patterns=["*.md", ".gitattributes", "acestep-v15-turbo", "acestep-v15-turbo/**"],
    )
    summary["steps"]["core"] = {"elapsed_s": round(time.perf_counter() - t_core, 2)}

    t_xl = time.perf_counter()
    xl_dir = root / DIT_CONFIG_PATH
    marker = xl_dir / ".bf16_converted"
    if not marker.is_file():
        conv = _download_and_convert_xl_shard_by_shard(xl_dir, repo_id=HF_XL_TURBO_REPO, label="XL-Turbo")
    else:
        conv = {"converted_shards": 0, "cached_bf16": True}
    synced = _sync_code_files_cpu(xl_dir, DIT_CODE_VARIANT)
    summary["steps"]["xl_turbo"] = {
        "elapsed_s": round(time.perf_counter() - t_xl, 2),
        "bf16_conversion": conv,
        "synced_code": synced,
    }
    print(f"[ace-step-1.5][download] xl-turbo ready in {summary['steps']['xl_turbo']['elapsed_s']}s ({conv})", flush=True)

    assert_weights_prepopulated(root)
    weights_vol.commit()
    summary["total_elapsed_s"] = round(time.perf_counter() - t0, 2)
    print(f"[ace-step-1.5][download] Volume committed in {summary['total_elapsed_s']}s", flush=True)
    return summary
