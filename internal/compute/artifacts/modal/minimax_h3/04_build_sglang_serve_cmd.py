def _build_sglang_serve_cmd(
    attention_profile: str,
    enable_lora: Optional[bool] = None,
    port: int = SGLANG_PORT,
    sparsity: Optional[float] = None,
    skip_first_steps: Optional[int] = None,
    text_encoder_mode: Optional[str] = None,
    lora_cfg: Optional[Dict[str, Any]] = None,
) -> List[str]:
    eff_sparsity = TIER_SPARSITY if sparsity is None else float(sparsity)
    eff_skip = TIER_SKIP_FIRST_STEPS if skip_first_steps is None else int(skip_first_steps)
    eff_te_mode = (TEXT_ENCODER_MODE if text_encoder_mode is None else str(text_encoder_mode)).strip().lower()

    if attention_profile == "sage_fp8":
        attn_cfg = json.dumps(
            {
                "compute_mode": "sage_fp8",
                "sparsity": eff_sparsity,
                "skip_first_steps": eff_skip,
                "min_seq_len": 4096,
            },
            separators=(",", ":"),
        )
        attn_args = [
            "--attention-backend",
            "subblock_sparse_attn",
            "--component-attention-backends",
            "text_encoder=torch_sdpa",
            "--attention-backend-config",
            attn_cfg,
        ]
    elif attention_profile == "torch_sdpa":
        attn_args = ["--attention-backend", "torch_sdpa"]
    else:
        raise ValueError(f"Unsupported attention_profile: {attention_profile}")

    te_args: List[str] = []
    if eff_te_mode == "nvfp4_awq":
        te_args = [
            "--component-weights-paths.text_encoder",
            str(Path(NVFP4_TE_DIR) / NVFP4_TE_FILENAME),
        ]
    elif eff_te_mode != "bf16":
        raise ValueError(f"Unsupported text_encoder_mode: {eff_te_mode}")

    eff_lora_cfg = lora_cfg if lora_cfg is not None else _TIER_CFG.get("lora_cfg")
    use_lora = bool(eff_lora_cfg) if enable_lora is None else (bool(enable_lora) and bool(eff_lora_cfg))
    lora_args: List[str] = []
    if use_lora and eff_lora_cfg:
        lora_args = [
            "--lora-path",
            str(eff_lora_cfg["dir"]),
            "--lora-weight-name",
            str(eff_lora_cfg["weight_name"]),
            "--lora-nickname",
            str(eff_lora_cfg["nickname"]),
            "--lora-scale",
            str(eff_lora_cfg.get("scale", 1.0)),
            "--lora-merge-mode",
            "auto",
        ]
        if eff_lora_cfg.get("alpha") is not None:
            lora_args.extend(["--lora-alpha", str(int(eff_lora_cfg["alpha"]))])

    return [
        "/opt/sglang/bin/sglang",
        "serve",
        "--model-path",
        BASE_MODEL_DIR,
        "--model-variant",
        "hybrid",
        "--component-weights-paths.transformer",
        HYBRID_MODEL_DIR,
        "--quantization",
        "mxfp8",
        *te_args,
        *lora_args,
        "--num-gpus",
        "1",
        "--tp-size",
        "1",
        "--ulysses-degree",
        "1",
        "--ring-degree",
        "1",
        "--encoder-parallel",
        "auto",
        "--use-fsdp-inference",
        "false",
        "--enable-cfg-parallel",
        "false",
        "--performance-mode",
        "memory",
        "--layerwise-offload-components",
        "text_encoder,vae",
        "--layerwise-resident-layers",
        "video_vae=36",
        "--component-precisions.video_vae",
        "bf16",
        "--dit-cpu-offload",
        "false",
        "--pin-cpu-memory",
        "false",
        "--enable-breakable-cuda-graph",
        "false",
        "--minimax-h3-adaln-online",
        "false",
        *attn_args,
        "--enable-torch-compile",
        "false",
        "--warmup-mode",
        "off",
        "--batching-max-size",
        "1",
        "--strict-ports",
        "true",
        "--host",
        "127.0.0.1",
        "--port",
        str(port),
    ]


def _tail_file(path: Path, max_lines: int = 60) -> str:
    if not path.is_file():
        return ""
    lines = path.read_text(encoding="utf-8", errors="replace").splitlines()
    return "\n".join(lines[-max_lines:])


