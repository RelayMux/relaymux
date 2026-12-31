"""
RelayMux Managed Serverless Worker: VoxCPM2 48kHz Speech & Dubbing (Two-Tier Modal App)
Engine: openbmb/VoxCPM2 (Apache-2.0, 2B, tokenizer-free native 48kHz)
Shared Volume: relaymux-shared-models (/models/voxcpm2 weights + /models/voxcpm2-outputs)

Architecture (matching RelayMux `/v1/audio/speech` Managed Async Contract):
  1. Pure-CPU Weight Downloader (`download_weights`, gpu=None, cpu=4.0, memory=16384, timeout=360):
     - Downloads `openbmb/VoxCPM2` into `/models/voxcpm2/VoxCPM2`, verifies required files and
       safetensors headers via pure-Python struct (no torch required), and commits Volume.
  2. Tier-1 CPU FastAPI Gateway (`web_app`, 1.0 CPU / 1024 MiB, min_containers=0, proxy auth):
     - Serves `GET /health` & `GET /v1/models` without waking GPU (`gpu_awakened=False`).
     - Validates `POST /v1/audio/speech` (VoiceDesign, Controllable Clone, Exact Continuation Clone),
       rejects `reference_audio_url` and private URIs, spawns `VoxCPM2Worker`, returns HTTP 202.
     - Serves job status (`GET /{job_id}`), content (`GET /{job_id}/content`), and cancel
       (`POST /{job_id}/cancel`, `DELETE /{job_id}`).
  3. Tier-2 GPU Worker (`VoxCPM2Worker`, L4 24GB, 4c/24G, GPU Snapshot enabled):
     - `enable_memory_snapshot=True`, `experimental_options={"enable_gpu_snapshot": True}`,
       `scaledown_window=15`, `min_containers=0`, `timeout=360`, `SIGALRM=240`, `HF_HUB_OFFLINE=1`.
     - Smart punctuation-aware long-text chunking (30-55 CJK / 140-200 Latin chars per chunk) with
       Chunk-1 timbre locking for multi-chunk VoiceDesign and anti-BGM promo prompt hygiene.
     - Broadcast loudness normalization (-16 LUFS / -1.5 dBTP), decoded-PCM `duration_ms` probing,
       and unconditional cleanup of temporary reference audio files.
"""

import base64
import gc
import json
import math
import os
from pathlib import Path
import re
import secrets
import shutil
import signal
import struct
import subprocess
import sys
import tempfile
import threading
import time
from typing import Any, Callable, Dict, List, Optional, Tuple

import modal

APP_NAME = os.environ["RELAYMUX_APP_NAME"]
VOLUME_NAME = os.environ.get("RELAYMUX_SHARED_VOLUME", "relaymux-shared-models")
AUTH_SECRET_NAME = os.environ["RELAYMUX_AUTH_SECRET_NAME"]
GPU_SPEC = os.environ.get("VOXCPM2_GPU", os.environ.get("RELAYMUX_GPU", "L4"))
WORKER_CPU = float(os.environ.get("RELAYMUX_WORKER_CPU", "4.0"))
WORKER_MEMORY_MIB = int(os.environ.get("RELAYMUX_WORKER_MEMORY_MIB", "24576"))
WORKER_TIMEOUT = min(480, max(120, int(os.environ.get("RELAYMUX_WORKER_TIMEOUT", "360"))))
SCALEDOWN_WINDOW = int(os.environ.get("RELAYMUX_SCALEDOWN_WINDOW", "15"))
ENABLE_GPU_SNAPSHOT = os.environ.get("RELAYMUX_GPU_SNAPSHOT", "true").lower() == "true"
VOXCPM2_OPTIMIZE = os.environ.get("VOXCPM2_OPTIMIZE", "false").lower() == "true"
PROXY_AUTH = True
INFERENCE_HARD_TIMEOUT_SEC = min(300, max(60, int(os.environ.get("VOXCPM2_INFERENCE_TIMEOUT_SEC", "240"))))
HEARTBEAT_INTERVAL_SEC = 15.0

HF_MODEL_REPO = os.environ.get("VOXCPM2_HF_REPO", "openbmb/VoxCPM2")
WEIGHTS_ROOT = "/models"
WEIGHTS_DIR = "/models/voxcpm2"
MODEL_DIR = "/models/voxcpm2/VoxCPM2"
OUTPUTS_DIR = "/models/voxcpm2-outputs"

PUBLIC_MODEL_ID = os.environ.get("RELAYMUX_PUBLIC_MODEL_ID", "voxcpm2")
UPSTREAM_MODEL_NAME = "VoxCPM2"
MODEL_LICENSE = "Apache-2.0"
COMMERCIAL_USE_ALLOWED = True
DEFAULT_ACCESS_MODE = "public"

