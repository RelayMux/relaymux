@app.function(
    image=cpu_image,
    cpu=1.0,
    memory=1024,
    volumes={WEIGHTS_ROOT: weights_vol},
    secrets=[auth_secret],
    scaledown_window=60,
    min_containers=0,
    timeout=120,
)
@modal.asgi_app(requires_proxy_auth=PROXY_AUTH)
def web_app():
    from fastapi import Body, FastAPI, Header, HTTPException, Request
    from fastapi.responses import FileResponse, JSONResponse

    api = FastAPI(title="Model Worker API")

    def validate_job_id(job_id: str) -> str:
        clean = str(job_id or "").strip()
        if not JOB_ID_RE.fullmatch(clean):
            raise HTTPException(status_code=400, detail="Invalid job_id")
        return clean

    @api.get("/health")
    async def health(authorization: Optional[str] = Header(default=None)):
        return {
            "ok": True,
            "status": "ok",
            "service": APP_NAME,
            "model": PUBLIC_MODEL_ID,
            **build_compliance_metadata(),
            "gpu_awakened": False,
            "gpu_spec": GPU_SPEC,
            "worker_cpu": WORKER_CPU,
            "worker_memory_mib": WORKER_MEMORY_MIB,
            "true_container_rate_usd_per_sec": compute_true_container_rate_usd_per_sec(),
            "gpu_snapshot_enabled": ENABLE_GPU_SNAPSHOT,
            "features": {
                "music_generation": True,
                "lyrics_and_vocals": True,
                "instrumental": True,
                "instrumental_mode": "score_transfer_lora" if INSTRUMENTAL_LORA_ENABLED else "score_transfer",
                "abc_score": True,
                "reference_audio": "inline_base64_to_abc",
                "cot_modes": ["full", "melody", "off"],
                "audio_formats": ["mp3", "wav", "flac"],
                "one_way_inputs_upload": False,
                "max_input_upload_bytes": MAX_INPUT_BYTES,
                "sample_rate": SAMPLE_RATE,
                "duration_range": [MIN_DURATION_SEC, MAX_DURATION_SEC],
            },
        }

    @api.get("/v1/models")
    async def list_models(authorization: Optional[str] = Header(default=None)):
        return {
            "object": "list",
            "data": [
                {
                    "id": PUBLIC_MODEL_ID,
                    "object": "model",
                    "owned_by": "m-a-p",
                    **build_compliance_metadata(),
                }
            ],
        }

    @api.post("/v1/audio/music")
    async def create_music(
        body: Dict[str, Any] = Body(...),
        authorization: Optional[str] = Header(default=None),
    ):
        try:
            spec = normalize_music_spec(body)
            reference = decode_reference(body, spec)
        except ValueError as exc:
            raise HTTPException(status_code=400, detail=str(exc)) from exc

        job_id = f"yue2_{secrets.token_hex(12)}"
        created_at = int(time.time())
        initial_rec: Dict[str, Any] = {
            "id": job_id,
            "object": "audio.music",
            "model": PUBLIC_MODEL_ID,
            "status": "queued",
            "progress": 0,
            "created_at": created_at,
            "audio_format": spec["audio_format"],
            "mime_type": AUDIO_FORMAT_MIME[spec["audio_format"]],
            "duration_seconds": spec["duration"],
            "audio_url": None,
            "uploaded_input_uri": spec.get("uploaded_input_uri"),
            "metadata": build_compliance_metadata(),
            "usage": None,
            "error": None,
        }
        jobs_dict[job_id] = initial_rec
        if reference is None:
            YuE2MusicWorker().generate_music_job.spawn(job_id, spec)
        else:
            transcribe_then_generate.spawn(job_id, spec, reference)
        return JSONResponse(status_code=202, content=_format_job_response(initial_rec))

    @api.get("/v1/audio/music/{job_id}")
    async def get_music(job_id: str, authorization: Optional[str] = Header(default=None)):
        clean_id = validate_job_id(job_id)
        rec = jobs_dict.get(clean_id)
        if not isinstance(rec, dict):
            raise HTTPException(status_code=404, detail="Music job not found")
        return _format_job_response(rec)

    @api.get("/v1/audio/music/{job_id}/content")
    async def get_music_content(job_id: str, authorization: Optional[str] = Header(default=None)):
        clean_id = validate_job_id(job_id)
        rec = jobs_dict.get(clean_id)
        if not isinstance(rec, dict) or rec.get("status") != "completed":
            raise HTTPException(status_code=404, detail="Music content not ready or not found")

        weights_vol.reload()
        audio_fmt = normalize_audio_format(rec.get("audio_format") or "mp3")
        out_root = Path(OUTPUTS_DIR).resolve()
        audio_path = (out_root / f"{clean_id}.{audio_fmt}").resolve()
        if not audio_path.is_relative_to(out_root) or not audio_path.is_file():
            raise HTTPException(status_code=404, detail="Music output file missing")
        return FileResponse(
            path=str(audio_path),
            media_type=AUDIO_FORMAT_MIME[audio_fmt],
            filename=f"{clean_id}.{audio_fmt}",
            headers={
                "X-Model-Name": UPSTREAM_MODEL_NAME,
                "X-AI-Generated": "true",
            },
        )

    def _cancel_job(job_id: str) -> Dict[str, Any]:
        clean_id = validate_job_id(job_id)
        rec = jobs_dict.get(clean_id)
        if not isinstance(rec, dict):
            raise HTTPException(status_code=404, detail="Music job not found")
        if rec.get("status") == "queued":
            rec["status"] = "cancelled"
            rec["completed_at"] = int(time.time())
            jobs_dict[clean_id] = rec
            if cleanup_uploaded_volume_input(str(rec.get("uploaded_input_uri") or "")):
                try:
                    weights_vol.commit()
                except Exception:
                    pass
        return _format_job_response(rec)

    @api.post("/v1/audio/music/{job_id}/cancel")
    async def cancel_music_post(job_id: str, authorization: Optional[str] = Header(default=None)):
        return _cancel_job(job_id)

    @api.delete("/v1/audio/music/{job_id}")
    async def cancel_music_delete(job_id: str, authorization: Optional[str] = Header(default=None)):
        return _cancel_job(job_id)

    return api