def _start_local_sglang(
    attention_profile: str,
    enable_lora: Optional[bool] = None,
    port: int = SGLANG_PORT,
    ready_timeout_s: int = 900,
    log_path: Optional[Path] = None,
    sparsity: Optional[float] = None,
    skip_first_steps: Optional[int] = None,
    text_encoder_mode: Optional[str] = None,
    lora_cfg: Optional[Dict[str, Any]] = None,
) -> Tuple[subprocess.Popen, Any, str, float]:
    cmd = _build_sglang_serve_cmd(
        attention_profile=attention_profile,
        enable_lora=enable_lora,
        port=port,
        sparsity=sparsity,
        skip_first_steps=skip_first_steps,
        text_encoder_mode=text_encoder_mode,
        lora_cfg=lora_cfg,
    )
    eff_log_path = log_path or Path(f"/tmp/sglang_{port}.log")
    eff_log_path.parent.mkdir(parents=True, exist_ok=True)
    log_fh = eff_log_path.open("w", encoding="utf-8")

    env = os.environ.copy()
    env["PYTORCH_CUDA_ALLOC_CONF"] = "expandable_segments:True"

    t0 = time.perf_counter()
    proc = subprocess.Popen(
        cmd,
        stdout=log_fh,
        stderr=subprocess.STDOUT,
        env=env,
        start_new_session=True,
    )

    models_url = f"http://127.0.0.1:{port}/v1/models"
    deadline = time.monotonic() + ready_timeout_s
    served_model_id = BASE_MODEL_DIR
    while True:
        if proc.poll() is not None:
            log_fh.flush()
            tail = _tail_file(eff_log_path, 60)
            raise RuntimeError(f"sglang serve exited early (rc={proc.returncode}):\n{tail}")
        try:
            with urllib.request.urlopen(models_url, timeout=3.0) as resp:
                if resp.status == 200:
                    data = json.loads(resp.read().decode("utf-8"))
                    items = data.get("data") or []
                    if items and isinstance(items[0], dict) and items[0].get("id"):
                        served_model_id = str(items[0]["id"])
                    break
        except Exception:
            pass
        if time.monotonic() > deadline:
            log_fh.flush()
            tail = _tail_file(eff_log_path, 60)
            _stop_local_sglang(proc, log_fh)
            raise TimeoutError(f"Timed out waiting for sglang on port {port} after {ready_timeout_s}s:\n{tail}")
        time.sleep(1.5)

    load_s = round(time.perf_counter() - t0, 3)
    return proc, log_fh, served_model_id, load_s


def _stop_local_sglang(proc: Optional[subprocess.Popen], log_fh: Any = None) -> None:
    import signal

    if proc is not None and proc.poll() is None:
        try:
            os.killpg(os.getpgid(proc.pid), signal.SIGTERM)
        except Exception:
            proc.terminate()
        try:
            proc.wait(timeout=20)
        except Exception:
            try:
                os.killpg(os.getpgid(proc.pid), signal.SIGKILL)
            except Exception:
                proc.kill()
            try:
                proc.wait(timeout=10)
            except Exception:
                pass
    if log_fh is not None:
        try:
            log_fh.close()
        except Exception:
            pass


