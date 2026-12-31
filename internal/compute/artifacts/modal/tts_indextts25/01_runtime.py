"""
RelayMux Managed Serverless Worker: IndexTTS-2.5 Precision Dubbing & Slot-Locked Speech (Two-Tier Modal App)
Engine: IndexTeam/IndexTTS-2.5 (Bilibili free commercial under 1B RMB revenue & 100M MAU)
Shared Volume: relaymux-shared-models (/models/indextts25 weights + /models/indextts25-outputs)

Architecture (matching RelayMux `/v1/audio/speech` Managed Async Contract):
  1. Pure-CPU Weight Downloader (`download_weights`, gpu=None, cpu=4.0, memory=16384, timeout=900):
     - Downloads `IndexTeam/IndexTTS-2.5` plus all 4 auxiliary hf_cache models
       (`facebook/w2v-bert-2.0`, `amphion/MaskGCT`, `funasr/campplus`, `nvidia/bigvgan_v2_22khz_80band_256x`)
       into `/models/indextts25/IndexTTS-2.5/`, verifies weights via pure-Python struct, and commits Volume.
  2. Tier-1 CPU FastAPI Gateway (`web_app`, 1.0 CPU / 1024 MiB, min_containers=0, proxy auth):
     - Serves `GET /health` & `GET /v1/models` without waking GPU (`gpu_awakened=False`).
     - Accepts `POST /v1/audio/speech` with `reference_audio` (required speaker clone), optional
       `emo_audio` (direct cross-lingual video emotion transfer), `emo_vector`/`emo_alpha`,
       `duration_factor` (hard compression/expansion), `target_duration_ms` (closed-loop 2-pass slot lock),
       and explicit Chinese Pinyin tags (`<行|HANG2>`). Returns HTTP 202.
  3. Tier-2 GPU Worker (`IndexTTS25Worker`, L4 24GB, 4c/24G, GPU Snapshot enabled):
     - Pre-bakes WeTextProcessing OpenFst grammars inside the Docker image build (eliminating ~125s cold start).
     - Forces `protobuf>=4.25.0,<6.0.0` after `descript-audiotools==0.7.2` so Modal runtime stays healthy.
     - Runs strictly offline (`HF_HUB_OFFLINE=1`), `expandable_segments:False`, `SIGALRM` hard fuse.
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
GPU_SPEC = os.environ.get("INDEXTTS25_GPU", os.environ.get("RELAYMUX_GPU", "L4"))
WORKER_CPU = float(os.environ.get("RELAYMUX_WORKER_CPU", "4.0"))
WORKER_MEMORY_MIB = int(os.environ.get("RELAYMUX_WORKER_MEMORY_MIB", "24576"))
WORKER_TIMEOUT = min(480, max(120, int(os.environ.get("RELAYMUX_WORKER_TIMEOUT", "360"))))
SCALEDOWN_WINDOW = int(os.environ.get("RELAYMUX_SCALEDOWN_WINDOW", "15"))
ENABLE_GPU_SNAPSHOT = os.environ.get("RELAYMUX_GPU_SNAPSHOT", "true").lower() == "true"
PROXY_AUTH = True
INFERENCE_HARD_TIMEOUT_SEC = min(300, max(60, int(os.environ.get("INDEXTTS25_INFERENCE_TIMEOUT_SEC", "240"))))
HEARTBEAT_INTERVAL_SEC = 15.0

HF_MODEL_REPO = os.environ.get("INDEXTTS25_HF_REPO", "IndexTeam/IndexTTS-2.5")
HF_W2V_BERT_REPO = "facebook/w2v-bert-2.0"
HF_MASKGCT_REPO = "amphion/MaskGCT"
HF_CAMPPLUS_REPO = "funasr/campplus"
HF_BIGVGAN_REPO = "nvidia/bigvgan_v2_22khz_80band_256x"

WEIGHTS_ROOT = "/models"
WEIGHTS_DIR = "/models/indextts25"
MODEL_DIR = "/models/indextts25/IndexTTS-2.5"
HF_CACHE_DIR = "/models/indextts25/IndexTTS-2.5/hf_cache"
OUTPUTS_DIR = "/models/indextts25-outputs"

PUBLIC_MODEL_ID = os.environ.get("RELAYMUX_PUBLIC_MODEL_ID", "indextts25")
UPSTREAM_MODEL_NAME = "IndexTTS-2.5"
MODEL_LICENSE = "IndexTTS Commercial (free under 1B RMB revenue & 100M MAU)"
COMMERCIAL_USE_ALLOWED = True
DEFAULT_ACCESS_MODE = "public"

NATIVE_SAMPLE_RATE = 22050
MAX_INPUT_CHARS = 8000
MAX_REFERENCE_AUDIO_BYTES = 10 * 1024 * 1024
MAX_CHUNKS_PER_JOB = 100
SLOT_LOCK_TOLERANCE_MS = 250
SLOT_LOCK_MIN_FACTOR = 0.80
SLOT_LOCK_MAX_FACTOR = 1.45
JOB_ID_RE = re.compile(r"^[A-Za-z0-9_-]{1,128}$")

AUDIO_FORMAT_MIME: Dict[str, str] = {
    "mp3": "audio/mpeg",
    "wav": "audio/wav",
    "flac": "audio/flac",
}

VALID_LANGUAGES = frozenset({"AUTO", "ZH", "EN", "JA", "KO"})

REQUIRED_MODEL_FILES = (
    "config.yaml",
    "gpt.pth",
    "s2mel.pth",
    "hf_cache/w2v-bert-2.0/config.json",
    "hf_cache/semantic_codec_model.safetensors",
    "hf_cache/campplus_cn_common.bin",
    "hf_cache/bigvgan/config.json",
    "hf_cache/bigvgan/bigvgan_generator.pt",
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
    "INDEXTTS25_GPU": GPU_SPEC,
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
    "HF_HOME": HF_CACHE_DIR,
    "HF_MODULES_CACHE": "/tmp/hf-modules",
    "PYTORCH_CUDA_ALLOC_CONF": "expandable_segments:False",
    **_RUNTIME_ENV,
}

gpu_image = (
    modal.Image.debian_slim(python_version="3.11")
    .apt_install("ffmpeg", "libsndfile1", "sox", "libsox-fmt-all", "git", "libgl1", "libglib2.0-0")
    .pip_install(
        "torch==2.8.0",
        "torchaudio==2.8.0",
        index_url="https://download.pytorch.org/whl/cu128",
    )
    .pip_install(
        "transformers==4.52.1",
        "accelerate==1.8.1",
        "tokenizers==0.21.0",
        "safetensors==0.5.2",
        "huggingface-hub>=0.30,<1.0",
        "modelscope==1.27.0",
        "einops>=0.8.1",
        "omegaconf>=2.3.0",
        "sentencepiece>=0.2.1",
        "librosa==0.10.2.post1",
        "soundfile>=0.12.1",
        "scipy>=1.11.0",
        "numpy==2.2.6",
        "numba==0.63.0",
        "cn2an==0.5.22",
        "jieba==0.42.1",
        "g2p-en==2.1.0",
        "fugashi[unidic-lite]",
        "WeTextProcessing",
        "descript-audiotools==0.7.2",
        "ffmpeg-python==0.2.0",
        "json5==0.10.0",
        "matplotlib==3.10.0",
        "munch==4.0.0",
        "opencv-python-headless==4.10.0.84",
        "pandas==2.3.2",
        "textstat>=0.7.10",
        "tqdm>=4.67.1",
        "requests>=2.28",
        "psutil>=5.9.0",
    )
    .pip_install("openai-whisper>=20231117")
    # descript-audiotools==0.7.2 downgrades protobuf<3.20, which breaks Modal's modal_proto runtime; force restore!
    .pip_install("protobuf>=4.25.0,<6.0.0")
    .run_commands(
        "git clone --depth 1 https://github.com/index-tts/index-tts.git /opt/index-tts",
        "pip install --no-deps -e /opt/index-tts",
        "python -c \"import nltk; nltk.download('averaged_perceptron_tagger_eng'); nltk.download('cmudict'); nltk.download('averaged_perceptron_tagger')\"",
        # Pre-bake WeTextProcessing OpenFst grammars inside the Docker image layer to eliminate ~125s cold start!
        "python -c \"from indextts.utils.front import TextNormalizer; tn = TextNormalizer(); tn.load(); print('WeTextProcessing OpenFst pre-baked OK')\"",
        'python -c "from google.protobuf.internal import builder; from indextts.infer_v2_5 import IndexTTS2; '
        "print('protobuf+indextts25 smoke OK')\"",
    )
    .env(_GPU_ENV)
)
