def validate_remote_url(raw_url: str) -> None:
    parsed = urllib.parse.urlparse(raw_url)
    if parsed.scheme not in ("http", "https") or not parsed.hostname:
        raise ValueError(f"Unsupported reference URL scheme or host: {parsed.scheme or 'empty'}")
    if parsed.username or parsed.password:
        raise ValueError("Reference URL must not contain embedded credentials")
    hostname = parsed.hostname.lower().rstrip(".")
    try:
        infos = socket.getaddrinfo(
            hostname,
            parsed.port or (443 if parsed.scheme == "https" else 80),
            type=socket.SOCK_STREAM,
        )
    except socket.gaierror as exc:
        raise ValueError(f"Failed to resolve reference host {hostname}: {exc}") from exc
    if not infos:
        raise ValueError(f"No IP addresses resolved for reference host {hostname}")

    for info in infos:
        ip_str = info[4][0]
        ip_obj = ipaddress.ip_address(ip_str)
        if isinstance(ip_obj, ipaddress.IPv6Address) and ip_obj.ipv4_mapped is not None:
            ip_obj = ip_obj.ipv4_mapped
        if (
            not ip_obj.is_global
            or ip_obj.is_private
            or ip_obj.is_loopback
            or ip_obj.is_link_local
            or ip_obj.is_multicast
            or ip_obj.is_reserved
            or ip_obj.is_unspecified
        ):
            raise ValueError(f"Blocked non-public reference IP {ip_obj} for host {hostname}")


