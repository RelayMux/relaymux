"""
RelayMux Managed Serverless Worker: MiniMax-Music3 Music Generator (Two-Tier Modal App, Single-Source Template)
Engine: MiniMaxAI/MiniMax-Music3 (MiniMax-Music3 Community License, free commercial use <= $20M annual revenue)
        via SGLang-Omni (8B Qwen3 Global LM + 0.6B RVQ Depth Decoder + 2.4B Flow-Matching DiT + DAV -> 32kHz Stereo)
Shared Volume: relaymux-shared-models (/models/minimax-music-3 weights + /models/minimax-music-3-outputs)

Architecture (strictly matching RelayMux Hub Async Audio Music `/v1/audio/music` Contract):
  1. Pure-CPU Weight Downloader (`download_weights`, gpu=None, cpu=4.0, memory=16384, timeout=360):
     - Pre-populates ONLY the minimal 29-file (~26.82 GiB) SGLang-Omni checkpoint subset from
       `MiniMaxAI/MiniMax-Music3` (skipping ~26.59 GiB of redundant diffusers & non-audio Qwen shards).
     - Commits shared Volume after each group; GPU containers run with `HF_HUB_OFFLINE=1` & `TRANSFORMERS_OFFLINE=1`.
  2. Tier-1 CPU FastAPI Gateway (`web_app`, 1.0 CPU / 1024 MiB, zero GPU wake):
     - Serves `GET /health` & `GET /v1/models` with `gpu_awakened=False` and explicit MiniMax-Music3 attribution.
     - Supports Modal Edge Proxy Auth (`RELAYMUX_PROXY_AUTH=true`) and Bearer token auth.
     - Accepts `POST /v1/audio/music`, validates & normalizes `prompt / lyrics / instrumental / duration /
       bpm / key_scale / vocal_language / audio_format / seed`, spawns GPU worker, returns HTTP 202 immediately.
     - Serves `GET /v1/audio/music/{job_id}`, `GET /v1/audio/music/{job_id}/content`,
       `POST /v1/audio/music/{job_id}/cancel`, and `DELETE /v1/audio/music/{job_id}` on CPU.
  3. Tier-2 GPU Worker (`MiniMaxMusic3Worker`, default L40S 48GB 4c/28G, both AR + DIT/DAV resident in 1 process):
     - Reuses pre-cached `lmsysorg/sglang:v0.5.23-cu130` (exact digest match with `sglang-omni/docker/Dockerfile`)
       + pinned `sglang-omni` (`--no-deps`), zero CUDA operator compilation.
     - Single-process AR + DIT/DAV (`--dit_dav.process minimax_music3_ar`) eliminates Modal seccomp `pidfd_getfd`
       CUDA IPC blocks and duplicate context overhead (measured peak VRAM 34.1 GiB, boot RAM peak 22.82 GiB,
       steady-state RAM 9.5-10.0 GiB, warm 60s song 137.1s / $0.00066756/s = ~¥0.66/song).
     - Fail-fast weight/CUDA/resident guards (rejects silent CPU downgrade or unexpected serial offload).
     - Dynamic `SIGALRM` hard fuse (180s short-track baseline scaling up to 990s for 300s tracks) + 15s NVML VRAM / process-tree RSS / stage heartbeat (`flush=True`).
     - Encodes 32kHz stereo MP3 (320kbps) / WAV / FLAC with explicit MiniMax-Music3 + AI-generated metadata tags
       and `ffprobe` + `ebur128` true-peak verification.

Compliance (MiniMax-Music3 Community License):
  - Free for commercial use up to $20M annual revenue.
  - Explicitly retains `"MiniMax-Music3"` model attribution and AI-generated disclosure in API responses,
    HTTP headers, and audio container metadata (never strips attribution).

"""

from collections import deque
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
from typing import Any, Callable, Dict, List, Optional, Set, Tuple, Union
import urllib.error
import urllib.request

import modal

