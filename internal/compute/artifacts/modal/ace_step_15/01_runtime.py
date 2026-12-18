"""
RelayMux Managed Compute Artifact: ACE-Step 1.5 Music Generator (Two-Tier Modal App, Single-Source Template)
Engine: ACE-Music/ACE-Step-1.5 (Pure MIT) — 5Hz Music LM (1.7B) + Single-Tier 4B XL-Turbo DiT + 48kHz Stereo VAE
Shared Volume: relaymux-shared-models (/models/ace-step-1.5 weights + /models/ace-step-1.5-outputs)

Architecture (strictly matching RelayMux Async Audio Music `/v1/audio/music` Contract):
  1. Pure-CPU Weight Downloader (`download_weights`, gpu=None, cpu=4.0, memory=24576, timeout=240):
     - Pre-populates core shared components from `ACE-Music/Ace-Step1.5` (5Hz-LM 1.7B + Qwen3-Embedding-0.6B + VAE,
       excluding deprecated 2B `acestep-v15-turbo`) and `ACE-Music/acestep-v15-xl-turbo` (4B XL-Turbo, converted
       shard-by-shard FP32->BF16 on CPU).
     - Syncs official `acestep/models/xl_turbo/*.py` and commits shared Volume.
     - GPU containers run with `HF_HUB_OFFLINE=1` & `TRANSFORMERS_OFFLINE=1` (zero weight download on GPU).
  2. Tier-1 CPU FastAPI Gateway (`web_app`, 1.0 CPU / 1024 MiB, zero GPU wake):
     - Serves `GET /health` & `GET /v1/models` with `gpu_awakened=False`.
     - Supports Modal Edge Proxy Auth (`RELAYMUX_PROXY_AUTH=true`) and Bearer token auth.
     - Accepts `POST /v1/audio/music`, validates & normalizes `prompt / lyrics / instrumental / duration /
       bpm / key_scale / vocal_language / reference_audio / reference_mode(style|cover) / cover_strength /
       cover_noise_strength / expand_prompt / audio_format / seed`, spawns GPU worker, returns HTTP 202 immediately.
     - Serves `GET /v1/audio/music/{job_id}`, `GET /v1/audio/music/{job_id}/content`,
       `POST /v1/audio/music/{job_id}/cancel`, and `DELETE /v1/audio/music/{job_id}` on CPU.
  3. Tier-2 GPU Worker (`AceStep15Worker`, default L4 24GB 4c/20G + `ENABLE_GPU_SNAPSHOT=true`):
     - Fail-fast CUDA/BF16/zero-offload/real-module guards (rejects fake stubs or silent CPU downgrade).
     - Single-inference `SIGALRM=90s` hard fuse + 15s stage/VRAM/RSS heartbeat (`flush=True`).
     - GPU Snapshot permanently pre-warms 4B XL-Turbo DiT (`acestep-v15-xl-turbo`, 8-step, shift=3.0, CFG=1.0,
       zero DiT hot-swap overhead). `reference_mode="cover"` routes directly to continuous-latent `cover-nofsq`.
     - Encodes 48kHz stereo MP3 (320kbps) / WAV / FLAC + `ffprobe` & `ebur128` true-peak verification.

Deploy steps:
  1. modal run internal/compute/artifacts/modal/ace_step_15.py::download_weights
  2. RELAYMUX_PROXY_AUTH=true modal deploy internal/compute/artifacts/modal/ace_step_15.py
"""

import base64
import gc
import hmac
import ipaddress
import json
import mimetypes
import os
from pathlib import Path
import re
import secrets
import shutil
import signal
import socket
import subprocess
import sys
import threading
import time
from typing import Any, Callable, Dict, List, Optional, Tuple, Union
import urllib.error
import urllib.parse
import urllib.request
import wave

import modal

APP_NAME = os.environ.get("RELAYMUX_APP_NAME", "rm-ace-step-1-5")
VOLUME_NAME = os.environ.get("RELAYMUX_SHARED_VOLUME", "relaymux-shared-models")
AUTH_SECRET_NAME = os.environ.get("RELAYMUX_AUTH_SECRET_NAME", "rm-modal-auth")
GPU_SPEC = os.environ.get("ACE_STEP_GPU", os.environ.get("RELAYMUX_GPU", "L4"))
WORKER_CPU = float(os.environ.get("RELAYMUX_WORKER_CPU", "4.0"))
WORKER_MEMORY_MIB = int(os.environ.get("RELAYMUX_WORKER_MEMORY_MIB", "20480"))
WORKER_TIMEOUT = min(240, max(90, int(os.environ.get("RELAYMUX_WORKER_TIMEOUT", "240"))))
SCALEDOWN_WINDOW = int(os.environ.get("RELAYMUX_SCALEDOWN_WINDOW", "15"))
ENABLE_GPU_SNAPSHOT = os.environ.get("RELAYMUX_GPU_SNAPSHOT", "true").lower() == "true"
PROXY_AUTH = os.environ.get("RELAYMUX_PROXY_AUTH", "false").lower() == "true"
INFERENCE_HARD_TIMEOUT_SEC = min(90, max(30, int(os.environ.get("ACE_STEP_INFERENCE_TIMEOUT_SEC", "90"))))
HEARTBEAT_INTERVAL_SEC = 15.0

