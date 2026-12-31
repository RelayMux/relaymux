"""
RelayMux Managed Serverless Worker: Video Dubbing Media Pipeline (L4 Prep + Pure-CPU Lossless Mix)
- GPU (`prep_image`, L4): `DubPrepWorker` (BS-RoFormer + htdemucs fallback + faster-whisper-large-v3-turbo + FunASR Cam++ diarization)
- Pure-CPU (`cpu_image`, gpu=None): Tier-1 FastAPI gateway + Sidechain-Ducking Mixer & Lossless `-c:v copy` MP4 Remuxer (zero GPU billing, 100% original video sharpness!)
Shared Volume: relaymux-shared-models (/models/video-dub-media weights + /models/video-dub-{inputs,work,outputs})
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
GPU_SPEC = os.environ.get("VIDEO_DUB_GPU", os.environ.get("RELAYMUX_GPU", "L4"))
WORKER_CPU = float(os.environ.get("RELAYMUX_WORKER_CPU", "4.0"))
WORKER_MEMORY_MIB = int(os.environ.get("RELAYMUX_WORKER_MEMORY_MIB", "24576"))
WORKER_TIMEOUT = min(900, max(180, int(os.environ.get("RELAYMUX_WORKER_TIMEOUT", "600"))))
SCALEDOWN_WINDOW = int(os.environ.get("RELAYMUX_SCALEDOWN_WINDOW", "15"))
ENABLE_GPU_SNAPSHOT = os.environ.get("RELAYMUX_GPU_SNAPSHOT", "true").lower() == "true"
PROXY_AUTH = True
INFERENCE_HARD_TIMEOUT_SEC = min(480, max(90, int(os.environ.get("VIDEO_DUB_PREP_TIMEOUT_SEC", "360"))))
HEARTBEAT_INTERVAL_SEC = 15.0

HF_WHISPER_REPO = "mobiuslabsgmbh/faster-whisper-large-v3-turbo"
HF_CAMPPLUS_REPO = "funasr/campplus"
BS_ROFORMER_CKPT = "model_bs_roformer_ep_317_sdr_12.9755.ckpt"
BS_ROFORMER_YAML = "model_bs_roformer_ep_317_sdr_12.9755.yaml"
BS_ROFORMER_CKPT_URL = f"https://github.com/TRvlvr/model_repo/releases/download/all_public_uvr_models/{BS_ROFORMER_CKPT}"
BS_ROFORMER_YAML_URL = f"https://raw.githubusercontent.com/TRvlvr/application_data/main/mdx_model_data/mdx_c_configs/{BS_ROFORMER_YAML}"

WEIGHTS_ROOT = "/models"
WEIGHTS_DIR = "/models/video-dub-media"
WHISPER_DIR = "/models/video-dub-media/faster-whisper-large-v3-turbo"
BS_ROFORMER_DIR = "/models/video-dub-media/bs_roformer"
CAMPPLUS_DIR = "/models/video-dub-media/campplus"
TORCH_CACHE_DIR = "/models/video-dub-media/torch_cache"
INPUTS_DIR = "/models/video-dub-inputs"
WORK_DIR = "/models/video-dub-work"
OUTPUTS_DIR = "/models/video-dub-outputs"

PUBLIC_MODEL_ID = os.environ.get("RELAYMUX_PUBLIC_MODEL_ID", "video-dub-media")
UPSTREAM_MODEL_NAME = "RelayMux-VideoDub-Media"
MODEL_LICENSE = "Apache-2.0 / MIT"
COMMERCIAL_USE_ALLOWED = True
DEFAULT_ACCESS_MODE = "public"

MAX_INPUT_UPLOAD_BYTES = 200 * 1024 * 1024  # 200 MiB source MP4
MAX_INLINE_VIDEO_BYTES = 24 * 1024 * 1024
MAX_VIDEO_DURATION_SEC = 900.0  # 15 minutes per clip
MAX_SPEAKERS_LIMIT = 12
JOB_ID_RE = re.compile(r"^[A-Za-z0-9_-]{1,128}$")
ASSET_NAME_RE = re.compile(r"^[A-Za-z0-9_.-]{1,128}$")

VALID_ACTIONS = frozenset({"prep", "mix"})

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
    "VIDEO_DUB_GPU": GPU_SPEC,
}

# CPU gateway + pure-CPU Sidechain-Ducking Mixer & MP4 Remuxer (zero GPU cost for mixing!).
cpu_image = (
    modal.Image.debian_slim(python_version="3.11")
    .apt_install("ffmpeg", "libsndfile1")
    .pip_install(
        "fastapi[standard]>=0.115.0",
        "httpx>=0.27.0",
        "numpy>=1.26.0,<2.3.0",
        "soundfile>=0.12.1",
    )
    .env(_RUNTIME_ENV)
)

cpu_download_image = (
    modal.Image.debian_slim(python_version="3.11")
    .pip_install(
        "huggingface_hub==0.36.0",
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
    "TORCH_HOME": TORCH_CACHE_DIR,
    "PYTORCH_CUDA_ALLOC_CONF": "expandable_segments:False",
    **_RUNTIME_ENV,
}

# Dedicated L4 Prep Image (BS-RoFormer + htdemucs + faster-whisper-large-v3-turbo + FunASR Cam++).
prep_image = (
    modal.Image.debian_slim(python_version="3.11")
    .apt_install("ffmpeg", "libsndfile1", "sox", "libsox-fmt-all")
    .pip_install(
        "torch==2.8.0",
        "torchaudio==2.8.0",
        index_url="https://download.pytorch.org/whl/cu128",
    )
    .pip_install(
        "faster-whisper==1.2.1",
        "demucs==4.1.0",
        "audio-separator[gpu]>=0.30.0",
        "modelscope>=1.20.0",
        "soundfile>=0.12.1",
        "scipy>=1.11.0",
        "numpy>=1.26.0,<2.3.0",
        "psutil>=5.9.0",
    )
    .run_commands(
        'python -c "import torch, faster_whisper, demucs, soundfile; '
        "print('video_dub prep_image OK torch=' + torch.__version__)\""
    )
    .env(_GPU_ENV)
)