APP_NAME = os.environ["RELAYMUX_APP_NAME"]
VOLUME_NAME = os.environ.get("RELAYMUX_SHARED_VOLUME", "relaymux-shared-models")
AUTH_SECRET_NAME = os.environ["RELAYMUX_AUTH_SECRET_NAME"]
GPU_SPEC = os.environ.get("MINIMAX_MUSIC3_GPU", os.environ.get("RELAYMUX_GPU", "L40S"))
WORKER_CPU = float(os.environ.get("RELAYMUX_WORKER_CPU", "4.0"))
WORKER_MEMORY_MIB = int(os.environ.get("RELAYMUX_WORKER_MEMORY_MIB", "28672"))
WORKER_TIMEOUT = min(1080, max(120, int(os.environ.get("RELAYMUX_WORKER_TIMEOUT", "1080"))))
SCALEDOWN_WINDOW = int(os.environ.get("RELAYMUX_SCALEDOWN_WINDOW", "15"))
ENABLE_GPU_SNAPSHOT = os.environ.get("RELAYMUX_GPU_SNAPSHOT", "false").lower() == "true"
PROXY_AUTH = True
INFERENCE_HARD_TIMEOUT_SEC = min(180, max(45, int(os.environ.get("MINIMAX_MUSIC3_INFERENCE_TIMEOUT_SEC", "180"))))
SERVER_STARTUP_TIMEOUT_SEC = min(240, max(90, int(os.environ.get("MINIMAX_MUSIC3_STARTUP_TIMEOUT_SEC", "240"))))
HEARTBEAT_INTERVAL_SEC = 15.0

SGLANG_BASE_IMAGE = "lmsysorg/sglang:v0.5.23-cu130"
SGLANG_OMNI_REPO = "https://github.com/sgl-project/sglang-omni.git"
SGLANG_OMNI_COMMIT = "b287191d2310753e8774aa9a9f9a177bc7bb7aef"
SGLANG_OMNI_DIR = "/opt/sglang-omni"
SGLANG_PORT = 30010
SGLANG_BASE_URL = f"http://127.0.0.1:{SGLANG_PORT}"

HF_MODEL_REPO = os.environ.get("RELAYMUX_HF_REPO", "MiniMaxAI/MiniMax-Music3")
WEIGHTS_ROOT = "/models"
WEIGHTS_DIR = "/models/minimax-music-3"
INPUTS_DIR = "/models/minimax-music-3-inputs"
OUTPUTS_DIR = "/models/minimax-music-3-outputs"
ALLOWED_VOLUME_INPUT_ROOTS = ("minimax-music-3-inputs",)
MAX_INPUT_BYTES = 50 * 1024 * 1024
INPUT_UPLOAD_TTL_SEC = 7200
INPUT_TMP_TTL_SEC = 900
INPUT_SWEEP_INTERVAL_SEC = 600
_LAST_INPUT_SWEEP_TS = 0.0
BENCH_DIR = "/models/minimax-music-3-bench"
INDUCTOR_CACHE_DIR = "/models/minimax-music-3-inductor-cache"

PUBLIC_MODEL_ID = os.environ.get("RELAYMUX_PUBLIC_MODEL_ID", "minimax-music-3")
UPSTREAM_MODEL_NAME = "MiniMax-Music3"
MODEL_LICENSE = "MiniMax-Music3 Community License (free commercial use <= $20M annual revenue)"
AI_GENERATED_DISCLOSURE = "AI-generated audio created with MiniMax-Music3 (MiniMaxAI/MiniMax-Music3)"

MIN_DURATION_SEC = 10.0
MAX_DURATION_SEC = 300.0
DEFAULT_DURATION_SEC = 60.0
AUDIO_FRAME_RATE = 25
MIN_AUDIO_FRAMES = int(MIN_DURATION_SEC * AUDIO_FRAME_RATE)
MAX_AUDIO_FRAMES = int(MAX_DURATION_SEC * AUDIO_FRAME_RATE)
MIN_BPM = 30
MAX_BPM = 300
SAMPLE_RATE = 32000