# ---------------------------------------------------------------------------
# Staged Local Entrypoint for Controlled Real-Machine Probes (Iron Law #4)
# ---------------------------------------------------------------------------

# SheetSage2 and MERT-v2-FullSong are isolated in a separate inference image.
SCORE_GPU_SPEC = os.environ.get("SHEETSAGE2_GPU", os.environ.get("RELAYMUX_GPU", "L4"))
SCORE_WORKER_CPU = float(os.environ.get("SHEETSAGE2_WORKER_CPU", "4.0"))
SCORE_WORKER_MEMORY_MIB = int(os.environ.get("SHEETSAGE2_WORKER_MEMORY_MIB", "16384"))
SCORE_WORKER_TIMEOUT = min(240, max(90, int(os.environ.get("SHEETSAGE2_WORKER_TIMEOUT", "240"))))
SCORE_SCALEDOWN_WINDOW = int(os.environ.get("RELAYMUX_SCALEDOWN_WINDOW", "15"))
SCORE_INFERENCE_HARD_TIMEOUT_SEC = min(90, max(30, int(os.environ.get("SHEETSAGE2_INFERENCE_TIMEOUT_SEC", "90"))))
SCORE_HEARTBEAT_INTERVAL_SEC = 15.0

HF_SHEETSAGE2_REPO = "m-a-p/SheetSage2"
HF_MERT2_REPO = "m-a-p/MERT-v2-FullSong"
PINNED_MERT2_REVISION = "d8ba1c745e733b3908ce6ad16ebeb17ac7600a42"
PINNED_MERT2_SHA256 = "e6dd2ab187d6dd62b6521cd7d8f932e237acf0c5757745a7232082e28391350d"

SCORE_WEIGHTS_DIR = "/models/sheetsage2"
SHEETSAGE2_WEIGHTS_DIR = "/models/sheetsage2/SheetSage2"
MERT2_WEIGHTS_DIR = "/models/sheetsage2/MERT-v2-FullSong"
SCORE_INPUTS_DIR = "/models/sheetsage2-inputs"
SCORE_OUTPUTS_DIR = "/models/sheetsage2-outputs"

SCORE_MODEL_LICENSE = "SheetSage2 Commercial / Authorized Deployment"
SCORE_COMMERCIAL_USE_ALLOWED = True
SCORE_DEFAULT_ACCESS_MODE = "public"

MAX_AUDIO_BYTES = 10 * 1024 * 1024
SCORE_MIN_DURATION_SEC = 2.0
SCORE_MAX_DURATION_SEC = 300.0
DEFAULT_PROBE_MAX_SECONDS = 30.0
VALID_DTYPES = frozenset({"bf16", "fp32"})
VALID_PRESETS = frozenset({"default", "paper"})

