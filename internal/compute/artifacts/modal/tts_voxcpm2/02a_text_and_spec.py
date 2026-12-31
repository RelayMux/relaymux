# ---------------------------------------------------------------------------
# Voice Presets, Anti-BGM Prompt Hygiene, Smart Long-Text Chunking & Specs
# ---------------------------------------------------------------------------

VOICE_PRESETS: Dict[str, str] = {
    # OpenAI-compatible aliases (dry studio vocals, zero background music cues)
    "alloy": "Clear, balanced studio voice, natural calm broadcast pacing, clean dry studio vocal",
    "echo": "Warm, resonant male narrator voice, articulate studio pacing, clean dry studio vocal",
    "fable": "Expressive storytelling voice, clear warm articulation, clean dry studio vocal",
    "onyx": "Deep, authoritative baritone male studio voice, measured resonant delivery, clean dry studio vocal",
    "nova": "Bright, crisp young female studio voice, energetic clear articulation, clean dry studio vocal",
    "shimmer": "Soft, gentle warm female voice, smooth reassuring delivery, clean dry studio vocal",
    # Curated Chinese & English dubbing presets
    "zh_anchor_male": "成熟稳重的男性科技解说主播，语速从容舒缓，吐字清晰有停顿，安静录音棚纯净干声",
    "zh_drama_female": "25岁左右音色清亮有质感的中国年轻女性影视配音演员，吐字清晰自然，安静录音棚纯净干声",
    "zh_promo_male": "低沉浑厚充满磁性的男性品牌播音旁白，语速从容大气，吐字饱满留白自然，安静录音棚无背景音纯净干声",
    "en_narrator_male": "Confident warm male tech narrator, crisp broadcast studio articulation, clean dry studio vocal",
    "en_narrator_female": "Warm articulate female broadcast narrator, natural studio clarity, clean dry studio vocal",
}

_CJK_CHAR_RE = re.compile(r"[\u3400-\u9fff\u3040-\u30ff\uac00-\ud7af]")
_PRIVATE_URI_RE = re.compile(r"(?:volume|staged|file)://", re.IGNORECASE)

# Words empirically proven to trigger background synth/whoosh BGM hallucination in VoxCPM2 VoiceDesign.
_BGM_TRIGGER_REPLACEMENTS: Tuple[Tuple[re.Pattern, str], ...] = (
    (re.compile(r"电影预告片|影视预告片|预告片", re.IGNORECASE), "品牌播音旁白"),
    (re.compile(r"商业宣传片|品牌宣传片|宣传片", re.IGNORECASE), "品牌播音旁白"),
    (re.compile(r"背景音乐|背景配乐|配乐|伴奏|音效|交响乐|史诗配乐|混响|BGM", re.IGNORECASE), ""),
    (re.compile(r"\b(?:movie\s+trailer|film\s+trailer|trailer|soundtrack|background\s+music|bgm|cinematic\s+score|epic\s+music|orchestral\s+score|music\s+bed|reverb|echoes?)\b", re.IGNORECASE), ""),
)

_DRY_STUDIO_ZH_CUE = "安静录音棚无背景音纯净干声"
_DRY_STUDIO_EN_CUE = "clean dry studio vocal with no background music"


def _has_cjk(text: str) -> bool:
    return bool(_CJK_CHAR_RE.search(text or ""))


def sanitize_style_prompt(raw_style: str, *, has_reference: bool = False) -> str:
    """Sanitize VoiceDesign / Controllable Clone style prompts to prevent BGM hallucination and syntax break."""
    clean = str(raw_style or "").strip()
    if not clean:
        return ""
    # Strip parentheses so `(style)text` VoxCPM2 prompt framing can never be broken.
    clean = clean.replace("(", " ").replace(")", " ").replace("（", " ").replace("）", " ")
    for pat, repl in _BGM_TRIGGER_REPLACEMENTS:
        clean = pat.sub(repl, clean)
    clean = re.sub(r"[，,、;；\s]{2,}", "，", clean) if _has_cjk(clean) else re.sub(r"[,\s]{2,}", ", ", clean)
    clean = clean.strip(" ,，、;；.")
    if not clean:
        return "" if has_reference else _DRY_STUDIO_EN_CUE
    if not has_reference:
        low = clean.lower()
        if _has_cjk(clean):
            if "干声" not in clean and "无背景" not in clean:
                clean = f"{clean}，{_DRY_STUDIO_ZH_CUE}"
        else:
            if "dry studio" not in low and "no background music" not in low:
                clean = f"{clean}, {_DRY_STUDIO_EN_CUE}"
    return clean[:280].strip()


