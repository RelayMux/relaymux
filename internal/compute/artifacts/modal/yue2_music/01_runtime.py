"""
RelayMux Managed Serverless Worker: YuE2-3B Music Generator (Two-Tier Modal App, Single-Source Template)
Engine: m-a-p/YuE2-3B (3.63B AR-NAR Mixture-of-Transformers) + m-a-p/YuE2-Vae (48kHz Stereo VAE)
        via official `yue2_infer==0.1.5` (PyTorch 2.10 + CUDA Graphs + native FlashAttention SDPA, zero CUDA compile)
Shared Volume: relaymux-shared-models (/models/yue2 weights + /models/yue2-outputs)

GOVERNANCE & DEPLOYMENT:
  - YuE2-3B + SheetSage2 is published as a standard `access_mode='public'` commercial catalog blueprint
    (operators may optionally switch individual published models to `whitelist_only`).
  - Customer responses expose only white-labeled audio & score metadata (`cot`, `abc_score`, `score_status`,
    `duration_ms`, `sample_rate`, `channels`, `seed_used`).

Architecture (strictly matching RelayMux Hub Async Audio Music `/v1/audio/music` Contract):
  1. Pure-CPU Weight Downloader (`download_weights`, gpu=None, cpu=4.0, memory=16384, timeout=300):
     - Pre-populates ONLY `m-a-p/YuE2-3B` (~6.76 GiB) + `m-a-p/YuE2-Vae` (~0.49 GiB) = ~7.25 GiB into
       `/models/yue2/{YuE2-3B,YuE2-Vae}`, verifies SHA-256 weight manifests once on CPU, and commits Volume.
     - GPU containers run with `HF_HUB_OFFLINE=1` & `TRANSFORMERS_OFFLINE=1` (zero weight download on GPU).
  2. Tier-1 CPU FastAPI Gateway (`web_app`, 1.0 CPU / 1024 MiB, zero GPU wake):
     - Serves `GET /health` & `GET /v1/models` with `gpu_awakened=False` and explicit CC BY-NC 4.0 metadata.
     - Supports Modal Edge Proxy Auth (`RELAYMUX_PROXY_AUTH=true`) and Bearer token auth.
     - Accepts `POST /v1/audio/music`, validates & normalizes `prompt / lyrics / instrumental / duration /
       bpm / key_scale / vocal_language / cot / abc / include_abc_score / audio_format / seed`, spawns GPU worker,
       returns HTTP 202 immediately.
     - Serves `GET /v1/audio/music/{job_id}`, `GET /v1/audio/music/{job_id}/content`,
       `POST /v1/audio/music/{job_id}/cancel`, and `DELETE /v1/audio/music/{job_id}` on CPU.
  3. Tier-2 GPU Worker (`YuE2MusicWorker`, default L4 24GB 4c/24G + `ENABLE_GPU_SNAPSHOT=true`):
     - Measured on Modal L4 24GB: 50.9-51.1 tok/s, 60s Chinese vocal 61.8s / 60s instrumental 67.8s,
       peak VRAM 7.66 GiB (alloc) / 7.90 GiB (res), peak Host RSS 17.64 GiB -> right-sized to 4c/24G
       ($0.00031168/s, ~¥0.14/60s song).
     - Fail-fast CUDA/BF16/offline-weights/real-module guards (rejects stubs or silent CPU downgrade).
     - Dynamic `SIGALRM` hard fuse (180s short-track baseline scaling up to 630s for 300s tracks) + 15s stage/tok-s/VRAM/RSS heartbeat (`flush=True`).
     - Optionally exposes generated ABC notation lead sheet in `metadata.abc_score` (when `cot != "off"`).
     - Encodes 48kHz stereo MP3 (320kbps) / WAV / FLAC + `ffprobe` & `ebur128` true-peak verification.

"""

import gc
import hashlib
import hmac
import json
import math
import mimetypes
import os
from pathlib import Path
import re
import secrets
import shutil
import signal
import subprocess
import sys
import threading
import time
from typing import Any, Callable, Dict, List, Optional, Tuple, Union
import urllib.request

import modal