REQUIRED_SHEETSAGE2_FILES = (
    "config.json",
    "model.safetensors",
    "modeling_sheetsage2.py",
    "configuration_sheetsage2.py",
    "exports_sheetsage2.py",
    "notation_sheetsage2.py",
    "audio_sheetsage2.py",
)
REQUIRED_MERT2_FILES = (
    "config.json",
    "model.safetensors",
    "configuration_mert2.py",
    "modeling_mert2.py",
)
SHEETSAGE2_IGNORE_PATTERNS = (
    "render_assets/*",
    "benchmarks/*",
    "assets/*",
    "tests/*",
    "*.md",
    ".gitattributes",
)

SCORE_GPU_COST_PER_SEC_BY_SPEC: Dict[str, float] = {
    "T4": 0.00015,
    "L4": 0.000206,
    "A10G": 0.000275,
    "L40S": 0.000553,
    "A100-40GB": 0.000608,
    "A100-80GB": 0.000747,
    "H100": 0.001192,
}
SCORE_MODAL_CPU_CORE_COST_PER_SEC_USD = 0.0000131
SCORE_MODAL_MEMORY_GIB_COST_PER_SEC_USD = 0.00000222
SCORE_USD_TO_CNY = float(os.environ.get("RELAYMUX_USD_TO_CNY", "7.2"))

score_cpu_download_image = (
    modal.Image.debian_slim(python_version="3.11")
    .pip_install(
        "huggingface_hub==0.36.0",
        "hf_transfer>=0.1.9",
        "safetensors==0.5.3",
    )
    .env(
        {
            "HF_HUB_ENABLE_HF_TRANSFER": "1",
            "HF_XET_HIGH_PERFORMANCE": "1",
            "HF_HOME": "/tmp/hf-download-cache",
        }
    )
)

SCORE__GPU_ENV: Dict[str, str] = {
    "HF_HUB_OFFLINE": "1",
    "TRANSFORMERS_OFFLINE": "1",
    "TOKENIZERS_PARALLELISM": "false",
    "HF_HOME": "/tmp/hf-cache",
    "HF_MODULES_CACHE": "/tmp/hf-modules",
}

score_gpu_image = (
    modal.Image.debian_slim(python_version="3.11")
    .apt_install("ffmpeg", "libsndfile1")
    .pip_install(
        "torch==2.8.0",
        "torchaudio==2.8.0",
        index_url="https://download.pytorch.org/whl/cu128",
    )
    .pip_install(
        "transformers==4.45.2",
        "huggingface-hub==0.36.0",
        "safetensors==0.5.3",
        "numpy==1.24.3",
        "scipy==1.13.1",
        "mir_eval==0.8.2",
        "pretty_midi==0.2.10",
        "mido==1.3.3",
        "setuptools==78.1.1",
        "psutil>=6.0.0",
    )
    .env(SCORE__GPU_ENV)
)


# ---------------------------------------------------------------------------
# Cost Accounting, Validation, Offline Guards & ABC Integrity Checks
# ---------------------------------------------------------------------------


def score_resolve_gpu_cost_per_sec_usd(gpu_spec: str = SCORE_GPU_SPEC) -> float:
    clean = str(gpu_spec or "L4").strip().upper()
    if clean in SCORE_GPU_COST_PER_SEC_BY_SPEC:
        return SCORE_GPU_COST_PER_SEC_BY_SPEC[clean]
    return SCORE_GPU_COST_PER_SEC_BY_SPEC["L4"]


def score_compute_true_container_rate_usd_per_sec(
    *,
    gpu_spec: str = SCORE_GPU_SPEC,
    cpu_cores: float = SCORE_WORKER_CPU,
    memory_mib: int = SCORE_WORKER_MEMORY_MIB,
) -> float:
    gpu_rate = max(0.0, float(score_resolve_gpu_cost_per_sec_usd(gpu_spec)))
    cpu_rate = max(0.0, float(cpu_cores)) * SCORE_MODAL_CPU_CORE_COST_PER_SEC_USD
    mem_gib = max(0.0, float(memory_mib)) / 1024.0
    mem_rate = mem_gib * SCORE_MODAL_MEMORY_GIB_COST_PER_SEC_USD
    return round(gpu_rate + cpu_rate + mem_rate, 8)


def _sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(8 << 20), b""):
            digest.update(chunk)
    return digest.hexdigest()


def score_assert_real_module(mod: Any, name: str) -> str:
    """Reject fake/stub modules injected into sys.modules."""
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