def _submit_and_poll_sglang(
    sglang_url: str,
    body: Dict[str, Any],
    out_mp4: Path,
    timeout_s: int = 1600,
    on_progress: Optional[Callable[[int], None]] = None,
) -> float:
    t0 = time.perf_counter()
    req = urllib.request.Request(
        f"{sglang_url}/v1/videos",
        data=json.dumps(body, ensure_ascii=False).encode("utf-8"),
        headers={"Content-Type": "application/json", "Accept": "application/json"},
        method="POST",
    )
    with urllib.request.urlopen(req, timeout=60) as resp:
        submitted = json.loads(resp.read().decode("utf-8"))
    upstream_id = str(submitted.get("id") or "").strip()
    if not upstream_id:
        raise RuntimeError(f"SGLang returned no video id: {submitted}")

    deadline = time.monotonic() + timeout_s
    last_prog = 5
    while True:
        if time.monotonic() > deadline:
            raise TimeoutError(f"SGLang generation timed out after {timeout_s}s")
        with urllib.request.urlopen(f"{sglang_url}/v1/videos/{upstream_id}", timeout=30) as resp:
            st = json.loads(resp.read().decode("utf-8"))
        status = str(st.get("status") or "").lower()
        if isinstance(st.get("progress"), (int, float)):
            p_val = max(last_prog, min(95, int(st["progress"])))
        else:
            elapsed_now = time.perf_counter() - t0
            p_val = max(last_prog, min(90, 10 + int(elapsed_now * 1.2)))
        if p_val != last_prog:
            last_prog = p_val
            if on_progress is not None:
                on_progress(last_prog)
        if status == "completed":
            break
        if status in ("failed", "error", "cancelled"):
            err_obj = st.get("error")
            err_msg = err_obj.get("message") if isinstance(err_obj, dict) else str(err_obj or status)
            raise RuntimeError(f"SGLang generation failed: {err_msg}")
        time.sleep(1.5)

    out_mp4.parent.mkdir(parents=True, exist_ok=True)
    tmp_mp4 = out_mp4.with_suffix(f".tmp.{os.getpid()}.mp4")
    with urllib.request.urlopen(f"{sglang_url}/v1/videos/{upstream_id}/content", timeout=180) as resp:
        with tmp_mp4.open("wb") as f:
            shutil.copyfileobj(resp, f)
    if not tmp_mp4.is_file() or tmp_mp4.stat().st_size == 0:
        tmp_mp4.unlink(missing_ok=True)
        raise RuntimeError("SGLang returned empty MP4 output")
    os.replace(tmp_mp4, out_mp4)
    return round(time.perf_counter() - t0, 3)


# ---------------------------------------------------------------------------
# W1 / W2 / W3 Audio Helpers (Mute Strip, Ref-Video Probe, Mastering QA)
# ---------------------------------------------------------------------------

_NEGATED_SPEECH_RE = re.compile(
    r"\bno\s+(?:human\s+)?(?:voices?|speech|dialogue|talking|whispering|narration|singing)\b",
    re.IGNORECASE,
)


def _parse_bool_flag(raw: Any, default: bool = True) -> bool:
    if raw is None:
        return default
    if isinstance(raw, bool):
        return raw
    if isinstance(raw, (int, float)):
        return raw != 0
    txt = str(raw).strip().lower()
    if not txt:
        return default
    if txt in ("false", "0", "no", "off", "disabled", "none"):
        return False
    if txt in ("true", "1", "yes", "on", "enabled"):
        return True
    return default


def _prompt_has_speech(raw_prompt: str, final_prompt: str, num_ref_audios: int = 0) -> bool:
    if num_ref_audios > 0:
        return True
    if re.search(r"<d>|\(S[1-9]\)", str(final_prompt or ""), re.IGNORECASE):
        return True
    cleaned_raw = _NEGATED_SPEECH_RE.sub("", str(raw_prompt or ""))
    return bool(_SPEECH_HINT_RE.search(cleaned_raw))


def _probe_video_bitrate_kbps(mp4_path: Path) -> Optional[float]:
    try:
        raw = subprocess.check_output(
            [
                "ffprobe",
                "-v",
                "error",
                "-select_streams",
                "v:0",
                "-show_entries",
                "stream=bit_rate",
                "-of",
                "csv=p=0",
                str(mp4_path),
            ],
            text=True,
            timeout=5,
        ).strip()
        if raw and raw.isdigit():
            return round(int(raw) / 1000.0, 1)
    except Exception:
        pass
    return None


def _probe_file_has_audio(media_path: Path) -> Optional[bool]:
    """Return True if media_path has >=1 audio stream, False if 0, None if ffprobe fails."""
    try:
        proc = subprocess.run(
            [
                "ffprobe",
                "-v",
                "error",
                "-select_streams",
                "a",
                "-show_entries",
                "stream=index",
                "-of",
                "csv=p=0",
                str(media_path),
            ],
            capture_output=True,
            text=True,
            timeout=5,
        )
        if proc.returncode != 0:
            return None
        return bool((proc.stdout or "").strip())
    except Exception:
        return None


