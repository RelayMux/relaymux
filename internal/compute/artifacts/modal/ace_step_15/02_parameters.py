# ---------------------------------------------------------------------------
# Cost Accounting, Parameter Normalization & Fail-Fast Guards
# ---------------------------------------------------------------------------


def resolve_gpu_cost_per_sec_usd(gpu_spec: str = GPU_SPEC) -> float:
    clean = str(gpu_spec or "L4").strip().upper()
    if clean in GPU_COST_PER_SEC_BY_SPEC:
        return GPU_COST_PER_SEC_BY_SPEC[clean]
    for key, val in GPU_COST_PER_SEC_BY_SPEC.items():
        if key.upper() == clean:
            return val
    return L4_COST_PER_SEC_USD


def compute_true_container_rate_usd_per_sec(
    *,
    gpu_spec: str = GPU_SPEC,
    cpu_cores: float = WORKER_CPU,
    memory_mib: int = WORKER_MEMORY_MIB,
) -> float:
    """Exact Modal additive billing formula matching blueprints.mjs::computeModalContainerRatePerSecUsd."""
    gpu_rate = max(0.0, float(resolve_gpu_cost_per_sec_usd(gpu_spec)))
    cpu_rate = max(0.0, float(cpu_cores)) * MODAL_CPU_CORE_COST_PER_SEC_USD
    mem_gib = max(0.0, float(memory_mib)) / 1024.0
    mem_rate = mem_gib * MODAL_MEMORY_GIB_COST_PER_SEC_USD
    return round(gpu_rate + cpu_rate + mem_rate, 8)


