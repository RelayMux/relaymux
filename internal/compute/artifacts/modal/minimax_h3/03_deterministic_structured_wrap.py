def deterministic_structured_wrap(normalized_prompt: str, ctx: ReferenceContext) -> str:
    body = normalized_prompt.strip()
    has_speech = bool(_SPEECH_HINT_RE.search(body)) or ctx.num_ref_audios > 0
    has_music = bool(_MUSIC_HINT_RE.search(body))
    sound_tail = "" if has_speech else " No human voices, no speech, no whispering, no dialogue."
    soundscape = (
        "Clean, warm, restrained natural ambience and subtle distinct physical foley matching the visual motion, "
        f"with soft low-end warmth and no harsh high-frequency hiss.{sound_tail}"
    )
    music_line = (
        "Subtle cinematic background score matching the pacing and atmosphere of the scene."
        if has_music
        else "N/A"
    )

    submode = ctx.submode
    if submode == "Ref2VA":
        subj_lines: List[str] = []
        ret_lines: List[str] = []
        ref_mentions: List[str] = []
        for i in range(1, ctx.num_ref_images + 1):
            subj_lines.append(f"<Subject {i}> is the visual reference subject shown in <Picture {i}>.")
            ret_lines.append(f"<Subject {i}>: fully_preserved")
            if f"<Picture {i}>" not in body and f"<Subject {i}>" not in body:
                ref_mentions.append(f"<Subject {i}> (from <Picture {i}>)")
        for i in range(1, ctx.num_ref_videos + 1):
            if i in ctx.silent_ref_video_indices:
                subj_lines.append(
                    f"<Video {i}> is a silent visual/motion reference asset (no audio track; reference visual motion and framing only)."
                )
                ret_lines.append(f"<Video {i}>: motion_and_visual_only")
            else:
                subj_lines.append(f"<Video {i}> is a reference video asset providing motion and visual context.")
                ret_lines.append(f"<Video {i}>: partially_preserved")
            if f"<Video {i}>" not in body:
                ref_mentions.append(f"<Video {i}>")
        for i in range(1, ctx.num_ref_audios + 1):
            subj_lines.append(f"<Audio {i}> is a reference audio asset providing voice or sound characteristics.")
            ret_lines.append(f"<Audio {i}>: reference")
            if f"<Audio {i}>" not in body:
                ref_mentions.append(f"<Audio {i}>")

        shot_prefix = "" if "[Shot 1]" in body else "[Shot 1] "
        mention_prefix = (f"Featuring {', '.join(ref_mentions)}: " if ref_mentions else "")
        assembled = (
            "subject_definitions:\n"
            + "\n".join(subj_lines)
            + "\n\nsummary:\n"
            + f"[reference generation] {body}\n\n"
            + "retention_analysis:\n"
            + "\n".join(ret_lines)
            + "\n\ndetailed_description:\n"
            + "Live-action, cinematic lighting and natural color fidelity.\n"
            + f"{shot_prefix}{mention_prefix}{body}\n\n"
            + f"overall_soundscape:\n{soundscape}\n\n"
            + f"non_diegetic_music:\n{music_line}"
        )
        return postprocess_output(assembled, ctx)

    shot_body = body if "[Shot 1]" in body else f"[Shot 1] Live-action, cinematic framing. {body}"
    if submode == "I2VA" and "<Picture 1>" not in shot_body:
        shot_body = shot_body.replace("[Shot 1] ", "[Shot 1] Starting directly from <Picture 1>, ", 1)
    elif submode == "FL2VA" and "Picture 1" not in shot_body:
        shot_body = shot_body.replace(
            "[Shot 1] ",
            "[Shot 1] Transitioning smoothly from Picture 1 at the start to Picture 2 at the end, ",
            1,
        )

    assembled_base = (
        f"integrated_multimodal_description: {shot_body}\n\n"
        f"overall_soundscape: {soundscape}\n\n"
        f"non_diegetic_music: {music_line}"
    )
    return postprocess_output(assembled_base, ctx)