def _strip_audio_lossless(mp4_path: Path) -> Dict[str, Any]:
    """W1: Losslessly remux MP4 without audio streams (-c:v copy -an)."""
    t0 = time.perf_counter()
    tmp_mp4 = mp4_path.with_suffix(f".muted.{os.getpid()}.mp4")
    try:
        subprocess.run(
            [
                "ffmpeg",
                "-y",
                "-v",
                "error",
                "-i",
                str(mp4_path),
                "-c:v",
                "copy",
                "-an",
                "-movflags",
                "+faststart",
                str(tmp_mp4),
            ],
            check=True,
            capture_output=True,
            timeout=60,
        )
        if not tmp_mp4.is_file() or tmp_mp4.stat().st_size == 0:
            raise RuntimeError("Lossless audio strip produced empty MP4")
        os.replace(tmp_mp4, mp4_path)
    except Exception:
        tmp_mp4.unlink(missing_ok=True)
        raise

    has_audio = _probe_file_has_audio(mp4_path)
    if has_audio is True:
        raise RuntimeError("Audio stream still present after lossless mute remux")
    return {
        "mode": "muted_lossless",
        "audio_stripped": True,
        "has_audio": False,
        "elapsed_ms": round((time.perf_counter() - t0) * 1000.0, 1),
    }


def _analyze_audio_spectrum(mp4_path: Path) -> Dict[str, Any]:
    """Compute RMS, Peak, clipping ratio, >4kHz energy ratio, and spectral flatness."""
    has_audio = _probe_file_has_audio(mp4_path)
    if has_audio is False:
        return {"has_audio": False}

    import numpy as np

    sr = 32000
    proc = subprocess.run(
        [
            "ffmpeg",
            "-v",
            "error",
            "-i",
            str(mp4_path),
            "-vn",
            "-ac",
            "1",
            "-ar",
            str(sr),
            "-f",
            "f32le",
            "-",
        ],
        capture_output=True,
        timeout=30,
    )
    if proc.returncode != 0 or not proc.stdout:
        return {"has_audio": bool(has_audio), "probe_error": True}

    samples = np.frombuffer(proc.stdout, dtype=np.float32)
    if samples.size < 256:
        return {
            "has_audio": True,
            "rms_dbfs": -96.0,
            "peak_dbfs": -96.0,
            "clipped_ratio": 0.0,
            "high_freq_ratio_4k": 0.0,
            "spectral_flatness": 0.0,
        }

    rms = float(np.sqrt(np.mean(samples * samples)))
    peak = float(np.max(np.abs(samples)))
    rms_dbfs = round(20.0 * math.log10(max(rms, 1e-9)), 2)
    peak_dbfs = round(20.0 * math.log10(max(peak, 1e-9)), 2)
    clipped_ratio = round(float(np.mean(np.abs(samples) >= 0.995)), 6)

    n_fft = 2048
    hop = 1024
    if samples.size < n_fft:
        padded = np.zeros(n_fft, dtype=np.float32)
        padded[: samples.size] = samples
        frames = [padded]
    else:
        n_frames = 1 + (samples.size - n_fft) // hop
        frames = [samples[i * hop : i * hop + n_fft] for i in range(n_frames)]

    window = np.hanning(n_fft).astype(np.float32)
    freqs = np.fft.rfftfreq(n_fft, d=1.0 / sr)
    non_dc_mask = freqs > 0.0
    hf_mask = freqs >= 4000.0

    total_energy = 0.0
    hf_energy = 0.0
    flatness_vals: List[float] = []

    for frame in frames:
        if float(np.sqrt(np.mean(frame * frame))) < 1e-5:
            continue
        spec = np.fft.rfft(frame * window)
        power = (spec.real * spec.real + spec.imag * spec.imag).astype(np.float64)
        non_dc = power[non_dc_mask]
        frame_sum = float(np.sum(non_dc))
        if frame_sum <= 1e-18:
            continue
        total_energy += frame_sum
        hf_energy += float(np.sum(power[hf_mask]))
        arith_mean = float(np.mean(non_dc))
        geom_mean = float(math.exp(float(np.mean(np.log(non_dc + 1e-18)))))
        flatness_vals.append(min(1.0, max(0.0, geom_mean / max(arith_mean, 1e-18))))

    hf_ratio = round(hf_energy / total_energy, 4) if total_energy > 0.0 else 0.0
    spectral_flatness = round(float(np.median(flatness_vals)), 4) if flatness_vals else 0.0

    return {
        "has_audio": True,
        "rms_dbfs": rms_dbfs,
        "peak_dbfs": peak_dbfs,
        "clipped_ratio": clipped_ratio,
        "high_freq_ratio_4k": hf_ratio,
        "spectral_flatness": spectral_flatness,
    }
