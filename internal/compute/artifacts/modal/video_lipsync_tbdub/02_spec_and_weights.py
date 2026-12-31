# ---------------------------------------------------------------------------
# Request Normalization, Pure-CPU Weight Downloader & Shot-Level Face Gating
# ---------------------------------------------------------------------------

import struct

_PRIVATE_URI_RE = re.compile(r"(?:staged|file)://", re.IGNORECASE)


def _opt_float(body: Dict[str, Any], key: str, lo: float, hi: float, default: float) -> float:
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


def _opt_int(body: Dict[str, Any], key: str, lo: int, hi: int, default: int) -> int:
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


def _opt_bool(body: Dict[str, Any], key: str, default: bool) -> bool:
    raw = body.get(key)
    if raw is None:
        return default
    if not isinstance(raw, bool):
        raise ValueError(f"{key} must be a boolean")
    return raw


def _validate_volume_uri(uri: str, field_name: str) -> str:
    clean = str(uri or "").strip()
    if ".." in clean or not any(clean.startswith(p) for p in ALLOWED_VOLUME_INPUT_PREFIXES):
        raise ValueError(
            f"{field_name} must reference an uploaded or dubbing-output volume:// path"
        )
    return clean


def normalize_lipsync_spec(body: Dict[str, Any]) -> Dict[str, Any]:
    """Validate and normalize all open TBDub V1.1 + shot-level face-gating tuning parameters."""
    if not isinstance(body, dict):
        raise ValueError("Request body must be a JSON object")

    action = str(body.get("action") or "lipsync").strip().lower()
    if action not in VALID_ACTIONS:
        raise ValueError(f"Unsupported action '{action}'; expected 'lipsync'")

    src_uri = body.get("source_video_uri")
    src_b64 = body.get("source_video_b64") or body.get("video_base64")
    if not src_uri and not src_b64:
        raise ValueError("lipsync requires source_video_uri or source_video_b64")
    if src_uri is not None:
        src_uri = _validate_volume_uri(str(src_uri), "source_video_uri")
    if src_b64 is not None:
        if not isinstance(src_b64, str) or not src_b64.strip():
            raise ValueError("source_video_b64 must be a non-empty base64 string")
        if _PRIVATE_URI_RE.search(src_b64) or re.match(r"^https?://", src_b64.strip(), re.IGNORECASE):
            raise ValueError("source_video_b64 must be inline base64, not a URL or file URI")

    aud_uri = body.get("driving_audio_uri")
    aud_b64 = body.get("driving_audio_b64") or body.get("audio_base64")
    if aud_uri is not None:
        aud_uri = _validate_volume_uri(str(aud_uri), "driving_audio_uri")
    if aud_b64 is not None:
        if not isinstance(aud_b64, str) or not aud_b64.strip():
            raise ValueError("driving_audio_b64 must be a non-empty base64 string")
        if _PRIVATE_URI_RE.search(aud_b64) or re.match(r"^https?://", aud_b64.strip(), re.IGNORECASE):
            raise ValueError("driving_audio_b64 must be inline base64, not a URL or file URI")

    mode = str(body.get("inference_mode") or "student").strip().lower()
    if mode not in VALID_INFERENCE_MODES:
        raise ValueError(f"Unsupported inference_mode '{mode}'; expected one of: student, teacher")

    is_student = mode == "student"
    num_steps = _opt_int(body, "num_steps", 1, 50, 2 if is_student else 30)
    sigma_shift = _opt_float(body, "sigma_shift", 0.1, 10.0, 1.0 if is_student else 5.0)
    ref_cfg_scale = _opt_float(body, "ref_cfg_scale", 1.0, 6.0, 2.0)
    audio_cfg_scale = _opt_float(body, "audio_cfg_scale", 1.0, 15.0, 6.0)
    motion_from_latents = _opt_bool(body, "motion_from_latents", is_student)
    student_first_clip_padding = _opt_bool(body, "student_first_clip_padding", True)
    per_chunk_audio = _opt_bool(body, "per_chunk_audio", False)
    cropped_input = _opt_bool(body, "cropped_input", False)
    cpu_offload = _opt_bool(body, "cpu_offload", False)
    seed = _opt_int(body, "seed", 0, 2147483647, 42)
    output_crf = _opt_int(body, "output_crf", 10, 28, 16)

    face_gate_enabled = _opt_bool(body, "face_gate_enabled", True)
    min_face_ratio = _opt_float(body, "min_face_ratio", 0.02, 0.5, 0.08)
    max_yaw_deg = _opt_float(body, "max_yaw_deg", 10.0, 85.0, 42.0)
    min_window_sec = _opt_float(body, "min_window_sec", 0.4, 5.0, 0.8)
    window_merge_gap_sec = _opt_float(body, "window_merge_gap_sec", 0.0, 2.0, 0.4)
    audio_preserve_mix = _opt_bool(body, "audio_preserve_mix", True)

    return {
        "action": action,
        "source_video_uri": src_uri,
        "source_video_b64": str(src_b64).strip() if src_b64 else None,
        "driving_audio_uri": aud_uri,
        "driving_audio_b64": str(aud_b64).strip() if aud_b64 else None,
        "inference_mode": mode,
        "num_steps": num_steps,
        "sigma_shift": sigma_shift,
        "ref_cfg_scale": ref_cfg_scale,
        "audio_cfg_scale": audio_cfg_scale,
        "motion_from_latents": motion_from_latents,
        "student_first_clip_padding": student_first_clip_padding,
        "per_chunk_audio": per_chunk_audio,
        "cropped_input": cropped_input,
        "cpu_offload": cpu_offload,
        "seed": seed,
        "output_crf": output_crf,
        "face_gate_enabled": face_gate_enabled,
        "min_face_ratio": min_face_ratio,
        "max_yaw_deg": max_yaw_deg,
        "min_window_sec": min_window_sec,
        "window_merge_gap_sec": window_merge_gap_sec,
        "audio_preserve_mix": audio_preserve_mix,
    }