AR_KV_CACHE_BYTES = int(os.environ.get("MINIMAX_MUSIC3_KV_CACHE_BYTES", str(4 * 1024 * 1024 * 1024)))
AR_MAX_RUNNING_REQUESTS = max(1, int(os.environ.get("MINIMAX_MUSIC3_MAX_RUNNING_REQUESTS", "1")))
COMPILE_ACOUSTIC = os.environ.get("MINIMAX_MUSIC3_COMPILE_ACOUSTIC", "true").strip().lower() not in ("0", "false", "no", "off")
ACOUSTIC_DTYPE = os.environ.get("MINIMAX_MUSIC3_ACOUSTIC_DTYPE", "float32").strip().lower() or "float32"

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
L40S_COST_PER_SEC_USD = GPU_COST_PER_SEC_BY_SPEC["L40S"]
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
    "ar": "Arabic",
    "hi": "Hindi",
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
    "arabic": "ar",
    "hindi": "hi",
    "auto": "unknown",
    "": "unknown",
}

KEY_SCALE_SHORTHAND_RE = re.compile(r"^([A-Ga-g])([#b♯♭]?)\s*(m|min|minor|maj|major)?$", re.IGNORECASE)
INLINE_TAG_LINE_RE = re.compile(r"^([ \t]*(?:\[[^\]]+\][ \t]*)+)(.+)$")
JOB_ID_RE = re.compile(r"^[A-Za-z0-9_-]{1,128}$")
ACOUSTIC_DONE_RE = re.compile(
    r"MiniMax Music 3 acoustic done\s+request=(\S+)\s+hidden_frames=(\d+)\s+samples=(\d+)->(\d+)\s+"
    r"duration=([0-9.]+)s\s+sample_rate=(\d+)\s+finish_reason=(\S+)\s+elapsed=([0-9.]+)s"
)
AR_DONE_RE = re.compile(
    r"MiniMax Music 3 AR done\s+request=(\S+)\s+frames=(\d+)\s+prompt_tokens=(\d+)\s+"
    r"finish_reason=(\S+).*?elapsed=([0-9.]+)s"
)
AR_PROGRESS_RE = re.compile(
    r"MiniMax Music 3 AR progress\s+request=(\S+)\s+frames=(\d+)/(\d+)\s+elapsed=([0-9.]+)s"
)