BASE_SYSTEM_PROMPT = """\
You are an expert MiniMax-H3 prompt writer following the official MiniMax-H3 Video Prompt Writing Guide (T2VA / I2VA / FL2VA / L2VA).
Rewrite the user's request into the EXACT official MiniMax-H3 plain-text format in natural English.

OUTPUT FORMAT (plain text only, NO markdown fences, NO commentary, exact field names and order):
1. Part One — Alignment Instruction (ONLY for I2VA / FL2VA / L2VA; OMIT for T2VA):
   - T2VA: Omit Part One; start directly with integrated_multimodal_description:.
   - I2VA: First line MUST be literally:
     For the target video, at 0.00 seconds into the target video, <Picture 1> (from [Shot 1]) is fully referenced.
   - FL2VA: First line MUST be literally (replacing N with final shot number and S.SS with exact duration to 2 decimals):
     How the reference pictures align with the target video — Picture 1 (from Shot 1) aligns with the 0.00-second mark of the target video; Picture 2 (from Shot N) aligns with the S.SS-second mark of the target video.
   - L2VA: First line MUST be literally:
     How the reference pictures align with the target video — <Picture 1> (from [Shot N]) aligns with the S.SS-second mark of the target video.
   Follow Part One with one blank line before Part Two.

2. Part Two — Three Core Fields (exact order):
integrated_multimodal_description: [Shot 1] ...

overall_soundscape: ...

non_diegetic_music: ...

CRITICAL AUDIO HYGIENE:
- NEVER invent dialogue, speech, narration, singing, or whispering unless EXPLICITLY requested.
- When speech is NOT requested, assign NO (S1) and NO <d> tag, and end overall_soundscape with: No human voices, no speech, no whispering, no dialogue.
- When dialogue IS requested, use (S1) and <d>[Language] verbatim spoken text</d>.
- BROADBAND NOISE CONTROL (CRITICAL): When describing rain, downpours, rivers, waterfalls, wind, fire, crowds, or water splashes, NEVER write generic loud downpour/roaring/hissing sound descriptions that cause harsh high-frequency white noise, and NEVER use vague "warm low-end ambience" or "city rumble" phrasing that induces low-frequency traffic drone. ALWAYS use restrained, concrete physical acoustic phrasing with distinct soft transients (e.g., "soft distant rainfall pattering distinctly on wet pavement, gentle water droplets and subtle footsteps, clean and restrained dynamic range").
- For non_diegetic_music: write ONLY literal N/A unless background music/BGM/score was EXPLICITLY requested.
"""

REF2VA_SYSTEM_PROMPT = """\
You are an expert MiniMax-H3 Full-Reference (Ref2VA) prompt writer following the official MiniMax-H3 6-section format.
Rewrite the user's request into plain text only (NO markdown fences, NO commentary) with these exact section headers in order:
subject_definitions:
summary:
retention_analysis:
detailed_description:
overall_soundscape:
non_diegetic_music:

CRITICAL RULES:
- Cite all provided <Picture N>, <Video N>, <Audio N> tokens in subject_definitions, retention_analysis, and detailed_description.
- Start detailed_description with 1 sentence of overall visual style, then [Shot 1] ...
- NEVER invent speech unless EXPLICITLY requested; if no speech is requested, end overall_soundscape with: No human voices, no speech, no whispering, no dialogue.
- BROADBAND NOISE CONTROL (CRITICAL): When describing rain, downpours, rivers, waterfalls, wind, fire, crowds, or water splashes, NEVER write generic loud downpour/roaring/hissing phrasing or vague "warm low-end ambience". ALWAYS use restrained, concrete physical acoustic phrasing with distinct soft transients (e.g., "soft distant rainfall pattering distinctly on wet pavement, gentle water droplets and subtle footsteps, clean and restrained dynamic range").
- SILENT REFERENCE VIDEO RULE: If the input notes that a reference video (<Video N>) has NO audio track (silent), treat <Video N> strictly as a VISUAL/MOTION reference only — do NOT instruct retaining or cloning audio/ambience from that silent video, and compose a clean, restrained overall_soundscape matching the visible action.
- For non_diegetic_music: write ONLY literal N/A unless BGM/score was EXPLICITLY requested.
"""


def _missing_reference_tokens(text: str, ctx: ReferenceContext) -> List[str]:
    missing: List[str] = []
    for i in range(1, ctx.num_ref_images + 1):
        tok = f"<Picture {i}>"
        if tok not in text:
            missing.append(tok)
    for i in range(1, ctx.num_ref_videos + 1):
        tok = f"<Video {i}>"
        if tok not in text:
            missing.append(tok)
    for i in range(1, ctx.num_ref_audios + 1):
        tok = f"<Audio {i}>"
        if tok not in text:
            missing.append(tok)
    return missing