ACESTEP_GIT_REPO = "https://github.com/ACE-Music/ACE-Step-1.5.git"
ACESTEP_GIT_COMMIT = "ca1e85fe9430179831e6bc6be790c332190a3866"
ACESTEP_CODE_DIR = "/opt/ace_step_15"
_CLONE_ACESTEP_CMD = (
    f"rm -rf {ACESTEP_CODE_DIR} && git init {ACESTEP_CODE_DIR} "
    f"&& git -C {ACESTEP_CODE_DIR} remote add origin {ACESTEP_GIT_REPO} "
    f"&& git -C {ACESTEP_CODE_DIR} fetch --depth 1 origin {ACESTEP_GIT_COMMIT} "
    f"&& git -C {ACESTEP_CODE_DIR} checkout FETCH_HEAD"
)
FLASH_ATTN_WHEEL_URL = os.environ.get(
    "RELAYMUX_FLASH_ATTN_WHEEL_URL",
    "https://github.com/mjun0812/flash-attention-prebuild-wheels/releases/download/"
    "v0.7.12/flash_attn-2.8.3+cu128torch2.10-cp311-cp311-linux_x86_64.whl",
)

HF_MAIN_REPO = "ACE-Music/Ace-Step1.5"
HF_XL_TURBO_REPO = "ACE-Music/acestep-v15-xl-turbo"

WEIGHTS_ROOT = "/models"
WEIGHTS_DIR = "/models/ace-step-1.5"
OUTPUTS_DIR = "/models/ace-step-1.5-outputs"
INPUTS_DIR = "/models/ace-step-1.5-inputs"
ALLOWED_VOLUME_INPUT_ROOTS = ("ace-step-1.5-inputs",)
INPUT_UPLOAD_TTL_SEC = 7200
INPUT_TMP_TTL_SEC = 900
INPUT_SWEEP_INTERVAL_SEC = 600
_LAST_INPUT_SWEEP_TS = 0.0
BENCH_DIR = "/models/ace-step-1.5-bench"

PUBLIC_MODEL_ID = os.environ.get("RELAYMUX_PUBLIC_MODEL_ID", "ace-step-1.5")
DEFAULT_LM_MODEL = "acestep-5Hz-lm-1.7B"
LM_BACKEND = os.environ.get("ACE_STEP_LM_BACKEND", "vllm").strip().lower() or "vllm"
LM_MAX_VRAM_GB_24G_CARD = float(os.environ.get("ACE_STEP_LM_MAX_VRAM_GB", "5.5"))

MIN_DURATION_SEC = 10.0
MAX_DURATION_SEC = 480.0
DEFAULT_DURATION_SEC = 60.0
MIN_BPM = 30
MAX_BPM = 300
SAMPLE_RATE = 48000
MAX_REF_AUDIO_BYTES = 50 * 1024 * 1024
MAX_REF_AUDIO_DURATION_SEC = MAX_DURATION_SEC
VALID_REFERENCE_MODES = ("style", "cover")
COVER_REFERENCE_MODES = ("cover",)
REFERENCE_MODE_ALIASES: Dict[str, str] = {
    "style": "style",
    "cover": "cover",
    # Hidden backwards-compatible aliases; both map to canonical "cover" (upstream continuous-latent cover-nofsq)
    "cover-nofsq": "cover",
    "cover_nofsq": "cover",
}
DEFAULT_REFERENCE_MODE = "style"
DEFAULT_STYLE_COVER_STRENGTH = 0.2
DEFAULT_COVER_STRENGTH = 0.45
DEFAULT_COVER_NOISE_STRENGTH = 0.0
DIT_TEXT2MUSIC_INSTRUCTION = "Fill the audio semantic mask based on the given conditions:"
DIT_COVER_INSTRUCTION = "Generate audio semantic tokens based on the given conditions:"

DATA_URI_RE = re.compile(r"^data:([A-Za-z0-9.+-]+/[A-Za-z0-9.+-]+)(?:;[^;,]+)*;base64,(.+)$", re.DOTALL | re.IGNORECASE)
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
    "video/mp4": ".mp4",
    "video/webm": ".webm",
}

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

DIT_CONFIG_PATH = "acestep-v15-xl-turbo"
DIT_CODE_VARIANT = "xl_turbo"
DIT_PARAMS_LABEL = "4B"
LOCKED_INFERENCE_STEPS = 8
LOCKED_SHIFT = 3.0
LOCKED_GUIDANCE_SCALE = 1.0

VALID_AUDIO_FORMATS = {"mp3", "wav", "flac"}
AUDIO_FORMAT_MIME: Dict[str, str] = {
    "mp3": "audio/mpeg",
    "wav": "audio/wav",
    "flac": "audio/flac",
}