def score_assert_weights_prepopulated(
    weights_dir: Union[Path, str] = SCORE_WEIGHTS_DIR,
    *,
    verify_mert_sha256: bool = False,
) -> Dict[str, str]:
    """Verify both SheetSage2 adapter and pinned MERT-v2-FullSong weights exist locally on Volume."""
    root = Path(weights_dir)
    ss_dir = root / "SheetSage2"
    mert_dir = root / "MERT-v2-FullSong"
    missing: List[str] = []

    for rel in REQUIRED_SHEETSAGE2_FILES:
        p = ss_dir / rel
        if not p.is_file() or p.stat().st_size <= 0:
            missing.append(f"SheetSage2/{rel}")
    for rel in REQUIRED_MERT2_FILES:
        p = mert_dir / rel
        if not p.is_file() or p.stat().st_size <= 0:
            missing.append(f"MERT-v2-FullSong/{rel}")

    if missing:
        raise RuntimeError(
            f"Missing pre-downloaded SheetSage2/MERT-v2 weights in {root}: {missing}. "
            "Run pure-CPU `download_weights` first (downloading on GPU is forbidden)."
        )

    cfg = json.loads((ss_dir / "config.json").read_text(encoding="utf-8"))
    expected_sha = str(cfg.get("base_model_sha256") or PINNED_MERT2_SHA256).strip()
    if verify_mert_sha256 and expected_sha:
        actual_sha = _sha256_file(mert_dir / "model.safetensors")
        if actual_sha != expected_sha:
            raise RuntimeError(
                f"MERT-v2-FullSong model.safetensors SHA-256 mismatch: expected {expected_sha}, got {actual_sha}"
            )

    return {
        "sheetsage2_dir": str(ss_dir),
        "mert2_dir": str(mert_dir),
        "base_model_revision": str(cfg.get("base_model_revision") or PINNED_MERT2_REVISION),
        "base_model_sha256": expected_sha,
    }


def resolve_staged_audio_path(
    src: str,
    *,
    inputs_root: Union[Path, str] = SCORE_INPUTS_DIR,
    max_bytes: int = MAX_AUDIO_BYTES,
) -> Path:
    """Resolve a `staged://` input on shared Volume; structurally forbids direct remote HTTP fetches on GPU."""
    src_clean = str(src or "").strip()
    if not src_clean.startswith("staged://"):
        raise ValueError(
            "SheetSage2 worker only accepts staged:// Volume audio paths; direct remote downloads inside GPU containers are forbidden"
        )
    rel = src_clean[len("staged://") :].lstrip("/")
    if not rel or ".." in Path(rel).parts:
        raise ValueError("Invalid staged audio path")
    root = Path(inputs_root).resolve()
    staged_path = (root / rel).resolve()
    if not staged_path.is_relative_to(root) or not staged_path.is_file():
        raise ValueError(f"Staged audio asset missing: {src_clean}")
    size = staged_path.stat().st_size
    if size <= 0 or size > max_bytes:
        raise ValueError(f"Staged audio size invalid ({size} bytes; limit {max_bytes} bytes)")
    return staged_path


def normalize_transcribe_spec(body: Dict[str, Any]) -> Dict[str, Any]:
    """Validate and normalize a SheetSage2 transcription request spec."""
    if not isinstance(body, dict):
        raise ValueError("Request body must be a JSON object")

    staged_audio = str(body.get("staged_audio") or body.get("audio") or "").strip()
    if not staged_audio:
        raise ValueError("Missing required parameter 'staged_audio'")
    if not staged_audio.startswith("staged://"):
        raise ValueError("Parameter 'staged_audio' must start with 'staged://' (no direct remote URLs on GPU)")

    raw_melody_only = body.get("melody_only", False)
    if not isinstance(raw_melody_only, bool):
        raise ValueError("Parameter 'melody_only' must be a boolean (True or False)")

    raw_max_sec = body.get("max_seconds")
    if raw_max_sec is None or str(raw_max_sec).strip() == "":
        max_seconds: Optional[float] = DEFAULT_PROBE_MAX_SECONDS
    else:
        try:
            max_seconds = float(raw_max_sec)
        except Exception as exc:
            raise ValueError(f"Invalid max_seconds '{raw_max_sec}'") from exc
        if max_seconds < SCORE_MIN_DURATION_SEC or max_seconds > SCORE_MAX_DURATION_SEC:
            raise ValueError(f"max_seconds {max_seconds}s out of range [{SCORE_MIN_DURATION_SEC}, {SCORE_MAX_DURATION_SEC}]")

    dtype = str(body.get("dtype") or "bf16").strip().lower()
    if dtype not in VALID_DTYPES:
        raise ValueError(f"Unsupported dtype '{dtype}'; expected 'bf16' or 'fp32'")

    preset = str(body.get("preset") or "default").strip().lower()
    if preset not in VALID_PRESETS:
        raise ValueError(f"Unsupported preset '{preset}'; expected 'default' or 'paper'")

    return {
        "staged_audio": staged_audio,
        "melody_only": raw_melody_only,
        "max_seconds": round(max_seconds, 2),
        "dtype": dtype,
        "preset": preset,
    }