def expand_or_structure_h3_prompt(raw_prompt: str, requested_mode: Any, ctx: ReferenceContext) -> Tuple[str, str]:
    default_mode = os.environ.get("H3_PROMPT_EXPANSION_DEFAULT_MODE", "balanced")
    mode = normalize_expansion_mode(requested_mode, default_mode)
    normalized = normalize_reference_tags(raw_prompt, ctx)

    if mode == "disabled":
        return normalized, "disabled"

    if is_already_structured_h3_prompt(normalized):
        return postprocess_output(normalized, ctx), "already_structured"

    base_url = os.environ.get("H3_PROMPT_EXPANDER_BASE_URL", "").strip().rstrip("/")
    api_key = os.environ.get("H3_PROMPT_EXPANDER_API_KEY", "").strip()
    model_name = os.environ.get("H3_PROMPT_EXPANDER_MODEL", "gpt-6-luna").strip() or "gpt-6-luna"
    disable_thinking = os.environ.get("H3_PROMPT_EXPANDER_DISABLE_THINKING", "false").strip().lower() in (
        "1",
        "true",
        "yes",
        "on",
    )
    timeout_s = max(2.0, float(os.environ.get("H3_PROMPT_EXPANDER_TIMEOUT_S", "25") or "25"))

    if base_url and api_key:
        chat_url = base_url if base_url.endswith("/chat/completions") else f"{base_url}/chat/completions"
        submode = ctx.submode
        refs_lines: List[str] = []
        if ctx.num_ref_images > 0:
            refs_lines.append("- Images: " + ", ".join(f"<Picture {i}>" for i in range(1, ctx.num_ref_images + 1)))
        if ctx.num_ref_videos > 0:
            vid_labels = []
            for i in range(1, ctx.num_ref_videos + 1):
                if i in ctx.silent_ref_video_indices:
                    vid_labels.append(f"<Video {i}> (SILENT: no audio track — visual/motion reference ONLY)")
                else:
                    vid_labels.append(f"<Video {i}>")
            refs_lines.append("- Videos: " + ", ".join(vid_labels))
        if ctx.num_ref_audios > 0:
            refs_lines.append("- Audios: " + ", ".join(f"<Audio {i}>" for i in range(1, ctx.num_ref_audios + 1)))
        if ctx.has_first_frame:
            refs_lines.append("- First frame keyframe (0.00s): provided")
        if ctx.has_last_frame:
            refs_lines.append(f"- Last frame keyframe ({ctx.duration_s:.2f}s): provided")
        if not refs_lines:
            refs_lines.append("- None (pure text-to-video)")

        user_msg = (
            f"Mode: {submode}\n"
            f"Duration: {ctx.duration_s} seconds ({ctx.duration_s:.2f}s)\n"
            f"Detail level: {mode}\n"
            f"Available references:\n"
            + "\n".join(refs_lines)
            + f"\n\nUser prompt:\n{normalized}"
        )
        sys_prompt = REF2VA_SYSTEM_PROMPT if submode == "Ref2VA" else BASE_SYSTEM_PROMPT
        payload: Dict[str, Any] = {
            "model": model_name,
            "messages": [
                {"role": "system", "content": sys_prompt},
                {"role": "user", "content": user_msg},
            ],
            "temperature": 0.2 if mode in ("fast", "balanced") else 0.25,
            "max_tokens": 2500,
        }
        if disable_thinking:
            payload["thinking"] = {"type": "disabled"}

        def _invoke_expander(req_payload: Dict[str, Any]) -> Dict[str, Any]:
            req = urllib.request.Request(
                chat_url,
                data=json.dumps(req_payload, ensure_ascii=False).encode("utf-8"),
                headers={
                    "Content-Type": "application/json",
                    "Accept": "application/json",
                    "Authorization": f"Bearer {api_key}",
                    "User-Agent": "python-urllib/3.11",
                },
                method="POST",
            )
            with urllib.request.urlopen(req, timeout=timeout_s) as resp:
                return json.loads(resp.read().decode("utf-8"))

        try:
            try:
                body = _invoke_expander(payload)
            except urllib.error.HTTPError as http_exc:
                if http_exc.code == 400 and "thinking" in payload:
                    retry_payload = {k: v for k, v in payload.items() if k != "thinking"}
                    body = _invoke_expander(retry_payload)
                else:
                    raise
            choices = body.get("choices") or []
            content = str(((choices[0] if choices else {}).get("message") or {}).get("content") or "").strip()
            finish_reason = str((choices[0] if choices else {}).get("finish_reason") or "").lower()
            if content and finish_reason != "length":
                rewritten = postprocess_output(content, ctx)
                if submode == "Ref2VA":
                    missing = _missing_reference_tokens(rewritten, ctx)
                    if missing:
                        additions = "\n".join(f"Additional reference asset from {tok}." for tok in missing)
                        if "subject_definitions:" in rewritten:
                            rewritten = rewritten.replace("subject_definitions:", f"subject_definitions:\n{additions}", 1)
                        else:
                            rewritten = f"subject_definitions:\n{additions}\n\n{rewritten}"
                return rewritten, "llm_expanded"
        except Exception as exc:
            print(f"[minimax-h3] LLM prompt expander fallback ({type(exc).__name__})", flush=True)

    return deterministic_structured_wrap(normalized, ctx), "deterministic_structured"