APP_NAME = os.environ["RELAYMUX_APP_NAME"]
VOLUME_NAME = os.environ.get("RELAYMUX_SHARED_VOLUME", "relaymux-shared-models")
AUTH_SECRET_NAME = os.environ["RELAYMUX_AUTH_SECRET_NAME"]
GPU_SPEC = os.environ.get("YUE2_GPU", os.environ.get("RELAYMUX_GPU", "L4"))
WORKER_CPU = float(os.environ.get("RELAYMUX_WORKER_CPU", "4.0"))
WORKER_MEMORY_MIB = int(os.environ.get("RELAYMUX_WORKER_MEMORY_MIB", "24576"))
WORKER_TIMEOUT = min(780, max(120, int(os.environ.get("RELAYMUX_WORKER_TIMEOUT", "780"))))
SCALEDOWN_WINDOW = int(os.environ.get("RELAYMUX_SCALEDOWN_WINDOW", "15"))
ENABLE_GPU_SNAPSHOT = os.environ.get("RELAYMUX_GPU_SNAPSHOT", "true").lower() == "true"
PROXY_AUTH = True
INFERENCE_HARD_TIMEOUT_SEC = min(180, max(45, int(os.environ.get("YUE2_INFERENCE_TIMEOUT_SEC", "180"))))
HEARTBEAT_INTERVAL_SEC = 15.0

YUE2_WHEEL_URL = os.environ.get(
    "RELAYMUX_YUE2_WHEEL_URL",
    "https://huggingface.co/m-a-p/YuE2-3B/resolve/main/yue2_infer-0.1.5-py3-none-any.whl",
)
HF_MODEL_REPO = os.environ.get("RELAYMUX_HF_REPO", "m-a-p/YuE2-3B")
HF_VAE_REPO = os.environ.get("YUE2_VAE_REPO", "m-a-p/YuE2-Vae")
INSTRUMENTAL_LORA_REPO = os.environ.get("YUE2_INSTRUMENTAL_LORA_REPO", "stevensu/YuE2-3B-instrumental-kto-lora")
INSTRUMENTAL_LORA_FILE = os.environ.get("YUE2_INSTRUMENTAL_LORA_FILE", "adapter.safetensors")
INSTRUMENTAL_LORA_SHA256 = os.environ.get(
    "YUE2_INSTRUMENTAL_LORA_SHA256",
    "27643e2bc397a84eb6549eeddea3e704632b10ad02b248e951d0510ad39a829e",
).strip()
INSTRUMENTAL_LORA_ENABLED = os.environ.get("YUE2_INSTRUMENTAL_LORA_ENABLED", "true").strip().lower() != "false"

WEIGHTS_ROOT = "/models"
WEIGHTS_DIR = "/models/yue2"
MOT_WEIGHTS_DIR = "/models/yue2/YuE2-3B"
VAE_WEIGHTS_DIR = "/models/yue2/YuE2-Vae"
INSTRUMENTAL_LORA_PATH = "/models/yue2/loras/stevensu_kto.safetensors"
INPUTS_DIR = "/models/yue2-inputs"
OUTPUTS_DIR = "/models/yue2-outputs"
ALLOWED_VOLUME_INPUT_ROOTS = ("yue2-inputs",)
MAX_INPUT_BYTES = 10 * 1024 * 1024
MAX_ABC_BYTES = 32000
INPUT_UPLOAD_TTL_SEC = 7200
INPUT_TMP_TTL_SEC = 900
INPUT_SWEEP_INTERVAL_SEC = 600
_LAST_INPUT_SWEEP_TS = 0.0
BENCH_DIR = "/models/yue2-bench"

PUBLIC_MODEL_ID = os.environ.get("RELAYMUX_PUBLIC_MODEL_ID", "yue2")
UPSTREAM_MODEL_NAME = "YuE2-3B"
MODEL_LICENSE = "YuE2-3B Commercial / Authorized Deployment"
AI_GENERATED_DISCLOSURE = "AI-generated audio created with YuE2-3B"
COMMERCIAL_USE_ALLOWED = True
DEFAULT_ACCESS_MODE = "public"

