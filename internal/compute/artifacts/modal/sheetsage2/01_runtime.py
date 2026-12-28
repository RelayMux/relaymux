"""
RelayMux Managed Serverless Worker: SheetSage2 Music Transcription (Two-Tier Modal App)
Engine: m-a-p/SheetSage2 (~57M) + pinned m-a-p/MERT-v2-FullSong (~632M)
Shared Volume: relaymux-shared-models (/models/sheetsage2 weights + /models/sheetsage2-{inputs,outputs})

Architecture (matching RelayMux `/v1/audio/music/transcriptions` Contract):
  1. Pure-CPU Weight Downloader (`download_weights`, gpu=None, cpu=4.0, memory=16384, timeout=300):
     - Pre-populates `m-a-p/SheetSage2` + pinned `m-a-p/MERT-v2-FullSong` into `/models/sheetsage2/`
       (reusing the exact shared Volume layout used by YuE2 with zero duplicate downloads).
     - Verifies MERT-v2-FullSong SHA-256 on CPU and commits the Volume.
  2. Tier-1 CPU FastAPI Gateway (`web_app`, 1.0 CPU / 2048 MiB, min_containers=0, proxy auth):
     - Serves `GET /health` & `GET /v1/models` without waking GPU (`gpu_awakened=False`).
     - Streams `POST /v1/audio/music/transcriptions` multipart upload (<= 128 MiB) to
       `/models/sheetsage2-inputs/<job_id>.<ext>`, validates magic bytes & `output_formats`,
       commits Volume, spawns `SheetSage2Worker`, and returns HTTP 202 immediately.
     - Serves status (`GET /{job_id}`), typed output downloads (`GET /{job_id}/outputs/{kind}`),
       and cancellation (`POST /{job_id}/cancel`, `DELETE /{job_id}`).
  3. Tier-2 GPU Worker (`SheetSage2Worker`, L4 24GB, 4c/16G, GPU Snapshot enabled):
     - `enable_memory_snapshot=True`, `experimental_options={"enable_gpu_snapshot": True}`,
       `scaledown_window=15`, `min_containers=0`, `timeout=360`, `SIGALRM=240`, `HF_HUB_OFFLINE=1`.
     - Loads BF16 + SDPA model strictly offline inside `@modal.enter(snap=ENABLE_GPU_SNAPSHOT)`.
     - Decodes exact PCM duration_ms via ffmpeg (preserving leading/trailing silence, first sample = 0),
       runs full transcription (`melody_only=False`, `max_seconds=300`), performs fault-isolated
       per-format parsing/export, and unconditionally deletes the staged input file in `finally`.
"""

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
from typing import Any, Callable, Dict, List, Optional, Tuple, Union

import modal

APP_NAME = os.environ["RELAYMUX_APP_NAME"]
VOLUME_NAME = os.environ.get("RELAYMUX_SHARED_VOLUME", "relaymux-shared-models")
AUTH_SECRET_NAME = os.environ["RELAYMUX_AUTH_SECRET_NAME"]
GPU_SPEC = os.environ.get("SHEETSAGE2_GPU", os.environ.get("RELAYMUX_GPU", "L4"))
WORKER_CPU = float(os.environ.get("RELAYMUX_WORKER_CPU", "4.0"))
WORKER_MEMORY_MIB = int(os.environ.get("RELAYMUX_WORKER_MEMORY_MIB", "16384"))
WORKER_TIMEOUT = min(360, max(120, int(os.environ.get("RELAYMUX_WORKER_TIMEOUT", "360"))))
SCALEDOWN_WINDOW = int(os.environ.get("RELAYMUX_SCALEDOWN_WINDOW", "15"))
ENABLE_GPU_SNAPSHOT = os.environ.get("RELAYMUX_GPU_SNAPSHOT", "true").lower() == "true"
PROXY_AUTH = True
INFERENCE_HARD_TIMEOUT_SEC = min(240, max(60, int(os.environ.get("SHEETSAGE2_INFERENCE_TIMEOUT_SEC", "240"))))
HEARTBEAT_INTERVAL_SEC = 15.0

HF_SHEETSAGE2_REPO = "m-a-p/SheetSage2"
HF_MERT2_REPO = "m-a-p/MERT-v2-FullSong"
PINNED_MERT2_REVISION = "d8ba1c745e733b3908ce6ad16ebeb17ac7600a42"
PINNED_MERT2_SHA256 = "e6dd2ab187d6dd62b6521cd7d8f932e237acf0c5757745a7232082e28391350d"

WEIGHTS_ROOT = "/models"
WEIGHTS_DIR = "/models/sheetsage2"
SHEETSAGE2_WEIGHTS_DIR = "/models/sheetsage2/SheetSage2"
MERT2_WEIGHTS_DIR = "/models/sheetsage2/MERT-v2-FullSong"
INPUTS_DIR = "/models/sheetsage2-inputs"
OUTPUTS_DIR = "/models/sheetsage2-outputs"

