# ---------------------------------------------------------------------------
# Request Normalization, Pinyin-Safe Chunking, Offline Weights & Audio Utils
# ---------------------------------------------------------------------------

_CJK_CHAR_RE = re.compile(r"[\u3400-\u9fff\u3040-\u30ff\uac00-\ud7af]")
_PRIVATE_URI_RE = re.compile(r"(?:volume|staged|file)://", re.IGNORECASE)
_PINYIN_TAG_RE = re.compile(r"<[^<>|]+\|[A-Za-z]+[1-5]?>")


def _detect_language(text: str) -> str:
    clean = _PINYIN_TAG_RE.sub("", text or "")
    non_ws = re.sub(r"\s+", "", clean)
    if not non_ws:
        return "ZH"
    cjk = len(_CJK_CHAR_RE.findall(non_ws))
    return "ZH" if (cjk / len(non_ws)) >= 0.2 else "EN"


def _split_sentences_pinyin_safe(paragraph: str) -> List[str]:
    """Split on sentence punctuation without breaking decimals (68.5) or <字|PINYIN> tags."""
    text = paragraph.strip()
    if not text:
        return []
    out: List[str] = []
    start = 0
    in_tag = False
    n = len(text)
    i = 0
    while i < n:
        ch = text[i]
        if ch == "<":
            in_tag = True
            i += 1
            continue
        if ch == ">":
            in_tag = False
            i += 1
            continue
        if in_tag:
            i += 1
            continue
        is_cjk_end = ch in "。！？"
        is_ascii_end = ch in ".!?" and (
            i + 1 == n or text[i + 1].isspace() or text[i + 1] in "\"'”’）)]"
        )
        if ch == "." and i > 0 and i + 1 < n and text[i - 1].isdigit() and text[i + 1].isdigit():
            is_ascii_end = False
        if is_cjk_end or is_ascii_end:
            j = i + 1
            while j < n and text[j] in "。！？.!?\"'”’）)]":
                j += 1
            seg = text[start:j].strip()
            if seg:
                out.append(seg)
            start = j
            i = j
            continue
        i += 1
    tail = text[start:].strip()
    if tail:
        out.append(tail)
    return out


def chunk_speech_text(
    text: str,
    *,
    max_cjk_chars: int = 80,
    max_latin_chars: int = 240,
) -> List[str]:
    """Split long texts cleanly while keeping <字|PINYIN> tags and decimals intact."""
    clean = str(text or "").replace("\r\n", "\n").replace("\r", "\n").strip()
    if not clean:
        return []
    paragraphs = [re.sub(r"[ \t]+", " ", p).strip() for p in clean.split("\n") if p.strip()]
    chunks: List[str] = []
    for para in paragraphs:
        is_zh = _detect_language(para) == "ZH"
        limit = max_cjk_chars if is_zh else max_latin_chars
        sentences = _split_sentences_pinyin_safe(para)
        buf = ""
        for sent in sentences:
            if not buf:
                buf = sent
                continue
            joiner = "" if is_zh else " "
            if len(buf) + len(joiner) + len(sent) <= limit:
                buf = f"{buf}{joiner}{sent}"
            else:
                chunks.append(buf)
                buf = sent
        if buf:
            chunks.append(buf)
    if len(chunks) >= 2 and len(chunks[-1]) <= 6:
        joiner = "" if _detect_language(chunks[-2]) == "ZH" else " "
        chunks[-2] = f"{chunks[-2]}{joiner}{chunks[-1]}"
        chunks.pop()
    return chunks


def normalize_audio_format(raw_fmt: Any) -> str:
    fmt = str(raw_fmt or "mp3").strip().lower()
    if fmt not in AUDIO_FORMAT_MIME:
        raise ValueError(f"Unsupported audio format '{fmt}'; expected one of: mp3, wav, flac")
    return fmt


def _detect_audio_magic(raw: bytes) -> Optional[str]:
    if len(raw) < 12:
        return None
    if raw[:4] == b"RIFF" and raw[8:12] == b"WAVE":
        return ".wav"
    if raw[:4] == b"fLaC":
        return ".flac"
    if raw[:4] == b"OggS":
        return ".ogg"
    if raw[:3] == b"ID3" or (raw[0] == 0xFF and (raw[1] & 0xE0) == 0xE0):
        return ".mp3"
    if raw[4:8] == b"ftyp":
        return ".m4a"
    return None