def compute_inference_hard_timeout_sec(duration_sec: float) -> int:
    """Keep 90s SIGALRM fuse for <=240s tracks; scale smoothly up to 150s for 240-480s tracks."""
    base = INFERENCE_HARD_TIMEOUT_SEC
    dur = max(MIN_DURATION_SEC, float(duration_sec))
    if dur <= 240.0:
        return base
    extra = int(((dur - 240.0) + 3.999) // 4)
    max_allowed = max(base, min(180, WORKER_TIMEOUT - 30))
    return min(max_allowed, base + extra)


def _sanitize_error_message(msg: str) -> str:
    txt = str(msg or "Music generation failed").strip()
    txt = re.sub(r"https?://[^\s'\"<>]+", "[url]", txt)
    txt = re.sub(r"/(?:models|tmp|opt|root)/[^\s'\"<>]+", "[path]", txt)
    return txt[:600]


def normalize_vocal_language(raw: Any) -> str:
    if raw is None:
        return "unknown"
    txt = str(raw).strip().lower()
    if not txt:
        return "unknown"
    mapped = LANGUAGE_ALIASES.get(txt, txt)
    if mapped in VALID_VOCAL_LANGUAGES:
        return mapped
    raise ValueError(f"Unsupported vocal_language '{raw}'; expected ISO code like 'zh', 'en', 'ja', 'ko', 'yue', or 'unknown'")


def normalize_key_scale(raw: Any) -> str:
    if raw is None:
        return ""
    txt = str(raw).strip()
    if not txt or txt.lower() in ("auto", "none", "n/a"):
        return ""
    m = KEY_SCALE_SHORTHAND_RE.fullmatch(txt)
    if not m:
        raise ValueError(f"Invalid key_scale '{raw}'; expected e.g. 'C major', 'A minor', 'Am', 'F# minor'")
    note = m.group(1).upper()
    acc = m.group(2) or ""
    mode_raw = (m.group(3) or "major").lower()
    mode = "minor" if mode_raw in ("m", "min", "minor") else "major"
    return f"{note}{acc} {mode}"


def normalize_audio_format(raw: Any, default_fmt: str = "mp3") -> str:
    txt = str(raw or default_fmt).strip().lower()
    if txt not in VALID_AUDIO_FORMATS:
        raise ValueError(f"Unsupported audio_format '{raw}'; expected 'mp3', 'wav', or 'flac'")
    return txt


def _parse_optional_bool(raw: Any, param_name: str) -> Optional[bool]:
    if raw is None:
        return None
    if isinstance(raw, bool):
        return raw
    if isinstance(raw, (int, float)) and raw in (0, 1):
        return bool(raw)
    txt = str(raw).strip().lower()
    if not txt:
        return None
    if txt in ("true", "1", "yes", "on"):
        return True
    if txt in ("false", "0", "no", "off"):
        return False
    raise ValueError(f"Invalid boolean '{raw}' for parameter '{param_name}'")


def normalize_music_spec(body: Dict[str, Any]) -> Dict[str, Any]:
    """Validate and normalize a `/v1/audio/music` JSON payload into canonical worker spec."""
    if not isinstance(body, dict):
        raise ValueError("Request body must be a JSON object")

    prompt = str(body.get("prompt") or body.get("caption") or "").strip()
    raw_lyrics = str(body.get("lyrics") or "").strip()
    instrumental = bool(body.get("instrumental", False))

    if not prompt and not raw_lyrics:
        raise ValueError("Missing required parameter 'prompt' (or 'lyrics')")
    if len(prompt) > 2000:
        raise ValueError("Parameter 'prompt' exceeds 2000 characters")
    if len(raw_lyrics) > 4096:
        raise ValueError("Parameter 'lyrics' exceeds 4096 characters")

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

    for legacy_key in ("quality", "variant"):
        raw_legacy = body.get(legacy_key)
        if raw_legacy is not None and str(raw_legacy).strip() != "":
            raise ValueError(
                f"Parameter '{legacy_key}' is not supported; ace-step-1.5 is locked to single-tier 4B XL-Turbo"
            )

    key_scale = normalize_key_scale(body.get("key_scale") or body.get("keyscale"))
    audio_format = normalize_audio_format(body.get("audio_format") or body.get("response_format") or "mp3")

    if instrumental:
        lyrics = "[Instrumental]"
        vocal_language = "unknown"
        use_cot_language = False
    else:
        lyrics = raw_lyrics
        vocal_language = normalize_vocal_language(body.get("vocal_language"))
        use_cot_language = vocal_language == "unknown"

    seed = -1
    if body.get("seed") is not None and str(body.get("seed")).strip() != "":
        try:
            seed = int(body["seed"])
        except Exception as exc:
            raise ValueError(f"Invalid seed '{body.get('seed')}'") from exc
        if seed < -1 or seed > 2147483647:
            raise ValueError("Seed out of range [-1, 2147483647]")

    parsed_expand = _parse_optional_bool(body.get("expand_prompt"), "expand_prompt")
    parsed_cot_caption = _parse_optional_bool(body.get("use_cot_caption"), "use_cot_caption")
    if parsed_expand is not None and parsed_cot_caption is not None and parsed_expand != parsed_cot_caption:
        raise ValueError("Conflicting values provided for 'expand_prompt' and alias 'use_cot_caption'")
    explicit_expand = parsed_expand if parsed_expand is not None else parsed_cot_caption

    # Locked XL-Turbo 4B distillation invariants
    steps = LOCKED_INFERENCE_STEPS
    shift = LOCKED_SHIFT
    guidance_scale = LOCKED_GUIDANCE_SCALE

    raw_ref_audio = body.get("reference_audio")
    if raw_ref_audio is None or str(raw_ref_audio).strip() == "":
        raw_ref_audio = body.get("reference_audio_url")
    reference_audio = str(raw_ref_audio).strip() if raw_ref_audio is not None and str(raw_ref_audio).strip() != "" else None

    raw_ref_mode = body.get("reference_mode")
    has_ref_mode = raw_ref_mode is not None and str(raw_ref_mode).strip() != ""

    raw_cs = body.get("cover_strength")
    has_cs = raw_cs is not None and str(raw_cs).strip() != ""
    raw_acs = body.get("audio_cover_strength")
    has_acs = raw_acs is not None and str(raw_acs).strip() != ""
    raw_cns = body.get("cover_noise_strength")
    has_cns = raw_cns is not None and str(raw_cns).strip() != ""

    if not reference_audio:
        if has_ref_mode:
            raise ValueError("Parameter 'reference_mode' requires 'reference_audio'")
        if has_cs or has_acs:
            raise ValueError("Parameter 'cover_strength' / 'audio_cover_strength' requires 'reference_audio'")
        if has_cns:
            raise ValueError("Parameter 'cover_noise_strength' requires 'reference_audio' with reference_mode='cover'")
        reference_mode: Optional[str] = None
        audio_cover_strength: Optional[float] = None
        cover_noise_strength: float = DEFAULT_COVER_NOISE_STRENGTH
        # Pure text-to-music always enables 5Hz Music LM planning; short prompts (<40 chars) auto-enrich when unspecified
        thinking_enabled = True
        use_cot_caption = (len(prompt) < 40) if explicit_expand is None else explicit_expand
    else:
        if explicit_expand is not None:
            raise ValueError("Parameter 'expand_prompt' is only supported in text-to-music mode without 'reference_audio'")
        raw_mode_key = str(raw_ref_mode).strip().lower() if has_ref_mode else DEFAULT_REFERENCE_MODE
        reference_mode = REFERENCE_MODE_ALIASES.get(raw_mode_key)
        if reference_mode not in VALID_REFERENCE_MODES:
            raise ValueError(
                f"Unsupported reference_mode '{raw_ref_mode}'; expected 'style' or 'cover'"
            )

        cs_val: Optional[float] = None
        acs_val: Optional[float] = None
        cns_val: Optional[float] = None
        if has_cs:
            try:
                cs_val = float(raw_cs)
            except Exception as exc:
                raise ValueError(f"Invalid cover_strength '{raw_cs}'") from exc
            if cs_val < 0.0 or cs_val > 1.0:
                raise ValueError(f"cover_strength {cs_val} out of range [0.0, 1.0]")
        if has_acs:
            try:
                acs_val = float(raw_acs)
            except Exception as exc:
                raise ValueError(f"Invalid audio_cover_strength '{raw_acs}'") from exc
            if acs_val < 0.0 or acs_val > 1.0:
                raise ValueError(f"audio_cover_strength {acs_val} out of range [0.0, 1.0]")
        if cs_val is not None and acs_val is not None and abs(cs_val - acs_val) > 1e-6:
            raise ValueError("Conflicting values provided for 'cover_strength' and alias 'audio_cover_strength'")
        if has_cns:
            try:
                cns_val = float(raw_cns)
            except Exception as exc:
                raise ValueError(f"Invalid cover_noise_strength '{raw_cns}'") from exc
            if cns_val < 0.0 or cns_val > 1.0:
                raise ValueError(f"cover_noise_strength {cns_val} out of range [0.0, 1.0]")

        provided_strength = cs_val if cs_val is not None else acs_val
        # Both style and cover disable blind 5Hz LM so AceStepTimbreEncoder / continuous latent cover are never drowned
        thinking_enabled = False
        use_cot_caption = False
        if reference_mode == "style":
            if provided_strength is not None:
                raise ValueError("Parameter 'cover_strength' is only supported when reference_mode is 'cover'")
            if cns_val is not None:
                raise ValueError("Parameter 'cover_noise_strength' is only supported when reference_mode is 'cover'")
            audio_cover_strength = DEFAULT_STYLE_COVER_STRENGTH
            cover_noise_strength = 0.0
        else:
            audio_cover_strength = round(
                DEFAULT_COVER_STRENGTH if provided_strength is None else provided_strength,
                4,
            )
            cover_noise_strength = round(
                DEFAULT_COVER_NOISE_STRENGTH if cns_val is None else cns_val,
                4,
            )

    return {
        "prompt": prompt or "high quality studio produced song",
        "lyrics": lyrics,
        "instrumental": instrumental,
        "duration": round(duration, 2),
        "bpm": bpm,
        "key_scale": key_scale,
        "vocal_language": vocal_language,
        "use_cot_language": use_cot_language,
        "use_cot_caption": use_cot_caption,
        "config_path": DIT_CONFIG_PATH,
        "inference_steps": steps,
        "shift": shift,
        "guidance_scale": guidance_scale,
        "thinking": thinking_enabled,
        "audio_format": audio_format,
        "seed": seed,
        "reference_audio": reference_audio,
        "reference_mode": reference_mode,
        "audio_cover_strength": audio_cover_strength,
        "cover_noise_strength": cover_noise_strength,
        "output_upload_urls": body.get("output_upload_urls") if isinstance(body.get("output_upload_urls"), list) else None,
    }