VALID_VOCAL_LANGUAGES = frozenset(
    {
        "ar", "az", "bg", "bn", "ca", "cs", "da", "de", "el", "en",
        "es", "fa", "fi", "fr", "he", "hi", "hr", "ht", "hu", "id",
        "is", "it", "ja", "ko", "la", "lt", "ms", "ne", "nl", "no",
        "pa", "pl", "pt", "ro", "ru", "sa", "sk", "sr", "sv", "sw",
        "ta", "te", "th", "tl", "tr", "uk", "ur", "vi", "yue", "zh",
        "unknown",
    }
)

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
    "french": "fr",
    "german": "de",
    "spanish": "es",
    "italian": "it",
    "russian": "ru",
    "portuguese": "pt",
    "arabic": "ar",
    "hindi": "hi",
    "auto": "unknown",
    "": "unknown",
}

KEY_SCALE_SHORTHAND_RE = re.compile(r"^([A-Ga-g])([#b♯♭]?)\s*(m|min|minor|maj|major)?$", re.IGNORECASE)
JOB_ID_RE = re.compile(r"^[A-Za-z0-9_-]{1,128}$")

REQUIRED_CORE_WEIGHT_SUBPATHS = (
    "Qwen3-Embedding-0.6B/model.safetensors",
    "vae/diffusion_pytorch_model.safetensors",
    "acestep-5Hz-lm-1.7B/model.safetensors",
)

app = modal.App(APP_NAME)
weights_vol = modal.Volume.from_name(VOLUME_NAME, create_if_missing=True)
auth_secret = modal.Secret.from_name(AUTH_SECRET_NAME)
jobs_dict = modal.Dict.from_name(f"{APP_NAME}-jobs", create_if_missing=True)

cpu_image = modal.Image.debian_slim(python_version="3.11").pip_install(
    "fastapi[standard]>=0.115.0",
    "httpx>=0.27.0",
)

cpu_download_image = (
    modal.Image.debian_slim(python_version="3.11")
    .apt_install("git")
    .pip_install(
        "torch==2.10.0",
        index_url="https://download.pytorch.org/whl/cpu",
    )
    .pip_install(
        "huggingface_hub>=0.28",
        "hf_transfer>=0.1.9",
        "safetensors>=0.5",
        "numpy>=2.0",
        "psutil>=6.0.0",
    )
    .run_commands(_CLONE_ACESTEP_CMD)
    .env(
        {
            "HF_HUB_ENABLE_HF_TRANSFER": "1",
            "HF_XET_HIGH_PERFORMANCE": "1",
            "HF_HOME": "/models/hf-cache",
        }
    )
)

# Modal GPU Snapshot (cuCheckpoint) forbids expandable_segments:True, while nano-vllm CUDA Graphs
# crash under backend:cudaMallocAsync; PyTorch's default native caching allocator (expandable_segments:False)
# is compatible with BOTH Modal GPU Snapshot and nano-vllm CUDA Graphs.
_GPU_ENV: Dict[str, str] = {
    "ACESTEP_CHECKPOINTS_DIR": WEIGHTS_DIR,
    "ACESTEP_DISABLE_TQDM": "1",
    "TOKENIZERS_PARALLELISM": "false",
    "HF_HOME": "/models/hf-cache",
    "HF_HUB_OFFLINE": "1",
    "TRANSFORMERS_OFFLINE": "1",
    "PYTORCH_CUDA_ALLOC_CONF": "expandable_segments:False" if ENABLE_GPU_SNAPSHOT else "expandable_segments:True",
}

gpu_image = (
    modal.Image.debian_slim(python_version="3.11")
    .apt_install("git", "ffmpeg", "libsndfile1")
    .pip_install(
        "torch==2.10.0",
        "torchvision==0.25.0",
        "torchaudio==2.10.0",
        index_url="https://download.pytorch.org/whl/cu128",
    )
    .pip_install(
        "transformers>=4.51.0,<4.58.0",
        "diffusers>=0.37.0",
        "accelerate>=1.12.0",
        "einops>=0.8.1",
        "scipy>=1.10.1",
        "soundfile>=0.13.1",
        "loguru>=0.7.3",
        "numpy>=2.0",
        "safetensors>=0.5",
        "tqdm>=4.66",
        "pyyaml>=6.0",
        "toml>=0.10.2",
        "xxhash>=3.5.0",
        "psutil>=6.0.0",
        "diskcache>=5.6.3",
        "vector-quantize-pytorch>=1.27.15",
        "numba>=0.63.1",
        "pywavelets>=1.9.0",
        "pytorch-wavelets>=1.3.0",
        "peft>=0.18.0",
        "huggingface_hub>=0.28",
        "hf_transfer>=0.1.9",
        "setuptools<72",
    )
    .pip_install(FLASH_ATTN_WHEEL_URL)
    .run_commands(
        _CLONE_ACESTEP_CMD,
        f"pip install --no-deps -e {ACESTEP_CODE_DIR}",
        f"pip install --no-deps -e {ACESTEP_CODE_DIR}/acestep/third_parts/nano-vllm",
    )
    .env(_GPU_ENV)
)