def _decode_inline_audio(raw_val: Any, field_name: str, *, required: bool) -> Tuple[Optional[bytes], Optional[str]]:
    if raw_val is None:
        if required:
            raise ValueError(f"Missing required field: {field_name} (inline base64 audio prompt)")
        return None, None
    if not isinstance(raw_val, str) or not raw_val.strip():
        raise ValueError(f"{field_name} must be a non-empty base64 string or data:audio/... URI")
    val = raw_val.strip()
    if _PRIVATE_URI_RE.search(val) or re.match(r"^https?://", val, re.IGNORECASE):
        raise ValueError(f"{field_name} must be inline base64/data-URI, not a URL or volume URI")
    if val.startswith("data:"):
        header, sep, b64_part = val.partition(",")
        if not sep or not header.lower().startswith("data:audio/") or not header.lower().endswith(";base64"):
            raise ValueError(f"{field_name} data URI must use data:audio/<type>;base64,<payload>")
        val = b64_part.strip()
    try:
        audio_bytes = base64.b64decode(val, validate=True)
    except Exception as exc:
        raise ValueError(f"{field_name} is not valid base64") from exc
    if not audio_bytes or len(audio_bytes) > MAX_REFERENCE_AUDIO_BYTES:
        raise ValueError(f"{field_name} size must be between 1 byte and {MAX_REFERENCE_AUDIO_BYTES} bytes")
    ext = _detect_audio_magic(audio_bytes)
    if ext is None:
        raise ValueError(f"{field_name} payload is not a supported audio format (wav/mp3/flac/ogg/m4a)")
    return audio_bytes, ext


def decode_reference_and_emo_audio(
    body: Dict[str, Any],
) -> Tuple[bytes, str, Optional[bytes], Optional[str]]:
    """Decode required speaker reference_audio and optional emo_audio; strictly reject URLs."""
    for url_key in ("reference_audio_url", "prompt_audio_url", "emo_audio_url"):
        if body.get(url_key) is not None:
            raise ValueError(f"Send inline base64 audio instead of {url_key}")
    ref_raw = body.get("reference_audio")
    if ref_raw is None:
        ref_raw = body.get("prompt_audio")
    ref_bytes, ref_ext = _decode_inline_audio(ref_raw, "reference_audio", required=True)
    assert ref_bytes is not None and ref_ext is not None
    emo_bytes, emo_ext = _decode_inline_audio(body.get("emo_audio"), "emo_audio", required=False)
    return ref_bytes, ref_ext, emo_bytes, emo_ext