PUBLIC_MODEL_ID = os.environ.get("RELAYMUX_PUBLIC_MODEL_ID", "sheetsage2")
MODEL_REVISION = os.environ.get("SHEETSAGE2_MODEL_REVISION", "sheetsage2-mertv2-v1")
MODEL_LICENSE = "SheetSage2 Commercial / Authorized Deployment"
COMMERCIAL_USE_ALLOWED = True
DEFAULT_ACCESS_MODE = "public"

MAX_UPLOAD_BYTES = 134217728  # 128 MiB
MIN_DURATION_MS = 2000
MAX_DURATION_MS = 300000
MAX_DURATION_SEC = 300.0

KNOWN_OUTPUT_FORMATS = (
    "beats",
    "melody",
    "chords",
    "key",
    "structure",
    "abc",
    "midi",
    "events",
)
ANALYSIS_OUTPUT_FORMATS = ("beats", "melody", "chords", "key", "structure")
OUTPUT_FILE_SPECS: Dict[str, Tuple[str, str]] = {
    "analysis": ("analysis.json", "application/json"),
    "abc": ("score.abc", "text/plain; charset=utf-8"),
    "midi": ("transcription.mid", "audio/midi"),
    "events": ("events.json", "application/json"),
}
JOB_ID_RE = re.compile(r"^[A-Za-z0-9_-]{1,128}$")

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
    "RELAYMUX_PUBLIC_MODEL_ID": PUBLIC_MODEL_ID,
    "RELAYMUX_WORKER_CPU": str(WORKER_CPU),
    "RELAYMUX_WORKER_MEMORY_MIB": str(WORKER_MEMORY_MIB),
    "RELAYMUX_SCALEDOWN_WINDOW": str(SCALEDOWN_WINDOW),
    "RELAYMUX_PROXY_AUTH": "true" if PROXY_AUTH else "false",
    "RELAYMUX_GPU_SNAPSHOT": "true" if ENABLE_GPU_SNAPSHOT else "false",
    "SHEETSAGE2_GPU": GPU_SPEC,
}

cpu_image = (
    modal.Image.debian_slim(python_version="3.11")
    .apt_install("ffmpeg")
    .pip_install(
        "fastapi[standard]>=0.115.0",
        "python-multipart>=0.0.12",
        "httpx>=0.27.0",
    )
    .env(_RUNTIME_ENV)
)

cpu_download_image = (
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
    "PYTORCH_CUDA_ALLOC_CONF": "expandable_segments:False" if ENABLE_GPU_SNAPSHOT else "expandable_segments:True",
    **_RUNTIME_ENV,
}

gpu_image = (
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
    .env(_GPU_ENV)
)


def _sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(8 << 20), b""):
            digest.update(chunk)
    return digest.hexdigest()


def assert_real_module(mod: Any, name: str) -> str:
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


def assert_weights_prepopulated(
    weights_dir: Union[Path, str] = WEIGHTS_DIR,
    *,
    verify_mert_sha256: bool = False,
) -> Dict[str, str]:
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
            "Run pure-CPU `download_weights` first."
        )
    cfg = json.loads((ss_dir / "config.json").read_text(encoding="utf-8"))
    expected_sha = str(cfg.get("base_model_sha256") or PINNED_MERT2_SHA256).strip()
    if verify_mert_sha256 and expected_sha:
        actual_sha = _sha256_file(mert_dir / "model.safetensors")
        if actual_sha != expected_sha:
            raise RuntimeError(
                f"MERT-v2-FullSong SHA-256 mismatch: expected {expected_sha}, got {actual_sha}"
            )
    return {
        "sheetsage2_dir": str(ss_dir),
        "mert2_dir": str(mert_dir),
        "base_model_revision": str(cfg.get("base_model_revision") or PINNED_MERT2_REVISION),
        "base_model_sha256": expected_sha,
    }


def _get_cuda_vram_mib() -> Tuple[float, float]:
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


def _get_host_rss_gib() -> float:
    try:
        import psutil

        return psutil.Process(os.getpid()).memory_info().rss / (1024.0 ** 3)
    except Exception:
        return 0.0