def plan_lipsync_windows(
    frame_eligible: List[bool],
    fps: float,
    *,
    min_window_sec: float = 0.8,
    merge_gap_sec: float = 0.4,
) -> Dict[str, Any]:
    """Partition per-frame face-gate booleans into contiguous gated-in and lossless passthrough segments."""
    n = len(frame_eligible)
    if n == 0 or fps <= 0:
        return {
            "total_frames": 0,
            "gated_frames": 0,
            "gpu_frames_saved_pct": 100.0,
            "segments": [],
        }

    # 1. Extract raw True spans [start_frame, end_frame)
    raw_spans: List[List[int]] = []
    i = 0
    while i < n:
        if frame_eligible[i]:
            j = i + 1
            while j < n and frame_eligible[j]:
                j += 1
            raw_spans.append([i, j])
            i = j
        else:
            i += 1

    # 2. Merge spans separated by <= merge_gap_sec (handles blinks/brief occlusions smoothly)
    max_gap_frames = max(0, int(round(merge_gap_sec * fps)))
    merged: List[List[int]] = []
    for sp in raw_spans:
        if merged and (sp[0] - merged[-1][1]) <= max_gap_frames:
            merged[-1][1] = sp[1]
        else:
            merged.append([sp[0], sp[1]])

    # 3. Drop tiny flash windows shorter than min_window_sec
    min_frames = max(1, int(round(min_window_sec * fps)))
    gated_spans = [sp for sp in merged if (sp[1] - sp[0]) >= min_frames]

    # 4. Build full timeline covering [0, n) with lossless passthrough gaps
    segments: List[Dict[str, Any]] = []
    cursor = 0
    gated_total = 0
    for s, e in gated_spans:
        if s > cursor:
            segments.append({
                "kind": "passthrough",
                "start_frame": cursor,
                "end_frame": s,
                "start_s": round(cursor / fps, 4),
                "end_s": round(s / fps, 4),
                "frames": s - cursor,
            })
        segments.append({
            "kind": "lipsync",
            "start_frame": s,
            "end_frame": e,
            "start_s": round(s / fps, 4),
            "end_s": round(e / fps, 4),
            "frames": e - s,
        })
        gated_total += e - s
        cursor = e
    if cursor < n:
        segments.append({
            "kind": "passthrough",
            "start_frame": cursor,
            "end_frame": n,
            "start_s": round(cursor / fps, 4),
            "end_s": round(n / fps, 4),
            "frames": n - cursor,
        })

    saved_pct = round(100.0 * (n - gated_total) / float(n), 2)
    return {
        "total_frames": n,
        "gated_frames": gated_total,
        "gated_in_count": sum(1 for s in segments if s["kind"] == "lipsync"),
        "passthrough_count": sum(1 for s in segments if s["kind"] == "passthrough"),
        "gpu_frames_saved_pct": saved_pct,
        "segments": segments,
    }


def _sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as fh:
        for chunk in iter(lambda: fh.read(1024 * 1024), b""):
            h.update(chunk)
    return h.hexdigest()


def _count_safetensors_tensors(path: Path) -> int:
    """Pure-Python safetensors header validation (zero torch import in pure-CPU container)."""
    with path.open("rb") as fh:
        hdr_len_bytes = fh.read(8)
        if len(hdr_len_bytes) != 8:
            raise RuntimeError(f"Corrupt safetensors file (short header length): {path}")
        hdr_len = struct.unpack("<Q", hdr_len_bytes)[0]
        if hdr_len == 0 or hdr_len > 64 * 1024 * 1024:
            raise RuntimeError(f"Corrupt safetensors header length ({hdr_len}): {path}")
        hdr = json.loads(fh.read(hdr_len).decode("utf-8"))
    return sum(1 for k in hdr.keys() if k != "__metadata__")