MIN_DURATION_SEC = 10.0
MAX_DURATION_SEC = 300.0
DEFAULT_DURATION_SEC = 60.0
AUDIO_FRAME_RATE = 25
MIN_SEMANTIC_TOKENS = int(MIN_DURATION_SEC * AUDIO_FRAME_RATE)
MAX_SEMANTIC_TOKENS = int(MAX_DURATION_SEC * AUDIO_FRAME_RATE)
MIN_BPM = 30
MAX_BPM = 300
SAMPLE_RATE = 48000
DEFAULT_COT_MODE = os.environ.get("YUE2_DEFAULT_COT", "full").strip().lower() or "full"
DEFAULT_ODE_STEPS = max(8, min(64, int(os.environ.get("YUE2_ODE_STEPS", "32"))))
VALID_COT_MODES = frozenset({"full", "melody", "off"})

GPU_COST_PER_SEC_BY_SPEC: Dict[str, float] = {
    "T4": 0.00015,
    "L4": 0.000206,
    "A10G": 0.000275,
    "L40S": 0.000553,
    "A100-40GB": 0.000608,
    "A100-80GB": 0.000747,
    "H100": 0.001192,
    "RTX-PRO-6000": 0.000942,
    "B200": 0.001736,
}
L4_COST_PER_SEC_USD = GPU_COST_PER_SEC_BY_SPEC["L4"]
MODAL_CPU_CORE_COST_PER_SEC_USD = 0.0000131
MODAL_MEMORY_GIB_COST_PER_SEC_USD = 0.00000222
USD_TO_CNY = float(os.environ.get("RELAYMUX_USD_TO_CNY", "7.2"))

VALID_AUDIO_FORMATS = {"mp3", "wav", "flac"}
AUDIO_FORMAT_MIME: Dict[str, str] = {
    "mp3": "audio/mpeg",
    "wav": "audio/wav",
    "flac": "audio/flac",
}
AUDIO_EXT_BY_MIME: Dict[str, str] = {
    "audio/mpeg": ".mp3",
    "audio/mp3": ".mp3",
    "audio/wav": ".wav",
    "audio/x-wav": ".wav",
    "audio/wave": ".wav",
    "audio/flac": ".flac",
    "audio/x-flac": ".flac",
    "audio/ogg": ".ogg",
    "audio/opus": ".opus",
    "audio/aac": ".aac",
    "audio/mp4": ".m4a",
    "audio/x-m4a": ".m4a",
    "audio/webm": ".webm",
}

LANGUAGE_DISPLAY: Dict[str, str] = {
    "zh": "Mandarin Chinese",
    "yue": "Cantonese",
    "en": "English",
    "ja": "Japanese",
    "ko": "Korean",
    "es": "Spanish",
    "fr": "French",
    "de": "German",
    "it": "Italian",
    "pt": "Portuguese",
    "ru": "Russian",
}

LANGUAGE_ALIASES: Dict[str, str] = {
    "chinese": "zh",
    "mandarin": "zh",
    "zh-cn": "zh",
    "zh_cn": "zh",
    "zh-tw": "zh",
    "zh-hans": "zh",
    "zh-hant": "zh",
    "cn": "zh",
    "cantonese": "yue",
    "zh-hk": "yue",
    "english": "en",
    "en-us": "en",
    "en-gb": "en",
    "japanese": "ja",
    "jp": "ja",
    "korean": "ko",
    "kr": "ko",
    "spanish": "es",
    "french": "fr",
    "german": "de",
    "italian": "it",
    "portuguese": "pt",
    "russian": "ru",
    "auto": "unknown",
    "": "unknown",
}

KEY_SCALE_SHORTHAND_RE = re.compile(r"^([A-Ga-g])([#b♯♭]?)\s*(m|min|minor|maj|major)?$", re.IGNORECASE)
JOB_ID_RE = re.compile(r"^[A-Za-z0-9_-]{1,128}$")

REQUIRED_MOT_FILES = (
    "config.json",
    "model.safetensors",
    "qwen.tiktoken",
    "weights_manifest.json",
)
REQUIRED_VAE_FILES = (
    "config.json",
    "model.safetensors",
    "weights_manifest.json",
)
ALLOW_MODEL_PATTERNS = (
    "config.json",
    "generation_config.json",
    "yue2_generation_config.json",
    "weights_manifest.json",
    "model.safetensors",
    "model.safetensors.index.json",
    "model-?????-of-?????.safetensors",
    "qwen.tiktoken",
    "modeling_yue2.py",
    "modeling_vae.py",
    "LICENSE",
    "THIRD_PARTY_NOTICES.md",
    "licenses/*",
)