def normalize_speech_spec(body: Dict[str, Any]) -> Dict[str, Any]:
    if not isinstance(body, dict):
        raise ValueError("Request body must be a JSON object")

    raw_input = body.get("input")
    if raw_input is None:
        raw_input = body.get("text")
    if not isinstance(raw_input, str) or not raw_input.strip():
        raise ValueError("Missing required non-empty field: input")
    text = raw_input.strip()
    if len(text) > MAX_INPUT_CHARS:
        raise ValueError(f"input exceeds maximum length of {MAX_INPUT_CHARS} characters")
    if _PRIVATE_URI_RE.search(text):
        raise ValueError("input must not reference internal volume or file URIs")

    raw_rf = body.get("response_format")
    raw_af = body.get("audio_format")
    if raw_rf is not None and raw_af is not None:
        if normalize_audio_format(raw_rf) != normalize_audio_format(raw_af):
            raise ValueError("Conflicting response_format and audio_format values")
    audio_format = normalize_audio_format(raw_rf if raw_rf is not None else (raw_af if raw_af is not None else "mp3"))

    raw_lang = str(body.get("language") or "AUTO").strip().upper()
    if raw_lang not in VALID_LANGUAGES:
        raise ValueError(f"Unsupported language '{raw_lang}'; expected one of: AUTO, ZH, EN, JA, KO")
    lang = _detect_language(text) if raw_lang == "AUTO" else raw_lang

    duration_factor = 1.0
    if body.get("duration_factor") is not None and str(body.get("duration_factor")).strip() != "":
        try:
            duration_factor = float(body["duration_factor"])
        except (TypeError, ValueError) as exc:
            raise ValueError("duration_factor must be a finite number between 0.5 and 2.0") from exc
        if not math.isfinite(duration_factor) or duration_factor < 0.5 or duration_factor > 2.0:
            raise ValueError("duration_factor must be between 0.5 and 2.0")

    target_duration_ms: Optional[int] = None
    if body.get("target_duration_ms") is not None and str(body.get("target_duration_ms")).strip() != "":
        try:
            td = int(body["target_duration_ms"])
        except (TypeError, ValueError) as exc:
            raise ValueError("target_duration_ms must be an integer between 500 and 120000") from exc
        if td < 500 or td > 120000:
            raise ValueError("target_duration_ms must be between 500 and 120000")
        target_duration_ms = td

    speed = 1.0
    if body.get("speed") is not None and str(body.get("speed")).strip() != "":
        try:
            speed = float(body["speed"])
        except (TypeError, ValueError) as exc:
            raise ValueError("speed must be a finite number between 0.5 and 2.0") from exc
        if not math.isfinite(speed) or speed < 0.5 or speed > 2.0:
            raise ValueError("speed must be between 0.5 and 2.0")

    emo_alpha = 0.85
    if body.get("emo_alpha") is not None and str(body.get("emo_alpha")).strip() != "":
        try:
            emo_alpha = float(body["emo_alpha"])
        except (TypeError, ValueError) as exc:
            raise ValueError("emo_alpha must be a finite number between 0.0 and 1.0") from exc
        if not math.isfinite(emo_alpha) or emo_alpha < 0.0 or emo_alpha > 1.0:
            raise ValueError("emo_alpha must be between 0.0 and 1.0")

    emo_vector: Optional[List[float]] = None
    if body.get("emo_vector") is not None:
        raw_vec = body["emo_vector"]
        if not isinstance(raw_vec, list) or len(raw_vec) != 8:
            raise ValueError("emo_vector must be an 8-element float list [happy,angry,sad,afraid,disgusted,melancholic,surprised,calm]")
        parsed_vec: List[float] = []
        for item in raw_vec:
            try:
                v = float(item)
            except (TypeError, ValueError) as exc:
                raise ValueError("emo_vector elements must be finite floats in [0.0, 1.2]") from exc
            if not math.isfinite(v) or v < 0.0 or v > 1.2:
                raise ValueError("emo_vector elements must be in [0.0, 1.2]")
            parsed_vec.append(round(v, 4))
        emo_vector = parsed_vec

    emo_text = str(body.get("emo_text") or body.get("instructions") or body.get("style") or "").strip()
    if emo_text and _PRIVATE_URI_RE.search(emo_text):
        raise ValueError("emo_text/instructions must not contain private URIs")

    seed: Optional[int] = None
    if body.get("seed") is not None and str(body.get("seed")).strip() != "":
        try:
            seed_i = int(body["seed"])
        except (TypeError, ValueError) as exc:
            raise ValueError("seed must be an integer") from exc
        if seed_i >= 0:
            seed = seed_i

    normalize_loudness = True
    if body.get("normalize_loudness") is not None:
        if not isinstance(body["normalize_loudness"], bool):
            raise ValueError("normalize_loudness must be a boolean")
        normalize_loudness = body["normalize_loudness"]

    def _opt_float(key: str, lo: float, hi: float, default: Optional[float] = None) -> Optional[float]:
        raw = body.get(key)
        if raw is None or str(raw).strip() == "":
            return default
        try:
            v = float(raw)
        except (TypeError, ValueError) as exc:
            raise ValueError(f"{key} must be a finite number between {lo} and {hi}") from exc
        if not math.isfinite(v) or v < lo or v > hi:
            raise ValueError(f"{key} must be between {lo} and {hi}")
        return round(v, 4)

    def _opt_int(key: str, lo: int, hi: int, default: Optional[int] = None) -> Optional[int]:
        raw = body.get(key)
        if raw is None or str(raw).strip() == "":
            return default
        try:
            v = int(raw)
        except (TypeError, ValueError) as exc:
            raise ValueError(f"{key} must be an integer between {lo} and {hi}") from exc
        if v < lo or v > hi:
            raise ValueError(f"{key} must be between {lo} and {hi}")
        return v

    def _opt_bool(key: str, default: Optional[bool] = None) -> Optional[bool]:
        raw = body.get(key)
        if raw is None:
            return default
        if not isinstance(raw, bool):
            raise ValueError(f"{key} must be a boolean")
        return raw

    target_lufs = _opt_float("target_lufs", -24.0, -10.0, -16.0)
    pause_ms = _opt_int("pause_ms", 0, 2000, 220)
    max_chunk_chars = _opt_int("max_chunk_chars", 20, 400, None)
    disable_chunking = bool(_opt_bool("disable_chunking", False))
    slot_lock_min_factor = _opt_float("slot_lock_min_factor", 0.5, 1.0, SLOT_LOCK_MIN_FACTOR)
    slot_lock_max_factor = _opt_float("slot_lock_max_factor", 1.0, 2.0, SLOT_LOCK_MAX_FACTOR)
    slot_lock_tolerance_ms = _opt_int("slot_lock_tolerance_ms", 50, 2000, SLOT_LOCK_TOLERANCE_MS)
    temperature = _opt_float("temperature", 0.1, 1.5, None)
    top_p = _opt_float("top_p", 0.1, 1.0, None)
    top_k = _opt_int("top_k", 1, 100, None)
    repetition_penalty = _opt_float("repetition_penalty", 1.0, 20.0, None)
    num_beams = _opt_int("num_beams", 1, 5, None)
    interval_silence = _opt_int("interval_silence", 0, 2000, None)
    max_mel_tokens = _opt_int("max_mel_tokens", 100, 3000, None)
    max_text_tokens_per_segment = _opt_int("max_text_tokens_per_segment", 40, 300, None)
    use_random = _opt_bool("use_random", None)

    has_emo_audio = body.get("emo_audio") is not None
    if has_emo_audio:
        mode = "controllable_clone"
    elif emo_vector is not None or emo_text:
        mode = "controllable_clone"
    else:
        mode = "zero_shot_clone"

    # When target_duration_ms is given on a single utterance, keep as 1 chunk so closed-loop 2-pass locks exact slot!
    if disable_chunking or (target_duration_ms is not None and len(text) <= 320):
        chunks = [text]
    elif max_chunk_chars is not None:
        chunks = chunk_speech_text(text, max_cjk_chars=max_chunk_chars, max_latin_chars=max_chunk_chars)
    else:
        chunks = chunk_speech_text(text)
    if not chunks:
        raise ValueError("input produced no speakable chunks")
    if len(chunks) > MAX_CHUNKS_PER_JOB:
        raise ValueError(f"input splits into {len(chunks)} chunks, exceeding limit of {MAX_CHUNKS_PER_JOB}")

    return {
        "input": text,
        "chunks": chunks,
        "language": lang,
        "mode": mode,
        "audio_format": audio_format,
        "duration_factor": round(duration_factor, 3),
        "target_duration_ms": target_duration_ms,
        "slot_lock_min_factor": slot_lock_min_factor,
        "slot_lock_max_factor": slot_lock_max_factor,
        "slot_lock_tolerance_ms": slot_lock_tolerance_ms,
        "speed": round(speed, 3),
        "emo_alpha": round(emo_alpha, 3),
        "emo_vector": emo_vector,
        "emo_text": emo_text,
        "has_emo_audio": has_emo_audio,
        "pause_ms": pause_ms,
        "max_chunk_chars": max_chunk_chars,
        "disable_chunking": disable_chunking,
        "normalize_loudness": normalize_loudness,
        "target_lufs": target_lufs,
        "temperature": temperature,
        "top_p": top_p,
        "top_k": top_k,
        "repetition_penalty": repetition_penalty,
        "num_beams": num_beams,
        "interval_silence": interval_silence,
        "max_mel_tokens": max_mel_tokens,
        "max_text_tokens_per_segment": max_text_tokens_per_segment,
        "use_random": use_random,
        "seed": seed,
        "character_count": len(text),
    }


def compute_closed_loop_duration_factor(
    pass1_ms: int,
    target_ms: int,
    *,
    tolerance_ms: int = SLOT_LOCK_TOLERANCE_MS,
    min_factor: float = SLOT_LOCK_MIN_FACTOR,
    max_factor: float = SLOT_LOCK_MAX_FACTOR,
) -> Optional[float]:
    """Return calibrated duration_factor for Pass 2 if Pass 1 drifts beyond tolerance_ms, else None."""
    if pass1_ms <= 200 or target_ms <= 200:
        return None
    if abs(pass1_ms - target_ms) <= tolerance_ms:
        return None
    raw = float(target_ms) / float(pass1_ms)
    clamped = max(min_factor, min(max_factor, raw))
    if abs(clamped - 1.0) < 0.03:
        return None
    return round(clamped, 2)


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