def assert_weights_prepopulated(ckpt_dir: str = WEIGHTS_DIR, *, require_teacher: bool = False) -> Dict[str, Any]:
    root = Path(ckpt_dir)
    required = [
        root / "config.json",
        root / "null_prompt_emb.pt",
        root / "tbdub_student.safetensors",
        root / "Wan2.2_VAE.safetensors",
        root / "face_landmarker.task",
        root / "hubert-large-ll60k" / "config.json",
        root / "hubert-large-ll60k" / "preprocessor_config.json",
        root / "hubert-large-ll60k" / "pytorch_model.bin",
    ]
    if require_teacher:
        required.append(root / "tbdub_teacher.safetensors")
    missing = [str(p.relative_to(root)) for p in required if not p.is_file() or p.stat().st_size == 0]
    if missing:
        raise RuntimeError(
            f"TBDub weights incomplete in {root}: missing {missing}. "
            "Run pure-CPU `download_weights` first (downloading on GPU is forbidden)."
        )
    student_tensors = _count_safetensors_tensors(root / "tbdub_student.safetensors")
    vae_tensors = _count_safetensors_tensors(root / "Wan2.2_VAE.safetensors")
    if student_tensors <= 0 or vae_tensors <= 0:
        raise RuntimeError(f"Empty safetensors weights in {root}")
    teacher_ready = (root / "tbdub_teacher.safetensors").is_file() and _count_safetensors_tensors(
        root / "tbdub_teacher.safetensors"
    ) > 0
    total_bytes = sum(p.stat().st_size for p in root.rglob("*") if p.is_file())
    return {
        "ckpt_dir": str(root),
        "student_tensors": student_tensors,
        "vae_tensors": vae_tensors,
        "teacher_ready": teacher_ready,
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
    """Pure-CPU downloader populating TaoLiveAIGC/TBDub V1.1 (Apache-2.0) + Wan2.2 VAE + HuBERT + MediaPipe."""
    from huggingface_hub import hf_hub_download

    t0 = time.perf_counter()
    weights_vol.reload()
    ckpt_dir = Path(WEIGHTS_DIR)
    hubert_dir = Path(HUBERT_DIR)
    ckpt_dir.mkdir(parents=True, exist_ok=True)
    hubert_dir.mkdir(parents=True, exist_ok=True)
    Path(INPUTS_DIR).mkdir(parents=True, exist_ok=True)
    Path(OUTPUTS_DIR).mkdir(parents=True, exist_ok=True)

    files: List[Tuple[str, str, Path]] = [
        (HF_TBDUB_REPO, "config.json", ckpt_dir / "config.json"),
        (HF_TBDUB_REPO, "null_prompt_emb.pt", ckpt_dir / "null_prompt_emb.pt"),
        (HF_TBDUB_REPO, "tbdub_student.safetensors", ckpt_dir / "tbdub_student.safetensors"),
        (HF_XDUB_REPO, "Wan2.2_VAE.safetensors", ckpt_dir / "Wan2.2_VAE.safetensors"),
        (HF_HUBERT_REPO, "config.json", hubert_dir / "config.json"),
        (HF_HUBERT_REPO, "preprocessor_config.json", hubert_dir / "preprocessor_config.json"),
        (HF_HUBERT_REPO, "pytorch_model.bin", hubert_dir / "pytorch_model.bin"),
    ]
    if DOWNLOAD_TEACHER_WEIGHTS:
        files.append((HF_TBDUB_REPO, "tbdub_teacher.safetensors", ckpt_dir / "tbdub_teacher.safetensors"))

    for repo_id, filename, dst in files:
        if dst.is_file() and dst.stat().st_size > 100:
            print(f"[tbdub][download] cached {dst.name} ({dst.stat().st_size / (1024**2):.1f} MiB)", flush=True)
            continue
        print(f"[tbdub][download] fetching {repo_id}/{filename} ...", flush=True)
        src = Path(hf_hub_download(repo_id=repo_id, filename=filename, local_dir=str(dst.parent)))
        if src.resolve() != dst.resolve():
            shutil.copy2(src, dst)

    mp_path = ckpt_dir / "face_landmarker.task"
    if not (mp_path.is_file() and _sha256_file(mp_path) == MEDIAPIPE_FACE_LANDMARKER_SHA256):
        print("[tbdub][download] fetching MediaPipe face_landmarker.task ...", flush=True)
        urllib.request.urlretrieve(MEDIAPIPE_FACE_LANDMARKER_URL, str(mp_path))
        got = _sha256_file(mp_path)
        if got != MEDIAPIPE_FACE_LANDMARKER_SHA256:
            mp_path.unlink(missing_ok=True)
            raise RuntimeError(f"MediaPipe face_landmarker.task sha256 mismatch: {got}")

    verified = assert_weights_prepopulated(str(ckpt_dir), require_teacher=DOWNLOAD_TEACHER_WEIGHTS)
    weights_vol.commit()
    elapsed = round(time.perf_counter() - t0, 2)
    summary = {
        "ok": True,
        "repo": HF_TBDUB_REPO,
        "elapsed_s": elapsed,
        **verified,
        **build_compliance_metadata(),
    }
    print(f"[tbdub][download] READY: {json.dumps(summary)}", flush=True)
    return summary