# App modules are imported again in remote containers, outside the deploy CLI environment.
runtime_names = modal.Secret.from_dict({
    "RELAYMUX_APP_NAME": APP_NAME,
    "RELAYMUX_AUTH_SECRET_NAME": AUTH_SECRET_NAME,
})
app = modal.App(APP_NAME, secrets=[runtime_names])
weights_vol = modal.Volume.from_name(VOLUME_NAME, create_if_missing=True)
auth_secret = modal.Secret.from_name(AUTH_SECRET_NAME)
jobs_dict = modal.Dict.from_name(f"{APP_NAME}-jobs", create_if_missing=True)

_RUNTIME_ENV: Dict[str, str] = {
    "RELAYMUX_APP_NAME": APP_NAME,
    "RELAYMUX_SHARED_VOLUME": VOLUME_NAME,
    "RELAYMUX_PUBLIC_MODEL_ID": PUBLIC_MODEL_ID,
    "RELAYMUX_WORKER_CPU": str(WORKER_CPU),
    "RELAYMUX_WORKER_MEMORY_MIB": str(WORKER_MEMORY_MIB),
    "RELAYMUX_SCALEDOWN_WINDOW": str(SCALEDOWN_WINDOW),
    "RELAYMUX_PROXY_AUTH": "true" if PROXY_AUTH else "false",
    "RELAYMUX_GPU_SNAPSHOT": "true" if ENABLE_GPU_SNAPSHOT else "false",
    "YUE2_GPU": GPU_SPEC,
    "YUE2_DEFAULT_COT": DEFAULT_COT_MODE,
    "YUE2_ODE_STEPS": str(DEFAULT_ODE_STEPS),
    "YUE2_INSTRUMENTAL_LORA_ENABLED": "true" if INSTRUMENTAL_LORA_ENABLED else "false",
}

cpu_image = (
    modal.Image.debian_slim(python_version="3.11")
    .pip_install(
        "fastapi[standard]>=0.115.0",
        "httpx>=0.27.0",
    )
    .env(_RUNTIME_ENV)
)

cpu_download_image = (
    modal.Image.debian_slim(python_version="3.11")
    .pip_install(
        "huggingface-hub==0.36.2",
        "hf_transfer>=0.1.9",
        "psutil>=6.0.0",
    )
    .env(
        {
            "HF_HUB_ENABLE_HF_TRANSFER": "1",
            "HF_XET_HIGH_PERFORMANCE": "1",
            "HF_HOME": "/models/hf-cache",
            **_RUNTIME_ENV,
        }
    )
)

# Modal GPU Snapshot (cuCheckpoint) forbids expandable_segments:True and cudaMallocAsync;
# PyTorch's native caching allocator (expandable_segments:False) works with both GPU Snapshot & CUDA Graphs.
_GPU_ENV: Dict[str, str] = {
    "TOKENIZERS_PARALLELISM": "false",
    "HF_HOME": "/models/hf-cache",
    "HF_HUB_OFFLINE": "1",
    "TRANSFORMERS_OFFLINE": "1",
    "PYTORCH_CUDA_ALLOC_CONF": "expandable_segments:False" if ENABLE_GPU_SNAPSHOT else "expandable_segments:True",
    **_RUNTIME_ENV,
}

gpu_image = (
    modal.Image.debian_slim(python_version="3.11")
    .apt_install("ffmpeg", "libsndfile1")
    .pip_install(
        "torch==2.10.0",
        index_url="https://download.pytorch.org/whl/cu128",
    )
    .pip_install(
        "transformers==4.57.6",
        "huggingface-hub==0.36.2",
        "safetensors==0.7.0",
        "tiktoken==0.12.0",
        "numpy==2.2.6",
        "soundfile==0.13.1",
        "accelerate==1.13.0",
        "psutil>=6.0.0",
    )
    .run_commands(
        f"pip install --no-cache-dir --no-deps {YUE2_WHEEL_URL}",
        "python -c \"import torch, transformers, yue2.pipeline, yue2.modeling_yue2, yue2.modeling_vae; "
        "print('yue2_infer smoke OK torch=' + torch.__version__ + ' transformers=' + transformers.__version__)\"",
    )
    .env(_GPU_ENV)
)