class _SafeRedirectHandler(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        resolved = urllib.parse.urljoin(req.full_url, newurl)
        validate_remote_url(resolved)
        return super().redirect_request(req, fp, code, msg, headers, resolved)


def resolve_volume_input_uri(
    uri: str,
    *,
    weights_root: Union[Path, str] = WEIGHTS_ROOT,
    max_bytes: int = MAX_REF_AUDIO_BYTES,
) -> Path:
    """Resolve controlled same-volume URI `volume://<allowed_root>/<rel>` with strict traversal guard."""
    raw = str(uri or "").strip()
    if not raw.startswith("volume://"):
        raise ValueError("Invalid volume:// URI")
    rel = raw[len("volume://") :].lstrip("/")
    parts = Path(rel).parts
    if not parts or ".." in parts or parts[0] not in ALLOWED_VOLUME_INPUT_ROOTS:
        raise ValueError("Unsupported shared volume input prefix")
    root = Path(weights_root).resolve()
    allowed_base = (root / parts[0]).resolve()
    candidate = (root / rel).resolve()
    if not candidate.is_relative_to(allowed_base) or not candidate.is_file():
        raise ValueError("Shared volume reference audio missing or out of bounds")
    size = candidate.stat().st_size
    if size <= 0 or size > max_bytes:
        raise ValueError(f"Shared volume reference audio size invalid ({size} bytes; limit {max_bytes} bytes)")
    return candidate


def _pick_upload_ext(content_type: str, filename: str = "") -> str:
    clean_ct = str(content_type or "").split(";", 1)[0].strip().lower()
    if clean_ct in AUDIO_EXT_BY_MIME:
        return AUDIO_EXT_BY_MIME[clean_ct]
    if filename:
        suf = Path(str(filename)).suffix.lower()
        if re.fullmatch(r"\.[a-z0-9]{1,5}", suf):
            return suf
    guessed = mimetypes.guess_extension(clean_ct) if clean_ct else None
    if guessed and re.fullmatch(r"\.[a-z0-9]{1,5}", guessed.lower()):
        return guessed.lower()
    return ".audio"


def cleanup_uploaded_volume_input(
    uri: str,
    *,
    inputs_root: Union[Path, str] = INPUTS_DIR,
    weights_root: Union[Path, str] = WEIGHTS_ROOT,
) -> bool:
    raw = str(uri or "").strip()
    if not raw.startswith("volume://"):
        return False
    rel = raw[len("volume://") :].lstrip("/")
    uploads_dir = (Path(inputs_root) / "uploads").resolve()
    candidate = (Path(weights_root) / rel).resolve()
    if not candidate.is_relative_to(uploads_dir) or not candidate.is_file():
        return False
    try:
        candidate.unlink(missing_ok=True)
        return True
    except Exception:
        return False


def sweep_expired_uploaded_inputs(
    *,
    inputs_root: Union[Path, str] = INPUTS_DIR,
    ttl_sec: int = INPUT_UPLOAD_TTL_SEC,
    tmp_ttl_sec: int = INPUT_TMP_TTL_SEC,
    now_ts: Optional[float] = None,
) -> int:
    uploads_dir = (Path(inputs_root) / "uploads").resolve()
    if not uploads_dir.is_dir():
        return 0
    now = float(now_ts if now_ts is not None else time.time())
    removed = 0
    for entry in uploads_dir.iterdir():
        if not entry.is_file():
            continue
        try:
            age = now - entry.stat().st_mtime
            limit = tmp_ttl_sec if entry.name.endswith(".tmp") else ttl_sec
            if age > limit:
                entry.unlink(missing_ok=True)
                removed += 1
        except Exception:
            continue
    return removed


def stage_reference_audio(
    src: str,
    job_id: str,
    *,
    inputs_root: Union[Path, str] = INPUTS_DIR,
    max_bytes: int = MAX_REF_AUDIO_BYTES,
    download_timeout_s: int = 60,
) -> str:
    """Tier-1 CPU staging: fetch/decode reference audio into shared Volume `staged://` path (<=50 MiB)."""
    clean_id = str(job_id or "").strip()
    if not JOB_ID_RE.fullmatch(clean_id):
        raise ValueError("Invalid job_id for reference audio staging")

    src_clean = str(src or "").strip()
    if not src_clean:
        raise ValueError("Empty reference_audio")

    root = Path(inputs_root).resolve()
    root.mkdir(parents=True, exist_ok=True)

    if src_clean.startswith("volume://"):
        resolve_volume_input_uri(src_clean, weights_root=root.parent, max_bytes=max_bytes)
        return src_clean

    if src_clean.startswith("staged://"):
        staged_path = resolve_staged_reference_path(src_clean, inputs_root=root, max_bytes=max_bytes)
        rel = staged_path.resolve().relative_to(root).as_posix()
        return f"staged://{rel}"

    job_dir = (root / clean_id).resolve()
    if not job_dir.is_relative_to(root):
        raise ValueError("Resolved staging directory escaped inputs root")
    job_dir.mkdir(parents=True, exist_ok=True)

    def _safe_target(ext: str) -> Path:
        clean_ext = ext.lower() if re.fullmatch(r"\.[A-Za-z0-9]{1,5}", ext or "") else ".audio"
        candidate = (job_dir / f"ref_audio{clean_ext}").resolve()
        if not candidate.is_relative_to(job_dir):
            raise ValueError("Resolved reference path escaped job staging directory")
        return candidate

    m = DATA_URI_RE.match(src_clean)
    if m:
        mime, b64_data = m.group(1).lower(), re.sub(r"\s+", "", m.group(2))
        try:
            raw = base64.b64decode(b64_data, validate=True)
        except Exception as exc:
            raise ValueError(f"Invalid base64 reference_audio data URI: {exc}") from exc
        if len(raw) == 0 or len(raw) > max_bytes:
            raise ValueError(f"Inline reference audio size invalid ({len(raw)} bytes; limit {max_bytes} bytes)")
        ext = AUDIO_EXT_BY_MIME.get(mime) or mimetypes.guess_extension(mime) or ".audio"
        out = _safe_target(ext)
        out.write_bytes(raw)
        rel = out.resolve().relative_to(root).as_posix()
        return f"staged://{rel}"

    validate_remote_url(src_clean)
    opener = urllib.request.build_opener(
        urllib.request.ProxyHandler({}),
        _SafeRedirectHandler(),
    )
    req = urllib.request.Request(src_clean, headers={"User-Agent": "python-urllib/3.11"})
    out: Optional[Path] = None
    try:
        with opener.open(req, timeout=download_timeout_s) as resp:
            ctype = (resp.headers.get("Content-Type") or "").split(";")[0].strip().lower()
            clen_raw = resp.headers.get("Content-Length")
            if clen_raw:
                try:
                    if int(clen_raw) > max_bytes:
                        raise ValueError(f"Reference audio exceeds max limit ({max_bytes} bytes)")
                except ValueError as exc:
                    if "exceeds max limit" in str(exc):
                        raise
            ext = AUDIO_EXT_BY_MIME.get(ctype)
            if not ext:
                url_ext = Path(urllib.parse.urlparse(resp.geturl()).path).suffix.lower()
                ext = url_ext if 1 < len(url_ext) <= 6 else ".audio"
            out = _safe_target(ext)
            total = 0
            with out.open("wb") as f:
                while True:
                    chunk = resp.read(262144)
                    if not chunk:
                        break
                    total += len(chunk)
                    if total > max_bytes:
                        raise ValueError(f"Reference audio exceeds max limit ({max_bytes} bytes)")
                    f.write(chunk)
            if total == 0:
                raise ValueError("Reference audio file is empty")
    except Exception:
        if out is not None:
            out.unlink(missing_ok=True)
        shutil.rmtree(job_dir, ignore_errors=True)
        raise

    rel = out.resolve().relative_to(root).as_posix()
    return f"staged://{rel}"


def resolve_staged_reference_path(
    src: str,
    *,
    inputs_root: Union[Path, str] = INPUTS_DIR,
    max_bytes: int = MAX_REF_AUDIO_BYTES,
) -> Path:
    """Resolve a `staged://` or controlled `volume://` input on GPU worker; structurally forbids direct remote HTTP/HTTPS fetches on GPU."""
    src_clean = str(src or "").strip()
    if src_clean.startswith("volume://"):
        root = Path(inputs_root).resolve()
        return resolve_volume_input_uri(src_clean, weights_root=root.parent, max_bytes=max_bytes)
    if not src_clean.startswith("staged://"):
        raise ValueError(
            "GPU worker only accepts staged:// or volume:// reference audio; direct remote downloads inside GPU containers are forbidden"
        )
    rel = src_clean[len("staged://") :].lstrip("/")
    if not rel or ".." in Path(rel).parts:
        raise ValueError("Invalid staged reference audio path")
    root = Path(inputs_root).resolve()
    staged_path = (root / rel).resolve()
    if not staged_path.is_relative_to(root) or not staged_path.is_file():
        raise ValueError("Staged reference audio asset missing")
    size = staged_path.stat().st_size
    if size <= 0 or size > max_bytes:
        raise ValueError(f"Staged reference audio size invalid ({size} bytes; limit {max_bytes} bytes)")
    return staged_path


def cleanup_staged_reference(job_id: str, *, inputs_root: Union[Path, str] = INPUTS_DIR) -> bool:
    """Remove staged input directory for a job from shared Volume; returns True if directory existed."""
    clean_id = str(job_id or "").strip()
    if not clean_id or not JOB_ID_RE.fullmatch(clean_id):
        return False
    root = Path(inputs_root).resolve()
    target = (root / clean_id).resolve()
    if not target.is_relative_to(root) or not target.exists():
        return False
    shutil.rmtree(target, ignore_errors=True)
    return True


def _check_wav_has_audible_signal(wav_path: Path) -> bool:
    """Verify 16-bit PCM WAV contains non-silent audible samples."""
    try:
        import numpy as np

        with wave.open(str(wav_path), "rb") as wf:
            frames = wf.getnframes()
            if frames <= 0:
                return False
            peak = 0
            chunk_frames = 48000 * 10
            while True:
                raw = wf.readframes(chunk_frames)
                if not raw:
                    break
                arr = np.frombuffer(raw, dtype=np.int16)
                if arr.size:
                    local_peak = int(np.max(np.abs(arr.astype(np.int32))))
                    if local_peak > peak:
                        peak = local_peak
                        if peak >= 4:
                            return True
            return peak >= 4
    except ImportError:
        import array

        with wave.open(str(wav_path), "rb") as wf:
            if wf.getnframes() <= 0:
                return False
            while True:
                raw = wf.readframes(48000 * 5)
                if not raw:
                    break
                samples = array.array("h")
                samples.frombytes(raw)
                for s in samples:
                    if s >= 4 or s <= -4:
                        return True
            return False


def prepare_reference_audio_wav(
    staged_ref: str,
    work_dir: Path,
    *,
    inputs_root: Union[Path, str] = INPUTS_DIR,
    max_duration_sec: float = MAX_REF_AUDIO_DURATION_SEC,
) -> Dict[str, Any]:
    """Decode & normalize staged reference audio via ffmpeg to 48kHz stereo PCM_16 WAV and validate bounds."""
    src_path = resolve_staged_reference_path(staged_ref, inputs_root=inputs_root)
    work_dir.mkdir(parents=True, exist_ok=True)
    out_wav = (work_dir / "ref_48k_stereo.wav").resolve()

    cmd = [
        "ffmpeg",
        "-y",
        "-hide_banner",
        "-loglevel",
        "error",
        "-i",
        str(src_path),
        "-vn",
        "-sn",
        "-dn",
        "-ac",
        "2",
        "-ar",
        str(SAMPLE_RATE),
        "-c:a",
        "pcm_s16le",
        str(out_wav),
    ]
    proc = subprocess.run(cmd, capture_output=True, text=True, timeout=60)
    if proc.returncode != 0 or not out_wav.is_file() or out_wav.stat().st_size <= 44:
        err_snip = (proc.stderr or "").strip()[:200]
        raise ValueError(f"Reference audio could not be decoded into valid audio: {err_snip or 'empty or corrupted file'}")

    probe_cmd = [
        "ffprobe",
        "-v",
        "error",
        "-show_entries",
        "format=duration:stream=sample_rate,channels",
        "-of",
        "json",
        str(out_wav),
    ]
    pr = subprocess.run(probe_cmd, capture_output=True, text=True, timeout=30)
    if pr.returncode != 0:
        raise ValueError(f"Failed to probe normalized reference audio: {(pr.stderr or '')[:200]}")
    info = json.loads(pr.stdout or "{}")
    streams = [s for s in (info.get("streams") or []) if s.get("sample_rate")]
    if not streams:
        raise ValueError("Reference audio contains no valid audio stream")
    stream = streams[0]
    dur = float((info.get("format") or {}).get("duration") or 0.0)
    if dur <= 0.05:
        raise ValueError(f"Reference audio duration is invalid ({dur:.3f}s)")
    if dur > float(max_duration_sec) + 0.05:
        raise ValueError(
            f"Reference audio duration {dur:.2f}s exceeds maximum allowed {float(max_duration_sec):.0f}s"
        )
    if not _check_wav_has_audible_signal(out_wav):
        raise ValueError("Reference audio is silent; please provide audible reference music")

    return {
        "wav_path": out_wav,
        "duration_seconds": round(dur, 3),
        "sample_rate": int(stream.get("sample_rate") or SAMPLE_RATE),
        "channels": int(stream.get("channels") or 2),
        "size_bytes": out_wav.stat().st_size,
    }


def build_generation_params_kwargs(
    spec: Dict[str, Any],
    *,
    ref_wav_path: Optional[Union[Path, str]] = None,
) -> Dict[str, Any]:
    """Build upstream ACE-Step 1.5 GenerationParams kwargs for plain text2music, style reference, or cover (continuous latent cover-nofsq)."""
    raw_ref_mode = spec.get("reference_mode") if ref_wav_path else None
    ref_mode = REFERENCE_MODE_ALIASES.get(str(raw_ref_mode).strip().lower(), raw_ref_mode) if raw_ref_mode else None
    is_cover = ref_mode in COVER_REFERENCE_MODES and bool(ref_wav_path)
    is_style = ref_mode == "style" and bool(ref_wav_path)

    if is_cover:
        # Canonical "cover" routes directly to upstream continuous-latent "cover-nofsq" (bypasses lossy 5Hz FSQ)
        task_type = "cover-nofsq"
        instruction = DIT_COVER_INSTRUCTION
        effective_thinking = False
        effective_cot_metas = False
        effective_cot_caption = False
        effective_cot_language = False
        effective_cover_strength = (
            float(spec["audio_cover_strength"])
            if spec.get("audio_cover_strength") is not None
            else DEFAULT_COVER_STRENGTH
        )
        effective_cover_noise_strength = (
            float(spec["cover_noise_strength"])
            if spec.get("cover_noise_strength") is not None
            else DEFAULT_COVER_NOISE_STRENGTH
        )
    elif is_style:
        task_type = "text2music"
        instruction = DIT_TEXT2MUSIC_INSTRUCTION
        # Style reference permanently disables blind 5Hz LM so AceStepTimbreEncoder is never drowned
        effective_thinking = False
        effective_cover_strength = DEFAULT_STYLE_COVER_STRENGTH
        effective_cot_metas = False
        effective_cot_caption = False
        effective_cot_language = False
        # Must remain 0.0 for text2music to avoid upstream #1271 static noise leak
        effective_cover_noise_strength = 0.0
    else:
        task_type = "text2music"
        instruction = DIT_TEXT2MUSIC_INSTRUCTION
        effective_thinking = True
        effective_cot_metas = True
        effective_cot_caption = bool(spec.get("use_cot_caption", False))
        effective_cot_language = bool(spec.get("use_cot_language", False))
        effective_cover_strength = 1.0
        effective_cover_noise_strength = 0.0

    return {
        "task_type": task_type,
        # Upstream GenerationParams defaults instruction to text2music even when task_type="cover-nofsq";
        # match official job_generation_setup._resolve_instruction so cover activates TASK_INSTRUCTIONS["cover"].
        "instruction": instruction,
        "caption": spec["prompt"],
        "lyrics": spec["lyrics"],
        "instrumental": bool(spec["instrumental"]),
        "vocal_language": spec["vocal_language"],
        "bpm": spec["bpm"],
        "keyscale": spec["key_scale"],
        "duration": float(spec["duration"]),
        "inference_steps": LOCKED_INFERENCE_STEPS,
        "seed": int(spec["seed"]),
        "guidance_scale": LOCKED_GUIDANCE_SCALE,
        "shift": LOCKED_SHIFT,
        "reference_audio": str(ref_wav_path) if is_style else None,
        "src_audio": str(ref_wav_path) if is_cover else None,
        "audio_cover_strength": effective_cover_strength,
        "cover_noise_strength": effective_cover_noise_strength,
        "enable_normalization": True,
        "normalization_db": -1.0,
        "thinking": effective_thinking,
        "use_cot_metas": effective_cot_metas,
        "use_cot_caption": effective_cot_caption,
        "use_cot_language": effective_cot_language,
        "use_constrained_decoding": True,
    }