def _is_cjk_dominant(text: str) -> bool:
    non_ws = re.sub(r"\s+", "", text)
    if not non_ws:
        return False
    cjk_count = len(_CJK_CHAR_RE.findall(non_ws))
    return (cjk_count / len(non_ws)) >= 0.25


def _split_sentences_preserve_decimals(paragraph: str) -> List[str]:
    """Split a paragraph on sentence-ending punctuation without breaking decimals (68.5, 0.8) or URLs."""
    text = paragraph.strip()
    if not text:
        return []
    out: List[str] = []
    start = 0
    n = len(text)
    i = 0
    while i < n:
        ch = text[i]
        is_cjk_end = ch in "。！？"
        is_ascii_end = ch in ".!?" and (
            i + 1 == n or text[i + 1].isspace() or text[i + 1] in "\"'”’）)]"
        )
        # Never split inside decimal numbers like 68.5 or 0.8 or abbreviations like Dr. / Mr.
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


def _split_long_clause(sentence: str, max_chars: int) -> List[str]:
    """Sub-split an overly long sentence on commas/semicolons/spaces so no chunk exceeds max_chars."""
    if len(sentence) <= max_chars:
        return [sentence]
    # Try clause punctuation first.
    parts = [p.strip() for p in re.split(r"(?<=[，、；;,:：])", sentence) if p.strip()]
    if len(parts) > 1:
        merged: List[str] = []
        buf = ""
        for p in parts:
            if not buf:
                buf = p
            elif len(buf) + len(p) <= max_chars:
                buf = f"{buf}{p}" if _has_cjk(buf) else f"{buf} {p}".strip()
            else:
                merged.append(buf)
                buf = p
        if buf:
            merged.append(buf)
        if all(len(m) <= max_chars for m in merged):
            return merged
        final: List[str] = []
        for m in merged:
            if len(m) <= max_chars:
                final.append(m)
            else:
                final.extend(_hard_split_text(m, max_chars))
        return final
    return _hard_split_text(sentence, max_chars)


def _hard_split_text(text: str, max_chars: int) -> List[str]:
    out: List[str] = []
    rem = text.strip()
    while len(rem) > max_chars:
        cut = max_chars
        # Prefer whitespace boundary for Latin text.
        if not _is_cjk_dominant(rem[:max_chars]):
            ws = rem.rfind(" ", int(max_chars * 0.5), max_chars + 1)
            if ws > 0:
                cut = ws
        piece = rem[:cut].strip()
        if piece:
            out.append(piece)
        rem = rem[cut:].strip()
    if rem:
        out.append(rem)
    return out


def chunk_speech_text(
    text: str,
    *,
    max_cjk_chars: int = 55,
    max_latin_chars: int = 200,
) -> List[str]:
    """Split arbitrary-length speech scripts into natural, prosody-safe chunks for VoxCPM2."""
    clean = str(text or "").replace("\r\n", "\n").replace("\r", "\n").strip()
    if not clean:
        return []
    paragraphs = [re.sub(r"[ \t]+", " ", p).strip() for p in clean.split("\n") if p.strip()]
    chunks: List[str] = []
    for para in paragraphs:
        limit = max_cjk_chars if _is_cjk_dominant(para) else max_latin_chars
        sentences = _split_sentences_preserve_decimals(para)
        buf = ""
        for sent in sentences:
            pieces = _split_long_clause(sent, limit)
            for piece in pieces:
                if not buf:
                    buf = piece
                else:
                    joiner = "" if _is_cjk_dominant(buf + piece) else " "
                    if len(buf) + len(joiner) + len(piece) <= limit:
                        buf = f"{buf}{joiner}{piece}"
                    else:
                        chunks.append(buf)
                        buf = piece
        if buf:
            chunks.append(buf)

    # Merge tiny trailing fragment (<= 6 chars) into previous chunk when within 1.25x limit.
    if len(chunks) >= 2 and len(chunks[-1]) <= 6:
        prev = chunks[-2]
        last = chunks[-1]
        lim = int((max_cjk_chars if _is_cjk_dominant(prev) else max_latin_chars) * 1.25)
        joiner = "" if _is_cjk_dominant(prev + last) else " "
        if len(prev) + len(joiner) + len(last) <= lim:
            chunks[-2] = f"{prev}{joiner}{last}"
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