# ---------------------------------------------------------------------------
# Cost Accounting, Compliance Metadata & Parameter Normalization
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
    """Keep 180s SIGALRM fuse baseline for short tracks; scale up to 630s for 300s tracks."""
    dur = max(MIN_DURATION_SEC, float(duration_sec))
    return min(630, max(INFERENCE_HARD_TIMEOUT_SEC, math.ceil(dur * 1.8 + 90.0)))


def build_compliance_metadata() -> Dict[str, Any]:
    """Internal worker governance metadata (filtered by gateway white-label firewall)."""
    return {
        "model_name": UPSTREAM_MODEL_NAME,
        "upstream_repo": HF_MODEL_REPO,
        "vae_repo": HF_VAE_REPO,
        "license": MODEL_LICENSE,
        "commercial_use_allowed": COMMERCIAL_USE_ALLOWED,
        "access_mode": DEFAULT_ACCESS_MODE,
        "ai_generated": True,
        "ai_generated_disclosure": AI_GENERATED_DISCLOSURE,
    }


def _sanitize_error_message(msg: str) -> str:
    txt = str(msg or "YuE2 music generation failed").strip()
    txt = re.sub(r"https?://[^\s'\"<>]+", "[url]", txt)
    txt = re.sub(r"/(?:models|tmp|opt|root)/[^\s'\"<>]+", "[path]", txt)
    return txt[:600]


def resolve_volume_input_uri(
    uri: str,
    *,
    weights_root: Union[Path, str] = WEIGHTS_ROOT,
    max_bytes: int = MAX_INPUT_BYTES,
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
        raise ValueError("Shared volume audio input missing or out of bounds")
    size = candidate.stat().st_size
    if size <= 0 or size > max_bytes:
        raise ValueError(f"Shared volume audio input size invalid ({size} bytes; limit {max_bytes} bytes)")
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


def normalize_vocal_language(raw: Any) -> str:
    if raw is None:
        return "unknown"
    txt = str(raw).strip().lower()
    if not txt:
        return "unknown"
    mapped = LANGUAGE_ALIASES.get(txt, txt)
    if mapped == "unknown" or mapped in LANGUAGE_DISPLAY:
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


def normalize_cot_mode(raw: Any, default_cot: str = DEFAULT_COT_MODE) -> str:
    txt = str(raw if raw is not None and str(raw).strip() != "" else default_cot).strip().lower()
    if txt not in VALID_COT_MODES:
        raise ValueError(f"Unsupported cot '{raw}'; expected 'full', 'melody', or 'off'")
    return txt


def build_yue2_style(
    prompt: str,
    *,
    instrumental: bool,
    bpm: Optional[int],
    key_scale: str,
    vocal_language: str,
) -> str:
    base = str(prompt or "").strip() or (
        "Instrumental, warm acoustic arrangement, stereo studio mix"
        if instrumental
        else "Modern studio pop, expressive vocals, balanced stereo mix"
    )
    low = base.lower()
    extras: List[str] = []
    if instrumental and not any(k in low for k in ("instrumental", "no vocal", "without vocal", "纯音乐", "纯器乐")):
        base = f"Instrumental, no vocals, {base}"
    if bpm is not None and "bpm" not in low:
        extras.append(f"{bpm} BPM")
    if key_scale and key_scale.lower() not in low:
        extras.append(key_scale)
    if not instrumental and vocal_language in LANGUAGE_DISPLAY:
        lang_label = LANGUAGE_DISPLAY[vocal_language]
        if (vocal_language == "zh" and not any(k in low for k in ("mandarin", "chinese", "中文", "国语", "华语"))) or (
            vocal_language != "zh" and lang_label.lower() not in low
        ):
            extras.append(f"{lang_label} vocals")
    if extras:
        return f"{base}, {', '.join(extras)}"
    return base