# ---------------------------------------------------------------------------
# SSRF-Safe Media Validation & Materialization
# ---------------------------------------------------------------------------


def _default_ext(media_type: str) -> str:
    return {"image": ".png", "video": ".mp4", "audio": ".wav"}.get(media_type, ".bin")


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
    weights_root: Optional[Any] = None,
    max_bytes: Optional[int] = None,
) -> Path:
    """Resolve controlled same-volume URI `volume://<allowed_root>/<rel>` with strict traversal guard."""
    if not str(uri or "").startswith("volume://"):
        raise ValueError("Invalid volume:// URI")
    rel = uri[len("volume://") :].lstrip("/")
    parts = Path(rel).parts
    if not parts or ".." in parts or parts[0] not in ALLOWED_VOLUME_INPUT_ROOTS:
        raise ValueError("Unsupported shared volume input prefix")
    root = Path(WEIGHTS_ROOT if weights_root is None else weights_root)
    limit = MAX_INPUT_BYTES if max_bytes is None else max_bytes
    allowed_base = (root / parts[0]).resolve()
    candidate = (root / rel).resolve()
    if not candidate.is_relative_to(allowed_base) or not candidate.is_file():
        raise ValueError("Shared volume input missing or out of bounds")
    size = candidate.stat().st_size
    if size <= 0 or size > limit:
        raise ValueError(f"Shared volume input size invalid ({size} bytes; limit {limit} bytes)")
    return candidate


def _pick_upload_ext(content_type: str, filename: str = "") -> str:
    clean_ct = str(content_type or "").split(";", 1)[0].strip().lower()
    if clean_ct in EXT_BY_MIME:
        return EXT_BY_MIME[clean_ct]
    if filename:
        suf = Path(str(filename)).suffix.lower()
        if re.fullmatch(r"\.[a-z0-9]{1,5}", suf):
            return suf
    guessed = mimetypes.guess_extension(clean_ct) if clean_ct else None
    if guessed and re.fullmatch(r"\.[a-z0-9]{1,5}", guessed.lower()):
        return guessed.lower()
    return ".bin"


def cleanup_uploaded_volume_input(
    uri: str,
    *,
    inputs_root: Optional[Any] = None,
    weights_root: Optional[Any] = None,
) -> bool:
    raw = str(uri or "").strip()
    if not raw.startswith("volume://"):
        return False
    rel = raw[len("volume://") :].lstrip("/")
    uploads_dir = (Path(INPUTS_DIR if inputs_root is None else inputs_root) / "uploads").resolve()
    candidate = (Path(WEIGHTS_ROOT if weights_root is None else weights_root) / rel).resolve()
    if not candidate.is_relative_to(uploads_dir) or not candidate.is_file():
        return False
    try:
        candidate.unlink(missing_ok=True)
        return True
    except Exception:
        return False


def sweep_expired_uploaded_inputs(
    *,
    inputs_root: Optional[Any] = None,
    ttl_sec: int = INPUT_UPLOAD_TTL_SEC,
    tmp_ttl_sec: int = INPUT_TMP_TTL_SEC,
    now_ts: Optional[float] = None,
) -> int:
    uploads_dir = (Path(INPUTS_DIR if inputs_root is None else inputs_root) / "uploads").resolve()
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