NATIVE_SAMPLE_RATE = 48000
MAX_INPUT_CHARS = 10000
MAX_REFERENCE_AUDIO_BYTES = 10 * 1024 * 1024
MAX_CHUNKS_PER_JOB = 120
JOB_ID_RE = re.compile(r"^[A-Za-z0-9_-]{1,128}$")

AUDIO_FORMAT_MIME: Dict[str, str] = {
    "mp3": "audio/mpeg",
    "wav": "audio/wav",
    "flac": "audio/flac",
}

REQUIRED_MODEL_FILES = (
    "config.json",
    "model.safetensors",
)
MODEL_IGNORE_PATTERNS = (
    "assets/*",
    "examples/*",
    "*.md",
    ".gitattributes",
)

MODAL_GPU_RATES_USD_PER_SEC: Dict[str, float] = {
    "T4": 0.000164,
    "L4": 0.000222,
    "A10": 0.000306,
    "A10G": 0.000306,
    "L40S": 0.000542,
    "A100": 0.000583,
    "A100-40GB": 0.000583,
    "A100-80GB": 0.000694,
    "H100": 0.001097,
}
MODAL_CPU_CORE_USD_PER_SEC = 0.0000131
MODAL_MEMORY_GIB_USD_PER_SEC = 0.00000222


def compute_true_container_rate_usd_per_sec(
    gpu_spec: str = GPU_SPEC,
    cpu_cores: float = WORKER_CPU,
    memory_mib: int = WORKER_MEMORY_MIB,
) -> float:
    base_gpu = str(gpu_spec or "L4").split(":", 1)[0].strip().upper()
    gpu_rate = MODAL_GPU_RATES_USD_PER_SEC.get(base_gpu, MODAL_GPU_RATES_USD_PER_SEC["L4"])
    mem_gib = float(memory_mib) / 1024.0
    return round(
        gpu_rate
        + float(cpu_cores) * MODAL_CPU_CORE_USD_PER_SEC
        + mem_gib * MODAL_MEMORY_GIB_USD_PER_SEC,
        8,
    )


def build_compliance_metadata() -> Dict[str, Any]:
    return {
        "license": MODEL_LICENSE,
        "commercial_use_allowed": COMMERCIAL_USE_ALLOWED,
        "access_mode": DEFAULT_ACCESS_MODE,
        "upstream_repo": HF_MODEL_REPO,
    }


runtime_names = modal.Secret.from_dict({
    "RELAYMUX_APP_NAME": APP_NAME,
    "RELAYMUX_AUTH_SECRET_NAME": AUTH_SECRET_NAME,
    "RELAYMUX_SHARED_VOLUME": VOLUME_NAME,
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
    "VOXCPM2_GPU": GPU_SPEC,
    "VOXCPM2_OPTIMIZE": "true" if VOXCPM2_OPTIMIZE else "false",
}

cpu_image = (
    modal.Image.debian_slim(python_version="3.11")
    .apt_install("ffmpeg")
    .pip_install(
        "fastapi[standard]>=0.115.0",
        "httpx>=0.27.0",
    )
    .env(_RUNTIME_ENV)
)

cpu_download_image = (
    modal.Image.debian_slim(python_version="3.11")
    .pip_install(
        "huggingface_hub==0.36.0",
        "hf_transfer>=0.1.9",
    )
    .env(
        {
            "HF_HUB_ENABLE_HF_TRANSFER": "1",
            "HF_XET_HIGH_PERFORMANCE": "1",
            "HF_HOME": "/tmp/hf-download-cache",
            **_RUNTIME_ENV,
        }
    )
)

# Modal GPU Snapshot forbids expandable_segments:True and cudaMallocAsync.
_GPU_ENV: Dict[str, str] = {
    "HF_HUB_OFFLINE": "1",
    "TRANSFORMERS_OFFLINE": "1",
    "TOKENIZERS_PARALLELISM": "false",
    "HF_HOME": "/tmp/hf-cache",
    "HF_MODULES_CACHE": "/tmp/hf-modules",
    "PYTORCH_CUDA_ALLOC_CONF": "expandable_segments:False",
    **_RUNTIME_ENV,
}

gpu_image = (
    modal.Image.debian_slim(python_version="3.11")
    .apt_install("ffmpeg", "libsndfile1", "sox", "libsox-fmt-all")
    .pip_install(
        "torch==2.8.0",
        "torchaudio==2.8.0",
        index_url="https://download.pytorch.org/whl/cu128",
    )
    .pip_install(
        "voxcpm==2.0.3",
        "soundfile>=0.12.1",
        "numpy>=1.26.0,<2.3.0",
        "psutil>=5.9.0",
    )
    .run_commands(
        'python -c "import torch, voxcpm, soundfile; '
        "print('voxcpm2 smoke OK torch=' + torch.__version__)\""
    )
    .env(_GPU_ENV)
)