def decode_reference_audio(body: Dict[str, Any]) -> Tuple[Optional[bytes], Optional[str]]:
    """Decode inline base64/data-URI reference audio (<= 10 MiB); strictly rejects URLs and private URIs."""
    if body.get("reference_audio_url") is not None or body.get("prompt_audio_url") is not None:
        raise ValueError("Send inline base64 reference_audio instead of a URL")
    raw_val = body.get("reference_audio")
    if raw_val is None:
        raw_val = body.get("prompt_audio")
    if raw_val is None:
        return None, None
    if not isinstance(raw_val, str) or not raw_val.strip():
        raise ValueError("reference_audio must be a non-empty base64 string or data:audio/... URI")
    val = raw_val.strip()
    if _PRIVATE_URI_RE.search(val) or re.match(r"^https?://", val, re.IGNORECASE):
        raise ValueError("reference_audio must be inline base64/data-URI, not a URL or volume URI")
    if val.startswith("data:"):
        header, sep, b64_part = val.partition(",")
        if not sep or not header.lower().startswith("data:audio/") or not header.lower().endswith(";base64"):
            raise ValueError("reference_audio data URI must use data:audio/<type>;base64,<payload>")
        val = b64_part.strip()
    try:
        audio_bytes = base64.b64decode(val, validate=True)
    except Exception as exc:
        raise ValueError("reference_audio is not valid base64") from exc
    if not audio_bytes or len(audio_bytes) > MAX_REFERENCE_AUDIO_BYTES:
        raise ValueError(f"reference_audio size must be between 1 byte and {MAX_REFERENCE_AUDIO_BYTES} bytes")
    ext = _detect_audio_magic(audio_bytes)
    if ext is None:
        raise ValueError("reference_audio payload is not a supported audio format (wav/mp3/flac/ogg/m4a)")
    return audio_bytes, ext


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

    speed = 1.0
    if body.get("speed") is not None and str(body.get("speed")).strip() != "":
        try:
            speed = float(body["speed"])
        except (TypeError, ValueError) as exc:
            raise ValueError("speed must be a finite number between 0.5 and 2.0") from exc
        if not math.isfinite(speed) or speed < 0.5 or speed > 2.0:
            raise ValueError("speed must be between 0.5 and 2.0")

    cfg_value = 2.0
    if body.get("cfg_value") is not None and str(body.get("cfg_value")).strip() != "":
        try:
            cfg_value = float(body["cfg_value"])
        except (TypeError, ValueError) as exc:
            raise ValueError("cfg_value must be a finite number between 1.0 and 5.0") from exc
        if not math.isfinite(cfg_value) or cfg_value < 1.0 or cfg_value > 5.0:
            raise ValueError("cfg_value must be between 1.0 and 5.0")

    inference_timesteps = 10
    if body.get("inference_timesteps") is not None and str(body.get("inference_timesteps")).strip() != "":
        try:
            inference_timesteps = int(body["inference_timesteps"])
        except (TypeError, ValueError) as exc:
            raise ValueError("inference_timesteps must be an integer between 4 and 30") from exc
        if inference_timesteps < 4 or inference_timesteps > 30:
            raise ValueError("inference_timesteps must be between 4 and 30")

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
        raw_nl = body["normalize_loudness"]
        if not isinstance(raw_nl, bool):
            raise ValueError("normalize_loudness must be a boolean")
        normalize_loudness = raw_nl

    target_lufs = -16.0
    if body.get("target_lufs") is not None and str(body.get("target_lufs")).strip() != "":
        try:
            target_lufs = float(body["target_lufs"])
        except (TypeError, ValueError) as exc:
            raise ValueError("target_lufs must be a finite number between -24.0 and -10.0") from exc
        if not math.isfinite(target_lufs) or target_lufs < -24.0 or target_lufs > -10.0:
            raise ValueError("target_lufs must be between -24.0 and -10.0")

    pause_ms = 320
    if body.get("pause_ms") is not None and str(body.get("pause_ms")).strip() != "":
        try:
            pause_ms = int(body["pause_ms"])
        except (TypeError, ValueError) as exc:
            raise ValueError("pause_ms must be an integer between 0 and 2000") from exc
        if pause_ms < 0 or pause_ms > 2000:
            raise ValueError("pause_ms must be between 0 and 2000")

    max_chunk_chars: Optional[int] = None
    if body.get("max_chunk_chars") is not None and str(body.get("max_chunk_chars")).strip() != "":
        try:
            mc = int(body["max_chunk_chars"])
        except (TypeError, ValueError) as exc:
            raise ValueError("max_chunk_chars must be an integer between 20 and 400") from exc
        if mc < 20 or mc > 400:
            raise ValueError("max_chunk_chars must be between 20 and 400")
        max_chunk_chars = mc

    disable_chunking = False
    if body.get("disable_chunking") is not None:
        if not isinstance(body["disable_chunking"], bool):
            raise ValueError("disable_chunking must be a boolean")
        disable_chunking = body["disable_chunking"]

    sanitize_style = True
    if body.get("sanitize_style") is not None:
        if not isinstance(body["sanitize_style"], bool):
            raise ValueError("sanitize_style must be a boolean")
        sanitize_style = body["sanitize_style"]

    lock_chunk_timbre = True
    if body.get("lock_chunk_timbre") is not None:
        if not isinstance(body["lock_chunk_timbre"], bool):
            raise ValueError("lock_chunk_timbre must be a boolean")
        lock_chunk_timbre = body["lock_chunk_timbre"]

    normalize_text: Optional[bool] = None
    if body.get("normalize_text") is not None:
        if not isinstance(body["normalize_text"], bool):
            raise ValueError("normalize_text must be a boolean")
        normalize_text = body["normalize_text"]

    retry_badcase: Optional[bool] = None
    if body.get("retry_badcase") is not None:
        if not isinstance(body["retry_badcase"], bool):
            raise ValueError("retry_badcase must be a boolean")
        retry_badcase = body["retry_badcase"]

    retry_badcase_max_times: Optional[int] = None
    if body.get("retry_badcase_max_times") is not None and str(body.get("retry_badcase_max_times")).strip() != "":
        try:
            rt = int(body["retry_badcase_max_times"])
        except (TypeError, ValueError) as exc:
            raise ValueError("retry_badcase_max_times must be an integer between 1 and 10") from exc
        if rt < 1 or rt > 10:
            raise ValueError("retry_badcase_max_times must be between 1 and 10")
        retry_badcase_max_times = rt

    has_ref = body.get("reference_audio") is not None or body.get("prompt_audio") is not None
    raw_voice = str(body.get("voice") or "").strip()
    raw_inst = str(body.get("instructions") if body.get("instructions") is not None else (body.get("style") or "")).strip()
    if raw_voice and _PRIVATE_URI_RE.search(raw_voice):
        raise ValueError("voice must not contain private URIs")
    if raw_inst and _PRIVATE_URI_RE.search(raw_inst):
        raise ValueError("instructions must not contain private URIs")

    prompt_text = str(body.get("prompt_text") or "").strip()
    if prompt_text and not has_ref:
        raise ValueError("prompt_text requires reference_audio")

    # Resolve style description: explicit instructions override voice preset; otherwise map voice preset or treat custom voice text as descriptor.
    voice_desc = ""
    if raw_voice:
        voice_desc = VOICE_PRESETS.get(raw_voice.lower(), raw_voice)
    if has_ref:
        # In Controllable Clone mode, only pass style tag when caller explicitly gave instructions/style.
        style_raw = raw_inst
        mode = "continuation_clone" if prompt_text else ("controllable_clone" if style_raw else "zero_shot_clone")
    else:
        if voice_desc and raw_inst:
            style_raw = f"{voice_desc}，{raw_inst}" if _has_cjk(voice_desc + raw_inst) else f"{voice_desc}, {raw_inst}"
        elif raw_inst:
            style_raw = raw_inst
        elif voice_desc:
            style_raw = voice_desc
        else:
            style_raw = VOICE_PRESETS["zh_anchor_male" if _is_cjk_dominant(text) else "alloy"]
        mode = "voice_design"

    sanitized_style = (
        sanitize_style_prompt(style_raw, has_reference=has_ref)
        if sanitize_style
        else str(style_raw or "").replace("(", " ").replace(")", " ").strip()[:280]
    )
    if disable_chunking:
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
        "voice": raw_voice or ("zh_anchor_male" if _is_cjk_dominant(text) else "alloy"),
        "instructions": raw_inst,
        "sanitized_style": sanitized_style,
        "sanitize_style": sanitize_style,
        "lock_chunk_timbre": lock_chunk_timbre,
        "prompt_text": prompt_text,
        "mode": mode,
        "audio_format": audio_format,
        "speed": round(speed, 3),
        "cfg_value": round(cfg_value, 3),
        "inference_timesteps": inference_timesteps,
        "pause_ms": pause_ms,
        "max_chunk_chars": max_chunk_chars,
        "disable_chunking": disable_chunking,
        "normalize_loudness": normalize_loudness,
        "target_lufs": round(target_lufs, 2),
        "normalize_text": normalize_text,
        "retry_badcase": retry_badcase,
        "retry_badcase_max_times": retry_badcase_max_times,
        "seed": seed,
        "character_count": len(text),
    }