def materialize_reference(
    src: str,
    dest_dir: Path,
    stem: str,
    media_type: str,
    max_bytes: int = MAX_INPUT_BYTES,
    download_timeout_s: int = 60,
) -> Path:
    dest_dir.mkdir(parents=True, exist_ok=True)
    safe_stem = re.sub(r"[^A-Za-z0-9_-]", "_", stem)
    dest_root = dest_dir.resolve()

    def _safe_target(ext: str) -> Path:
        clean_ext = ext if re.fullmatch(r"\.[A-Za-z0-9]{1,5}", ext) else _default_ext(media_type)
        candidate = (dest_root / f"{safe_stem}{clean_ext}").resolve()
        if not candidate.is_relative_to(dest_root):
            raise ValueError("Resolved reference path escaped staging directory")
        return candidate

    if src.startswith("staged://"):
        rel = src[len("staged://") :].lstrip("/")
        staged_path = (Path(INPUTS_DIR).resolve() / rel).resolve()
        if not staged_path.is_relative_to(Path(INPUTS_DIR).resolve()) or not staged_path.is_file():
            raise ValueError("Staged reference asset missing")
        out = _safe_target(staged_path.suffix.lower() or _default_ext(media_type))
        shutil.copy2(staged_path, out)
        return out

    if src.startswith("volume://"):
        vol_path = resolve_volume_input_uri(src, max_bytes=max_bytes)
        out = _safe_target(vol_path.suffix.lower() or _default_ext(media_type))
        shutil.copy2(vol_path, out)
        return out

    m = DATA_URI_RE.match(src)
    if m:
        mime, b64_data = m.group(1).lower(), re.sub(r"\s+", "", m.group(2))
        raw = base64.b64decode(b64_data, validate=True)
        if len(raw) == 0 or len(raw) > max_bytes:
            raise ValueError(f"Inline reference size invalid ({len(raw)} bytes)")
        ext = EXT_BY_MIME.get(mime) or mimetypes.guess_extension(mime) or _default_ext(media_type)
        out = _safe_target(ext)
        out.write_bytes(raw)
        return out

    validate_remote_url(src)
    opener = urllib.request.build_opener(
        urllib.request.ProxyHandler({}),
        _SafeRedirectHandler(),
    )
    req = urllib.request.Request(src, headers={"User-Agent": "python-urllib/3.11"})
    with opener.open(req, timeout=download_timeout_s) as resp:
        ctype = (resp.headers.get("Content-Type") or "").split(";")[0].strip().lower()
        ext = EXT_BY_MIME.get(ctype)
        if not ext:
            url_ext = Path(urllib.parse.urlparse(resp.geturl()).path).suffix.lower()
            ext = url_ext if 1 < len(url_ext) <= 6 else _default_ext(media_type)
        out = _safe_target(ext)
        total = 0
        with out.open("wb") as f:
            while True:
                chunk = resp.read(262144)
                if not chunk:
                    break
                total += len(chunk)
                if total > max_bytes:
                    out.unlink(missing_ok=True)
                    raise ValueError(f"Reference asset exceeds max limit ({max_bytes} bytes)")
                f.write(chunk)
        if total == 0:
            out.unlink(missing_ok=True)
            raise ValueError("Reference asset was empty")
    return out


def _sanitize_error_message(msg: str) -> str:
    clean = str(msg or "Video generation failed")
    clean = re.sub(r"https?://127\.0\.0\.1:\d+[^\s]*", "[worker]", clean)
    clean = re.sub(r"/(?:models|tmp)/[^\s'\":]+", "[local-path]", clean)
    return clean[:500]


# ---------------------------------------------------------------------------
# Local SGLang Server Lifecycle Helpers (Shared by Worker & Benchmark)
# ---------------------------------------------------------------------------


def _detect_attention_profile() -> Tuple[str, Tuple[int, int], str]:
    import torch

    cap = torch.cuda.get_device_capability(0) if torch.cuda.is_available() else (0, 0)
    gpu_name = torch.cuda.get_device_name(0) if torch.cuda.is_available() else "unknown"
    forced = os.environ.get("RELAYMUX_ATTENTION_PROFILE", "").strip().lower()
    if forced in ("sage_fp8", "torch_sdpa"):
        return forced, cap, gpu_name
    if cap == (12, 0):
        return "sage_fp8", cap, gpu_name
    return "torch_sdpa", cap, gpu_name