def validate_abc_score(abc_text: Optional[str], *, melody_only: bool = False) -> Dict[str, Any]:
    """Parse and verify ABC lead-sheet structural completeness (header, key, meter, voices, bars, notes, chords)."""
    txt = str(abc_text or "").strip()
    if not txt:
        raise ValueError("SheetSage2 produced an empty ABC score")

    lines = [ln.rstrip() for ln in txt.splitlines()]
    key_sig = ""
    meter = ""
    tempo = ""
    unit_len = ""
    has_x = False
    voices: List[str] = []
    body_lines: List[str] = []
    in_body = False

    for ln in lines:
        s = ln.strip()
        if not s or s.startswith("%"):
            continue
        if s.startswith("X:"):
            has_x = True
            continue
        if s.startswith("M:"):
            meter = s[2:].strip()
            continue
        if s.startswith("L:"):
            unit_len = s[2:].strip()
            continue
        if s.startswith("Q:"):
            tempo = s[2:].strip()
            continue
        if s.startswith("K:"):
            key_sig = s[2:].strip()
            in_body = True
            continue
        if s.startswith("V:"):
            v_name = s[2:].strip().split()[0] if s[2:].strip() else ""
            if v_name and v_name not in voices:
                voices.append(v_name)
            continue
        if s.startswith(("T:", "C:", "S:", "N:", "R:", "O:", "Z:")):
            continue
        if in_body:
            body_lines.append(s)

    if not has_x:
        raise ValueError("ABC score missing reference header 'X:'")
    if not key_sig:
        raise ValueError("ABC score missing key signature 'K:'")
    if not meter:
        raise ValueError("ABC score missing time signature 'M:'")

    body_joined = "\n".join(body_lines)
    chord_symbols = re.findall(r'"([A-G][#b]?[^"]*)"', body_joined)
    # Strip quoted chord annotations before counting pitch tokens so chord letters aren't miscounted as notes
    body_no_chords = re.sub(r'"[^"]*"', "", body_joined)
    note_tokens = re.findall(r"[_^=]?[A-Ga-g][,']*", body_no_chords)
    measure_bars = body_no_chords.count("|")

    if len(note_tokens) == 0:
        raise ValueError("ABC score contains zero pitched melody notes")
    if measure_bars < 1:
        raise ValueError("ABC score contains zero measure barlines ('|')")

    if melody_only and len(chord_symbols) > 0:
        raise ValueError(
            f"Expected melody_only=True ABC score to omit chord symbols, but found {len(chord_symbols)} chords"
        )

    return {
        "valid": True,
        "melody_only": melody_only,
        "key": key_sig,
        "meter": meter,
        "tempo": tempo,
        "unit_length": unit_len,
        "voices": voices,
        "measure_bars": measure_bars,
        "note_count": len(note_tokens),
        "chord_count": len(chord_symbols),
        "unique_chords": sorted(set(chord_symbols)),
        "char_length": len(txt),
        "line_count": len(lines),
    }



# ---------------------------------------------------------------------------
# Watchdog (SIGALRM=90s Hard Fuse + 15s Stage/VRAM/RSS Heartbeat)
# ---------------------------------------------------------------------------


def score_get_cuda_vram_mib() -> Tuple[float, float]:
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


def score_get_host_rss_gib() -> float:
    try:
        import psutil

        return psutil.Process(os.getpid()).memory_info().rss / (1024.0 ** 3)
    except Exception:
        return 0.0


def score_get_peak_host_rss_gib() -> float:
    cur = score_get_host_rss_gib()
    try:
        import resource

        raw = float(resource.getrusage(resource.RUSAGE_SELF).ru_maxrss)
        hwm_gib = raw / (1024.0 ** 3) if sys.platform == "darwin" else raw / (1024.0 * 1024.0)
        return max(cur, hwm_gib)
    except Exception:
        return cur


class score_InferenceWatchdog:
    """Enforces single-inference SIGALRM hard fuse and prints 15s VRAM/RSS heartbeats."""
