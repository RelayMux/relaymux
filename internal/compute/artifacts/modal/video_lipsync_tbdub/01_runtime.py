"""
RelayMux Managed Serverless Worker: Commercial Visual Dubbing Lip-Sync (TaoLiveAIGC/TBDub V1.1)
- Architecture: Apache-2.0 Mask-Free Wan 2.2 DiT + MediaPipe Face Landmarker (100% commercial-safe dependencies)
- Modes: `student` (default, 2-step DMD2 distilled, ~7 FPS on L40S, ~$0.20/min) | `teacher` (30-step HQ close-up)
- Built-in Shot-Level MediaPipe Face Gate: runs TBDub ONLY on front/near-front talking shots; non-face B-roll / wide / extreme-profile shots pass through losslessly via `-c:v copy` (saves 60%+ GPU cost on multi-shot dramas)
- Audio Fidelity: preserves full-bandwidth 48kHz driving audio in the final remuxed MP4 (never downgrades to 16kHz)
Shared Volume: relaymux-shared-models (/models/video-lipsync-tbdub weights + /models/video-lipsync-{inputs,outputs})
"""

import base64
import gc
import hashlib
import json
import math
import os
from pathlib import Path
import re
import secrets
import shutil
import signal
import subprocess
import sys
import tempfile
import threading
import time
import urllib.request
from typing import Any, Callable, Dict, List, Optional, Tuple

import modal

APP_NAME = os.environ["RELAYMUX_APP_NAME"]
VOLUME_NAME = os.environ.get("RELAYMUX_SHARED_VOLUME", "relaymux-shared-models")
AUTH_SECRET_NAME = os.environ["RELAYMUX_AUTH_SECRET_NAME"]
GPU_SPEC = os.environ.get("TBDUB_GPU", os.environ.get("RELAYMUX_GPU", "L40S"))
WORKER_CPU = float(os.environ.get("RELAYMUX_WORKER_CPU", "4.0"))
WORKER_MEMORY_MIB = int(os.environ.get("RELAYMUX_WORKER_MEMORY_MIB", "32768"))
WORKER_TIMEOUT = min(1200, max(240, int(os.environ.get("RELAYMUX_WORKER_TIMEOUT", "900"))))
SCALEDOWN_WINDOW = int(os.environ.get("RELAYMUX_SCALEDOWN_WINDOW", "15"))
ENABLE_GPU_SNAPSHOT = os.environ.get("RELAYMUX_GPU_SNAPSHOT", "true").lower() == "true"
DOWNLOAD_TEACHER_WEIGHTS = os.environ.get("TBDUB_DOWNLOAD_TEACHER", "true").lower() == "true"
PROXY_AUTH = True
INFERENCE_HARD_TIMEOUT_SEC = min(900, max(120, int(os.environ.get("TBDUB_INFERENCE_TIMEOUT_SEC", "600"))))
HEARTBEAT_INTERVAL_SEC = 15.0

HF_TBDUB_REPO = "TaoLiveAIGC/TBDub"
HF_XDUB_REPO = "KlingTeam/X-Dub"
HF_HUBERT_REPO = "facebook/hubert-large-ll60k"
MEDIAPIPE_FACE_LANDMARKER_URL = (
    "https://storage.googleapis.com/mediapipe-models/face_landmarker/face_landmarker/float16/1/face_landmarker.task"
)
MEDIAPIPE_FACE_LANDMARKER_SHA256 = "64184e229b263107bc2b804c6625db1341ff2bb731874b0bcc2fe6544e0bc9ff"

WEIGHTS_ROOT = "/models"
WEIGHTS_DIR = "/models/video-lipsync-tbdub/checkpoints"
HUBERT_DIR = "/models/video-lipsync-tbdub/checkpoints/hubert-large-ll60k"
INPUTS_DIR = "/models/video-lipsync-inputs"
OUTPUTS_DIR = "/models/video-lipsync-outputs"
ALLOWED_VOLUME_INPUT_PREFIXES = (
    "volume://video-lipsync-inputs/",
    "volume://video-dub-inputs/",
    "volume://video-dub-outputs/",
)

PUBLIC_MODEL_ID = os.environ.get("RELAYMUX_PUBLIC_MODEL_ID", "video-lipsync-tbdub")
UPSTREAM_MODEL_NAME = "TaoLiveAIGC-TBDub-V1.1"
MODEL_LICENSE = "Apache-2.0"
COMMERCIAL_USE_ALLOWED = True
DEFAULT_ACCESS_MODE = "public"

MAX_INPUT_UPLOAD_BYTES = 200 * 1024 * 1024  # 200 MiB source MP4
MAX_INLINE_VIDEO_BYTES = 24 * 1024 * 1024
MAX_INLINE_AUDIO_BYTES = 24 * 1024 * 1024
MAX_VIDEO_DURATION_SEC = 300.0
JOB_ID_RE = re.compile(r"^[A-Za-z0-9_-]{1,128}$")

VALID_ACTIONS = frozenset({"lipsync"})
VALID_INFERENCE_MODES = frozenset({"student", "teacher"})

MODAL_GPU_RATES_USD_PER_SEC: Dict[str, float] = {
    "T4": 0.000164,
    "L4": 0.000222,
    "A10": 0.000306,
    "A10G": 0.000306,
    "L40S": 0.000542,
    "A100": 0.000583,
    "H100": 0.001097,
}
MODAL_CPU_CORE_USD_PER_SEC = 0.0000131
MODAL_MEMORY_GIB_USD_PER_SEC = 0.00000222


def compute_true_container_rate_usd_per_sec(
    gpu_spec: Optional[str] = GPU_SPEC,
    cpu_cores: float = WORKER_CPU,
    memory_mib: int = WORKER_MEMORY_MIB,
) -> float:
    gpu_rate = 0.0
    if gpu_spec:
        base_gpu = str(gpu_spec).split(":", 1)[0].strip().upper()
        gpu_rate = MODAL_GPU_RATES_USD_PER_SEC.get(base_gpu, MODAL_GPU_RATES_USD_PER_SEC["L40S"])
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
    "TBDUB_GPU": GPU_SPEC,
    "TBDUB_DOWNLOAD_TEACHER": "true" if DOWNLOAD_TEACHER_WEIGHTS else "false",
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
        "huggingface_hub>=0.30.0,<1.0.0",
        "hf_transfer>=0.1.9",
        "requests>=2.31.0",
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
    "TBDUB_CHECKPOINT_DIR": WEIGHTS_DIR,
    "PYTORCH_CUDA_ALLOC_CONF": "expandable_segments:False",
    **_RUNTIME_ENV,
}

# Validated Python 3.11 stack for TaoLiveAIGC/TBDub V1.1 (Apache-2.0 + MediaPipe).
gpu_image = (
    modal.Image.debian_slim(python_version="3.11")
    .apt_install(
        "ffmpeg",
        "git",
        "libgl1",
        "libglib2.0-0",
        "libegl1",
        "libgles2",
        "libsm6",
        "libxext6",
        "libxrender1",
    )
    .run_commands("git clone --depth 1 https://github.com/TaoLiveAIGC/TBDub.git /opt/tbdub")
    .pip_install(
        "torch==2.9.0",
        "torchvision==0.24.0",
        index_url="https://download.pytorch.org/whl/cu128",
    )
    .run_commands(
        "pip install --no-cache-dir -r /opt/tbdub/requirements.txt psutil && "
        'python -c "import torch, diffusers, mediapipe, cv2; '
        "print('tbdub gpu_image OK torch=' + torch.__version__ + ' mp=' + mediapipe.__version__)\""
    )
    .env(_GPU_ENV)
)