class _InferenceWatchdog:
    """Enforces single-inference SIGALRM hard fuse (240s) and prints 15s VRAM/RSS heartbeats."""

    def __init__(
        self,
        *,
        job_label: str,
        stage_getter: Callable[[], str],
        timeout_sec: int = INFERENCE_HARD_TIMEOUT_SEC,
        heartbeat_sec: float = HEARTBEAT_INTERVAL_SEC,
    ) -> None:
        self.job_label = job_label
        self.stage_getter = stage_getter
        self.timeout_sec = int(timeout_sec)
        self.heartbeat_sec = float(heartbeat_sec)
        self._stop_event = threading.Event()
        self._thread: Optional[threading.Thread] = None
        self._t0 = 0.0
        self._prev_handler = None
        self._alarm_armed = False

    def _on_alarm(self, _signum: int, _frame: Any) -> None:
        elapsed = time.perf_counter() - self._t0
        raise TimeoutError(
            f"SheetSage2 hard fuse triggered after {elapsed:.1f}s "
            f"(limit={self.timeout_sec}s, stage={self.stage_getter()})"
        )

    def _heartbeat_loop(self) -> None:
        while not self._stop_event.wait(self.heartbeat_sec):
            elapsed = time.perf_counter() - self._t0
            vram_alloc, vram_res = _get_cuda_vram_mib()
            rss_gib = _get_host_rss_gib()
            print(
                f"[sheetsage2][heartbeat] job={self.job_label} stage={self.stage_getter()} "
                f"elapsed={elapsed:.1f}s vram_alloc={vram_alloc:.0f}MiB "
                f"vram_res={vram_res:.0f}MiB host_rss={rss_gib:.2f}GiB",
                flush=True,
            )

    def __enter__(self) -> "_InferenceWatchdog":
        self._t0 = time.perf_counter()
        if hasattr(signal, "SIGALRM") and threading.current_thread() is threading.main_thread():
            self._prev_handler = signal.signal(signal.SIGALRM, self._on_alarm)
            signal.alarm(self.timeout_sec)
            self._alarm_armed = True
        self._thread = threading.Thread(target=self._heartbeat_loop, daemon=True)
        self._thread.start()
        return self

    def __exit__(self, _exc_type: Any, _exc: Any, _tb: Any) -> None:
        self._stop_event.set()
        if self._alarm_armed:
            signal.alarm(0)
            if self._prev_handler is not None:
                signal.signal(signal.SIGALRM, self._prev_handler)
            self._alarm_armed = False
        if self._thread is not None:
            self._thread.join(timeout=1.0)


@app.function(
    image=cpu_download_image,
    gpu=None,
    secrets=[auth_secret],
    cpu=4.0,
    memory=16384,
    volumes={WEIGHTS_ROOT: weights_vol},
    timeout=300,
    scaledown_window=SCALEDOWN_WINDOW,
    min_containers=0,
)
def download_weights() -> Dict[str, Any]:
    """Pure-CPU downloader populating SheetSage2 + pinned MERT-v2-FullSong in /models/sheetsage2/."""
    from huggingface_hub import snapshot_download

    t0 = time.perf_counter()
    weights_vol.reload()
    root = Path(WEIGHTS_DIR)
    ss_dir = Path(SHEETSAGE2_WEIGHTS_DIR)
    mert_dir = Path(MERT2_WEIGHTS_DIR)
    ss_dir.mkdir(parents=True, exist_ok=True)
    mert_dir.mkdir(parents=True, exist_ok=True)
    Path(INPUTS_DIR).mkdir(parents=True, exist_ok=True)
    Path(OUTPUTS_DIR).mkdir(parents=True, exist_ok=True)

    try:
        verified = assert_weights_prepopulated(root, verify_mert_sha256=True)
        print("[sheetsage2][download] Pre-populated weights verified (SHA-256 OK); skipping download", flush=True)
        return {
            "weights_dir": str(root),
            "elapsed_s": round(time.perf_counter() - t0, 2),
            "cached": True,
            "verified": verified,
            "commercial_use_allowed": COMMERCIAL_USE_ALLOWED,
        }
    except RuntimeError:
        pass

    snapshot_download(
        repo_id=HF_SHEETSAGE2_REPO,
        local_dir=str(ss_dir),
        ignore_patterns=list(SHEETSAGE2_IGNORE_PATTERNS),
    )
    cfg = json.loads((ss_dir / "config.json").read_text(encoding="utf-8"))
    base_repo = str(cfg.get("base_model_name_or_path") or HF_MERT2_REPO).strip()
    base_rev = str(cfg.get("base_model_revision") or PINNED_MERT2_REVISION).strip()

    snapshot_download(
        repo_id=base_repo,
        revision=base_rev,
        local_dir=str(mert_dir),
        ignore_patterns=["assets/*", "*.md", ".gitattributes"],
    )
    verified = assert_weights_prepopulated(root, verify_mert_sha256=True)
    weights_vol.commit()
    return {
        "weights_dir": str(root),
        "elapsed_s": round(time.perf_counter() - t0, 2),
        "verified": verified,
        "commercial_use_allowed": COMMERCIAL_USE_ALLOWED,
    }