AUDIO_SHARD_PREFIXES = ("model.audio_extra_embedding", "model.audio_decoder.")
REQUIRED_STATIC_FILES = (
    "config.json",
    "flowmatching_vae.pth",
    "dav.pth",
    "language_model/config.json",
    "language_model/model.safetensors.index.json",
    "qwen_7B/qwen_7B/config.json",
    "qwen_7B/qwen_7B/model.safetensors.index.json",
    "qwen_7B/qwen3-8B-tokenizer-music/tokenizer.json",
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
    "RELAYMUX_PUBLIC_MODEL_ID": PUBLIC_MODEL_ID,
    "RELAYMUX_WORKER_CPU": str(WORKER_CPU),
    "RELAYMUX_WORKER_MEMORY_MIB": str(WORKER_MEMORY_MIB),
    "RELAYMUX_SCALEDOWN_WINDOW": str(SCALEDOWN_WINDOW),
    "RELAYMUX_PROXY_AUTH": "true" if PROXY_AUTH else "false",
    "MINIMAX_MUSIC3_GPU": GPU_SPEC,
    "MINIMAX_MUSIC3_KV_CACHE_BYTES": str(AR_KV_CACHE_BYTES),
    "MINIMAX_MUSIC3_MAX_RUNNING_REQUESTS": str(AR_MAX_RUNNING_REQUESTS),
    "MINIMAX_MUSIC3_COMPILE_ACOUSTIC": "true" if COMPILE_ACOUSTIC else "false",
    "MINIMAX_MUSIC3_ACOUSTIC_DTYPE": ACOUSTIC_DTYPE,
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
        "huggingface-hub[hf_xet]>=0.36.0",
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

_GPU_ENV: Dict[str, str] = {
    "PATH": "/opt/sglang/bin:/usr/local/nvidia/bin:/usr/local/cuda/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
    "HF_HOME": "/models/hf-cache",
    "HF_HUB_OFFLINE": "1",
    "TRANSFORMERS_OFFLINE": "1",
    "TOKENIZERS_PARALLELISM": "false",
    "TORCHINDUCTOR_CACHE_DIR": INDUCTOR_CACHE_DIR,
    "PYTORCH_CUDA_ALLOC_CONF": "expandable_segments:True",
    "SGLANG_OMNI_AUTO_CLONE": "0",
    **_RUNTIME_ENV,
}

_INSTALL_APT_CMD = (
    "set -eu; "
    "apt-get update && apt-get install -y --no-install-recommends ffmpeg sox libsndfile1 git "
    "&& rm -rf /var/lib/apt/lists/*"
)

_INSTALL_OMNI_CMD = (
    "set -eu; "
    f"rm -rf {SGLANG_OMNI_DIR} && git init {SGLANG_OMNI_DIR} "
    f"&& git -C {SGLANG_OMNI_DIR} remote add origin {SGLANG_OMNI_REPO} "
    f"&& git -C {SGLANG_OMNI_DIR} fetch --depth 1 origin {SGLANG_OMNI_COMMIT} "
    f"&& git -C {SGLANG_OMNI_DIR} checkout FETCH_HEAD; "
    "/opt/sglang/bin/python -m pip install --no-cache-dir --no-deps "
    "cache-dit==1.3.0 addict==2.4.0 imageio==2.36.0 imageio-ffmpeg==0.5.1 "
    "soxr>=0.3.7 sox>=1.4.1 soundfile>=0.12.0 typer>=0.9.0 pybase64>=1.4.0 "
    "xxhash>=3.0.0 msgpack>=1.0.0 msgspec pyzmq>=25.0.0 psutil>=6.0.0; "
    "/opt/sglang/bin/python -c \"import importlib.util, subprocess, sys; "
    "need = [p for m, p in [('torchaudio', 'torchaudio==2.11.0'), ('scipy', 'scipy>=1.10.0'), "
    "('click', 'click>=8.1'), ('yaml', 'PyYAML>=6.0'), ('httpx', 'httpx>=0.27'), ('rich', 'rich>=13.0'), "
    "('shellingham', 'shellingham>=1.3'), ('cffi', 'cffi>=1.16'), ('torch_memory_saver', 'torch_memory_saver==0.0.10')] "
    "if importlib.util.find_spec(m) is None]; "
    "need and subprocess.check_call([sys.executable, '-m', 'pip', 'install', '--no-cache-dir', '--no-deps', *need])\"; "
    f"/opt/sglang/bin/python -m pip install --no-cache-dir --no-deps --no-build-isolation -e {SGLANG_OMNI_DIR}; "
    "/opt/sglang/bin/python -c \""
    "import torch, sglang, torchaudio.functional, cache_dit, soundfile, soxr, psutil; "
    "import sglang_omni.cli.serve, sglang_omni.serve.launcher, sglang_omni.serve.openai_api; "
    "import sglang_omni.models.minimax_music3.config, sglang_omni.models.minimax_music3.stages; "
    "import sglang_omni.models.minimax_music3.engine_builder, sglang_omni.models.minimax_music3.acoustic; "
    "print('sglang-omni minimax_music3 smoke OK torch=' + torch.__version__ + ' sglang=' + sglang.__version__)"
    "\""
)

gpu_image = (
    modal.Image.from_registry(SGLANG_BASE_IMAGE)
    .entrypoint([])
    .run_commands(_INSTALL_APT_CMD)
    .run_commands(_INSTALL_OMNI_CMD)
    .env(_GPU_ENV)
)


# ---------------------------------------------------------------------------
# Cost Accounting, Attribution Metadata & Parameter Normalization
# ---------------------------------------------------------------------------


def resolve_gpu_cost_per_sec_usd(gpu_spec: str = GPU_SPEC) -> float:
    clean = str(gpu_spec or "L40S").strip().upper()
    if clean in GPU_COST_PER_SEC_BY_SPEC:
        return GPU_COST_PER_SEC_BY_SPEC[clean]
    for key, val in GPU_COST_PER_SEC_BY_SPEC.items():
        if key.upper() == clean:
            return val
    return L40S_COST_PER_SEC_USD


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
    """Keep 180s SIGALRM fuse baseline for short tracks; scale up to 990s for 300s tracks."""
    dur = max(MIN_DURATION_SEC, float(duration_sec))
    return min(990, max(INFERENCE_HARD_TIMEOUT_SEC, math.ceil(dur * 3.0 + 90.0)))


def build_compliance_metadata() -> Dict[str, Any]:
    """Preserve explicit MiniMax-Music3 attribution & AI-generated disclosure per Community License."""
    return {
        "model_name": UPSTREAM_MODEL_NAME,
        "upstream_repo": HF_MODEL_REPO,
        "license": MODEL_LICENSE,
        "ai_generated": True,
        "ai_generated_disclosure": AI_GENERATED_DISCLOSURE,
    }


def _sanitize_error_message(msg: str) -> str:
    txt = str(msg or "MiniMax-Music3 generation failed").strip()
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


def sanitize_section_tag_lines(lyrics: str) -> str:
    """
    SGLang-Omni's `strip_text_after_leading_tags` drops any text on the same line after `[Verse]`/`[Chorus]`.
    Split inline `[Tag] lyric text` into `[Tag]\\nlyric text` so user lyrics are never silently lost.
    """
    out_lines: List[str] = []
    for raw_line in str(lyrics or "").replace("\r\n", "\n").replace("\r", "\n").split("\n"):
        m = INLINE_TAG_LINE_RE.match(raw_line)
        if m:
            tag_part = m.group(1).strip()
            rest = m.group(2).strip()
            out_lines.append(tag_part)
            if rest:
                out_lines.append(rest)
        else:
            out_lines.append(raw_line.rstrip())
    return "\n".join(out_lines).strip()


def build_music3_instructions(
    prompt: str,
    *,
    instrumental: bool,
    bpm: Optional[int],
    key_scale: str,
    vocal_language: str,
) -> str:
    """Build clean MiniMax-Music3 caption instructions preserving user style + optional structured cues."""
    base = str(prompt or "").strip() or (
        "An instrumental track with rich studio arrangement and clean stereo mastering"
        if instrumental
        else "A modern studio-produced song with expressive vocals and cohesive arrangement"
    )
    low = base.lower()
    extras: List[str] = []
    if instrumental and not any(k in low for k in ("instrumental", "no vocal", "without vocal", "纯音乐", "纯器乐", "无人声")):
        base = f"An instrumental piece, no vocals: {base}"
    if bpm is not None and "bpm" not in low:
        extras.append(f"at {bpm} BPM")
    if key_scale and key_scale.lower() not in low:
        extras.append(f"in {key_scale}")
    if not instrumental and vocal_language in LANGUAGE_DISPLAY:
        lang_label = LANGUAGE_DISPLAY[vocal_language]
        if lang_label.lower() not in low and vocal_language not in ("zh",) or (
            vocal_language == "zh" and not any(k in low for k in ("mandarin", "chinese", "中文", "国语", "华语"))
        ):
            extras.append(f"{lang_label} vocals")
    if extras:
        sep = ", " if not base.endswith((".", "!", "?", "。", ";")) else " "
        return f"{base}{sep}{', '.join(extras)}"
    return base
