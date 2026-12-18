"""
RelayMux Managed Serverless Worker: FlashVSR+ Temporal-Consistent AI Video Upscaler (Two-Tier Modal App)
Engine: OpenImagingLab/FlashVSR_Plus (Apache-2.0) — 1-step diffusion + Triton Block-Sparse Attention + TCDecoder
Shared Volume: relaymux-shared-models (/models/flashvsr_plus weights + /models/flashvsr-video-outputs)

Architecture (strictly matching RelayMux Hub Async Video Serverless Contract):
  1. Tier-1 CPU FastAPI Gateway (web_app, 1.0 CPU / 1024 MiB):
     - Serves GET /health and GET /v1/models with gpu_awakened=False (zero GPU wake).
     - Supports Modal Edge Proxy Auth (RELAYMUX_PROXY_AUTH=true) and Bearer token auth.
     - Accepts POST /v1/videos (and alias POST /v1/videos/upscale), validates input URL/data URI
       with SSRF guard, stages large inline payloads to shared Volume, spawns
       FlashVSRVideoWorker().upscale_video.spawn(job_id, spec), and returns HTTP 202 immediately.
     - Serves GET /v1/videos/{job_id}, GET /v1/videos/{job_id}/content (HTTP Range FileResponse),
       POST /v1/videos/{job_id}/cancel, and DELETE /v1/videos/{job_id} on CPU (zero GPU wake).
  2. Tier-2 GPU Worker (FlashVSRVideoWorker, default L40S 48GB 4c/32G + GPU Snapshot):
     - Default mode: `turbo` (Hybrid Sparse Attention + TCDecoder, optional `base` pro mode).
     - Fail-fast real kernel check: requires native `triton_block_sparse` (rejects fake stubs or silent SDPA downgrade).
     - O(1) bounded-RAM streaming pipeline (`decode_every=16`, BF16 chunks, GPU wavelet color transfer,
       reflect-pad-to-128 & exact crop-back for zero aspect distortion) piped directly to h264_nvenc CQ 18
       with lossless AAC passthrough (`-c:a copy`) and `+faststart`.

"""


import base64
from collections import deque
import gc
import hmac
import ipaddress
import json
import math
import mimetypes
import os
from pathlib import Path
import re
import secrets
import shutil
import socket
import subprocess
import sys
import threading
import time
from typing import Any, Callable, Dict, Iterator, List, Optional, Tuple
import urllib.error
import urllib.parse
import urllib.request

import modal

APP_NAME = os.environ["RELAYMUX_APP_NAME"]
VOLUME_NAME = os.environ.get("RELAYMUX_SHARED_VOLUME", "relaymux-shared-models")
AUTH_SECRET_NAME = os.environ["RELAYMUX_AUTH_SECRET_NAME"]
GPU_SPEC = os.environ.get("FLASHVSR_VIDEO_GPU", os.environ.get("RELAYMUX_GPU", "L40S"))
WORKER_CPU = float(os.environ.get("RELAYMUX_WORKER_CPU", "4.0"))
WORKER_MEMORY_MIB = int(os.environ.get("RELAYMUX_WORKER_MEMORY_MIB", "32768"))
SCALEDOWN_WINDOW = int(os.environ.get("RELAYMUX_SCALEDOWN_WINDOW", "20"))
ENABLE_GPU_SNAPSHOT = os.environ.get("RELAYMUX_GPU_SNAPSHOT", "true").lower() == "true"
PROXY_AUTH = True
ALLOW_SDPA_FALLBACK = os.environ.get("RELAYMUX_ALLOW_SDPA_FALLBACK", "false").lower() == "true"

FLASHVSR_REPO = "https://github.com/OpenImagingLab/FlashVSR_Plus.git"
FLASHVSR_GIT_COMMIT = "b515ffc6dba57fdc9ad84c66cadd87d05f27590a"
FLASHVSR_CODE_DIR = "/opt/flashvsr_plus"
_CLONE_FLASHVSR_CMD = (
    f"rm -rf {FLASHVSR_CODE_DIR} && git init {FLASHVSR_CODE_DIR} "
    f"&& git -C {FLASHVSR_CODE_DIR} remote add origin {FLASHVSR_REPO} "
    f"&& git -C {FLASHVSR_CODE_DIR} fetch --depth 1 origin {FLASHVSR_GIT_COMMIT} "
    f"&& git -C {FLASHVSR_CODE_DIR} checkout FETCH_HEAD"
)
WEIGHTS_ROOT = "/models"
WEIGHTS_DIR = "/models/flashvsr_plus"
INPUTS_DIR = "/models/flashvsr-video-inputs"
OUTPUTS_DIR = "/models/flashvsr-video-outputs"
ALLOWED_VOLUME_INPUT_ROOTS = ("minimax-h3-outputs", "flashvsr-video-inputs")

PUBLIC_MODEL_ID = "flashvsr-video"
MAX_INPUT_BYTES = 100 * 1024 * 1024
INPUT_UPLOAD_TTL_SEC = 7200
INPUT_TMP_TTL_SEC = 900
INPUT_SWEEP_INTERVAL_SEC = 600
INLINE_SPEC_STAGE_THRESHOLD = 512 * 1024
MAX_DURATION_SEC = 65.0
MAX_FRAMES_HARD = 2000
MAX_OUTPUT_LONG_EDGE = 2560

_LAST_INPUT_SWEEP_TS = 0.0

L40S_COST_PER_SEC_USD = 0.000553
MODAL_CPU_CORE_COST_PER_SEC_USD = 0.0000131
MODAL_MEMORY_GIB_COST_PER_SEC_USD = 0.00000222

MODE_ALIASES: Dict[str, str] = {
    "turbo": "turbo",
    "standard": "turbo",
    "fast": "turbo",
    "default": "turbo",
    "base": "base",
    "pro": "base",
    "quality": "base",
    "sharp": "base",
}
DEFAULT_MODE = MODE_ALIASES.get(
    os.environ.get("FLASHVSR_DEFAULT_MODE", "turbo").strip().lower(),
    "turbo",
)
VALID_COLOR_CORRECTIONS = {"wavelet", "none"}
DEFAULT_DECODE_EVERY = 16

FLASHVSR_HF_REPO = os.environ.get("RELAYMUX_FLASHVSR_HF_REPO", "ruchangyao/FlashVSR_plus").strip() or "ruchangyao/FlashVSR_plus"

HF_WEIGHT_FILES: Dict[str, Tuple[str, str]] = {
    "turbo/dit.safetensors": (FLASHVSR_HF_REPO, "turbo/dit.safetensors"),
    "turbo/lq_proj_in.safetensors": (FLASHVSR_HF_REPO, "turbo/lq_proj_in.safetensors"),
    "base/dit.safetensors": (FLASHVSR_HF_REPO, "base/dit.safetensors"),
    "base/lq_proj_in.safetensors": (FLASHVSR_HF_REPO, "base/lq_proj_in.safetensors"),
    "TCDecoder.ckpt": (FLASHVSR_HF_REPO, "TCDecoder.ckpt"),
}

JOB_ID_RE = re.compile(r"^[A-Za-z0-9_-]{1,128}$")
DATA_URI_RE = re.compile(r"^data:([a-zA-Z0-9.+/-]+);base64,(.+)$", re.DOTALL)

EXT_BY_MIME = {
    "video/mp4": ".mp4",
    "video/quicktime": ".mov",
    "video/webm": ".webm",
    "video/x-matroska": ".mkv",
}

# App modules are imported again in remote containers, outside the deploy CLI environment.
runtime_names = modal.Secret.from_dict({
    "RELAYMUX_APP_NAME": APP_NAME,
    "RELAYMUX_AUTH_SECRET_NAME": AUTH_SECRET_NAME,
})
app = modal.App(APP_NAME, secrets=[runtime_names])
weights_vol = modal.Volume.from_name(VOLUME_NAME, create_if_missing=True)
auth_secret = modal.Secret.from_name(AUTH_SECRET_NAME)
jobs_dict = modal.Dict.from_name(f"{APP_NAME}-jobs", create_if_missing=True)

cpu_image = modal.Image.debian_slim(python_version="3.11").pip_install(
    "fastapi[standard]>=0.115.0",
    "httpx>=0.27.0",
)

# torch==2.7.1+cu128 satisfies FlashVSR_Plus (<2.8) and natively supports Ada SM89 (L40S) & Blackwell SM120.
# Avoid expandable_segments:True when GPU Snapshot is enabled because cuCheckpoint cannot snapshot virtual-memory segments.
_GPU_ENV: Dict[str, str] = {
    "HF_HUB_ENABLE_HF_TRANSFER": "1",
    "HF_XET_HIGH_PERFORMANCE": "1",
    "HF_HOME": "/models/hf-cache",
}
if ENABLE_GPU_SNAPSHOT:
    _GPU_ENV["PYTORCH_CUDA_ALLOC_CONF"] = "backend:cudaMallocAsync"
else:
    _GPU_ENV["PYTORCH_CUDA_ALLOC_CONF"] = "expandable_segments:True"

gpu_image = (
    modal.Image.debian_slim(python_version="3.11")
    .apt_install("git", "ffmpeg", "libgl1", "libglib2.0-0", "fonts-dejavu-core")
    .pip_install(
        "torch==2.7.1",
        "torchvision==0.22.1",
        index_url="https://download.pytorch.org/whl/cu128",
    )
    .pip_install(
        "einops>=0.8",
        "imageio>=2.37",
        "imageio-ffmpeg>=0.6",
        "numpy>=2.0",
        "opencv-python-headless>=4.10",
        "Pillow>=10.0",
        "safetensors>=0.5",
        "tqdm>=4.66",
        "huggingface_hub>=0.28",
        "hf_transfer>=0.1.9",
        "psutil>=6.0.0",
    )
    .run_commands(
        _CLONE_FLASHVSR_CMD,
        f"pip install --no-deps -e {FLASHVSR_CODE_DIR}",
        f"pip install --no-build-isolation --no-deps -e {FLASHVSR_CODE_DIR}/operators/flashvsr_attn",
    )
    .env(_GPU_ENV)
)


# ---------------------------------------------------------------------------
# Parameter Normalization & Validation Helpers
# ---------------------------------------------------------------------------


def _sanitize_error_message(msg: str) -> str:
    txt = str(msg or "Video upscale failed").strip()
    txt = re.sub(r"https?://[^\s'\"<>]+", "[url]", txt)
    txt = re.sub(r"/(?:models|tmp|opt|root)/[^\s'\"<>]+", "[path]", txt)
    return txt[:600]


def resolve_target_resolution(raw_res: Any, raw_target: Any = None) -> Tuple[int, int, str]:
    """Map resolution string -> (target_short_edge, max_long_edge, canonical_label)."""
    cand = str(raw_target or raw_res or "2k").strip().lower()
    if cand in ("1080p", "1080", "fhd", "1920x1080", "1080x1920"):
        return 1080, 1920, "1080p"
    if cand in ("1440p", "1440", "2k", "qhd", "2560x1440", "1440x2560"):
        return 1440, MAX_OUTPUT_LONG_EDGE, "2k"
    if cand in ("720p", "720", "hd", "1280x720", "720x1280"):
        return 720, 1280, "720p"
    raise ValueError(f"Unsupported target resolution '{cand}'; expected '1080p' or '2k' ('1440p')")


def resolve_flashvsr_mode(quality: Any = None, variant: Any = None) -> str:
    """Resolve quality tier or variant alias -> canonical FlashVSR+ mode ('turbo' or 'base')."""
    for raw in (variant, quality):
        txt = str(raw or "").strip().lower()
        if txt in MODE_ALIASES:
            return MODE_ALIASES[txt]
    return DEFAULT_MODE


def normalize_color_correction(raw: Any, default_val: str = "wavelet") -> str:
    txt = str(raw or default_val).strip().lower()
    if txt in ("lab", "wavelet_adaptive", "true", "1", "on"):
        return "wavelet"
    if txt in ("none", "false", "0", "off"):
        return "none"
    return txt if txt in VALID_COLOR_CORRECTIONS else default_val


def snap_decode_every(raw: Any, default_val: int = DEFAULT_DECODE_EVERY) -> int:
    """Clamp streaming segment length (in latents) to a valid multiple of 4 in [8, 32]."""
    try:
        val = int(round(float(raw)))
    except Exception:
        return default_val
    val = max(8, min(32, val))
    return max(8, (val // 4) * 4)


def compute_even_target_dims(src_w: int, src_h: int, target_short: int, max_long: int) -> Tuple[int, int]:
    """Compute aspect-preserving even (W, H) given short-edge target and long-edge hard cap."""
    src_w = max(2, int(src_w))
    src_h = max(2, int(src_h))
    short_src = min(src_w, src_h)
    long_src = max(src_w, src_h)
    scale = float(target_short) / float(short_src)
    if long_src * scale > float(max_long):
        scale = float(max_long) / float(long_src)
    out_w = max(2, int(round((src_w * scale) / 2.0)) * 2)
    out_h = max(2, int(round((src_h * scale) / 2.0)) * 2)
    return out_w, out_h


def ceil_multiple(val: int, multiple: int = 128) -> int:
    return int(math.ceil(max(1, int(val)) / float(multiple))) * multiple


def resolve_attention_kernel(
    *,
    triton_block_sparse: bool,
    block_sparse: bool = False,
    attn_module: Any = None,
    allow_sdpa_fallback: bool = ALLOW_SDPA_FALLBACK,
) -> str:
    """Enforce real Triton/CUDA sparse-attention kernel; reject fake stubs & silent SDPA downgrade."""
    if attn_module is not None:
        mod_file = getattr(attn_module, "__file__", None)
        mod_path = getattr(attn_module, "__path__", None)
        if not mod_file and not mod_path:
            raise RuntimeError(
                "Detected fake/stub flashvsr_attn module (missing __file__/__path__); refusing silent SDPA fallback"
            )
    if triton_block_sparse:
        return "triton_block_sparse"
    if block_sparse:
        return "block_sparse"
    if allow_sdpa_fallback:
        return "sdpa"
    raise RuntimeError(
        "Required FlashVSR+ native sparse attention kernel (triton_block_sparse) is unavailable; "
        "refusing silent SDPA downgrade"
    )


def compute_true_container_rate_usd_per_sec(
    gpu_cost_per_sec_usd: float = L40S_COST_PER_SEC_USD,
    cpu_cores: float = WORKER_CPU,
    memory_gib: float = WORKER_MEMORY_MIB / 1024.0,
) -> float:
    return round(
        float(gpu_cost_per_sec_usd)
        + float(cpu_cores) * MODAL_CPU_CORE_COST_PER_SEC_USD
        + float(memory_gib) * MODAL_MEMORY_GIB_COST_PER_SEC_USD,
        8,
    )


# ---------------------------------------------------------------------------
# SSRF-Safe Media Validation & Materialization
# ---------------------------------------------------------------------------


def validate_remote_url(raw_url: str) -> None:
    parsed = urllib.parse.urlparse(raw_url)
    if parsed.scheme not in ("http", "https") or not parsed.hostname:
        raise ValueError(f"Unsupported video URL scheme or host: {parsed.scheme or 'empty'}")
    if parsed.username or parsed.password:
        raise ValueError("Video URL must not contain embedded credentials")
    hostname = parsed.hostname.lower().rstrip(".")
    try:
        infos = socket.getaddrinfo(
            hostname,
            parsed.port or (443 if parsed.scheme == "https" else 80),
            type=socket.SOCK_STREAM,
        )
    except socket.gaierror as exc:
        raise ValueError(f"Failed to resolve video host {hostname}: {exc}") from exc
    if not infos:
        raise ValueError(f"No IP addresses resolved for host {hostname}")

    for info in infos:
        ip_obj = ipaddress.ip_address(info[4][0])
        if isinstance(ip_obj, ipaddress.IPv6Address) and ip_obj.ipv4_mapped is not None:
            ip_obj = ip_obj.ipv4_mapped
        if (
            not ip_obj.is_global
            or ip_obj.is_private
            or ip_obj.is_loopback
            or ip_obj.is_link_local
            or ip_obj.is_multicast
            or ip_obj.is_reserved
            or ip_obj.is_unspecified
        ):
            raise ValueError(f"Blocked non-public IP {ip_obj} for host {hostname}")


class _SafeRedirectHandler(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        resolved = urllib.parse.urljoin(req.full_url, newurl)
        validate_remote_url(resolved)
        return super().redirect_request(req, fp, code, msg, headers, resolved)


def resolve_volume_video_uri(
    uri: str,
    weights_root: Path = Path(WEIGHTS_ROOT),
    max_bytes: int = MAX_INPUT_BYTES,
) -> Path:
    """Resolve controlled same-volume URI `volume://<allowed_root>/<rel>` with strict traversal guard."""
    if not str(uri or "").startswith("volume://"):
        raise ValueError("Invalid volume:// URI")
    rel = uri[len("volume://") :].lstrip("/")
    parts = Path(rel).parts
    if not parts or ".." in parts or parts[0] not in ALLOWED_VOLUME_INPUT_ROOTS:
        raise ValueError("Unsupported shared volume input prefix")
    allowed_base = (weights_root / parts[0]).resolve()
    candidate = (weights_root / rel).resolve()
    if not candidate.is_relative_to(allowed_base) or not candidate.is_file():
        raise ValueError("Shared volume video input missing or out of bounds")
    size = candidate.stat().st_size
    if size <= 0 or size > max_bytes:
        raise ValueError(f"Shared volume video input size invalid ({size} bytes; limit {max_bytes} bytes)")
    return candidate


def _pick_upload_ext(content_type: str, filename: str = "") -> str:
    clean_ct = str(content_type or "").split(";", 1)[0].strip().lower()
    if clean_ct in EXT_BY_MIME:
        return EXT_BY_MIME[clean_ct]
    if filename:
        suf = Path(str(filename)).suffix.lower()
        if re.fullmatch(r"\.[a-z0-9]{1,5}", suf):
            return suf
    guessed = mimetypes.guess_extension(clean_ct) if clean_ct else None
    if guessed and re.fullmatch(r"\.[a-z0-9]{1,5}", guessed.lower()):
        return guessed.lower()
    return ".mp4"


def cleanup_uploaded_volume_input(
    uri: str,
    *,
    inputs_root: Path = Path(INPUTS_DIR),
    weights_root: Path = Path(WEIGHTS_ROOT),
) -> bool:
    """Delete a single uploaded input file under `<inputs_root>/uploads/` (never touches cross-app outputs)."""
    raw = str(uri or "").strip()
    if not raw.startswith("volume://"):
        return False
    rel = raw[len("volume://") :].lstrip("/")
    uploads_dir = (inputs_root / "uploads").resolve()
    candidate = (weights_root / rel).resolve()
    if not candidate.is_relative_to(uploads_dir) or not candidate.is_file():
        return False
    try:
        candidate.unlink(missing_ok=True)
        return True
    except Exception:
        return False


def sweep_expired_uploaded_inputs(
    *,
    inputs_root: Path = Path(INPUTS_DIR),
    ttl_sec: int = INPUT_UPLOAD_TTL_SEC,
    tmp_ttl_sec: int = INPUT_TMP_TTL_SEC,
    now_ts: Optional[float] = None,
) -> int:
    """TTL fallback sweep for orphaned files under `<inputs_root>/uploads/` to prevent Volume bloat."""
    uploads_dir = (inputs_root / "uploads").resolve()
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


def materialize_video_input(
    src: str,
    dest_dir: Path,
    stem: str = "input_video",
    max_bytes: int = MAX_INPUT_BYTES,
    download_timeout_s: int = 90,
) -> Path:
    dest_dir.mkdir(parents=True, exist_ok=True)
    safe_stem = re.sub(r"[^A-Za-z0-9_-]", "_", stem)
    dest_root = dest_dir.resolve()

    def _safe_target(ext: str) -> Path:
        clean_ext = ext if re.fullmatch(r"\.[A-Za-z0-9]{1,5}", ext) else ".mp4"
        candidate = (dest_root / f"{safe_stem}{clean_ext}").resolve()
        if not candidate.is_relative_to(dest_root):
            raise ValueError("Resolved path escaped staging directory")
        return candidate

    if src.startswith("staged://"):
        rel = src[len("staged://") :].lstrip("/")
        staged_path = (Path(INPUTS_DIR).resolve() / rel).resolve()
        if not staged_path.is_relative_to(Path(INPUTS_DIR).resolve()) or not staged_path.is_file():
            raise ValueError("Staged video input missing")
        out = _safe_target(staged_path.suffix.lower() or ".mp4")
        shutil.copy2(staged_path, out)
        return out

    if src.startswith("volume://"):
        vol_path = resolve_volume_video_uri(src)
        out = _safe_target(vol_path.suffix.lower() or ".mp4")
        shutil.copy2(vol_path, out)
        return out

    m = DATA_URI_RE.match(src)
    if m:
        mime, b64_data = m.group(1).lower(), re.sub(r"\s+", "", m.group(2))
        raw = base64.b64decode(b64_data, validate=True)
        if len(raw) > max_bytes:
            raise ValueError(f"Video payload exceeds {max_bytes} bytes")
        ext = EXT_BY_MIME.get(mime) or mimetypes.guess_extension(mime) or ".mp4"
        out = _safe_target(ext)
        out.write_bytes(raw)
        return out

    validate_remote_url(src)
    opener = urllib.request.build_opener(_SafeRedirectHandler())
    req = urllib.request.Request(src, headers={"User-Agent": "python-urllib/3.11"})
    with opener.open(req, timeout=download_timeout_s) as resp:
        ctype = (resp.headers.get("Content-Type") or "").split(";")[0].strip().lower()
        ext = EXT_BY_MIME.get(ctype) or Path(urllib.parse.urlparse(resp.geturl()).path).suffix.lower() or ".mp4"
        out = _safe_target(ext)
        written = 0
        with out.open("wb") as fh:
            while True:
                chunk = resp.read(256 * 1024)
                if not chunk:
                    break
                written += len(chunk)
                if written > max_bytes:
                    fh.close()
                    out.unlink(missing_ok=True)
                    raise ValueError(f"Downloaded video exceeds max limit ({max_bytes} bytes)")
                fh.write(chunk)
    if not out.is_file() or out.stat().st_size == 0:
        out.unlink(missing_ok=True)
        raise ValueError("Downloaded video file is empty")
    return out


# ---------------------------------------------------------------------------
# FFprobe / FFmpeg Video I/O & Hardware Encoding Helpers
# ---------------------------------------------------------------------------


def _parse_fps_fraction(raw: str) -> Tuple[float, str]:
    txt = str(raw or "").strip()
    if "/" in txt:
        parts = txt.split("/", 1)
        try:
            num, den = float(parts[0]), float(parts[1])
            if num > 0 and den > 0:
                fps = num / den
                if 1.0 <= fps <= 240.0:
                    return fps, txt
        except Exception:
            pass
    try:
        fps = float(txt)
        if 1.0 <= fps <= 240.0:
            return fps, f"{fps:.6f}".rstrip("0").rstrip(".")
    except Exception:
        pass
    return 24.0, "24/1"


def probe_video_metadata(video_path: Path) -> Dict[str, Any]:
    raw = subprocess.check_output(
        [
            "ffprobe",
            "-v",
            "error",
            "-show_entries",
            "format=duration,size:stream=index,codec_type,codec_name,width,height,r_frame_rate,avg_frame_rate,nb_frames,bit_rate,sample_rate,channels",
            "-of",
            "json",
            str(video_path),
        ],
        text=True,
        timeout=20,
    )
    parsed = json.loads(raw)
    streams = parsed.get("streams") or []
    v_stream = next((s for s in streams if s.get("codec_type") == "video"), None)
    if not v_stream:
        raise ValueError("Input file contains no valid video stream")
    a_stream = next((s for s in streams if s.get("codec_type") == "audio"), None)
    fmt = parsed.get("format") or {}

    fps, fps_expr = _parse_fps_fraction(v_stream.get("avg_frame_rate") or v_stream.get("r_frame_rate") or "24/1")
    duration_s = float(fmt.get("duration") or 0.0)
    nb_frames_raw = v_stream.get("nb_frames")
    nb_frames = int(nb_frames_raw) if (nb_frames_raw and str(nb_frames_raw).isdigit()) else 0
    if nb_frames <= 0 and duration_s > 0:
        nb_frames = max(1, int(round(duration_s * fps)))
    if duration_s <= 0 and nb_frames > 0:
        duration_s = nb_frames / max(fps, 1.0)

    return {
        "width": int(v_stream.get("width") or 0),
        "height": int(v_stream.get("height") or 0),
        "fps": round(fps, 4),
        "fps_expr": fps_expr,
        "nb_frames": nb_frames,
        "duration_s": round(duration_s, 3),
        "video_codec": str(v_stream.get("codec_name") or ""),
        "video_bitrate_kbps": round(int(v_stream["bit_rate"]) / 1000.0, 1)
        if str(v_stream.get("bit_rate") or "").isdigit()
        else None,
        "has_audio": a_stream is not None,
        "audio_codec": str(a_stream.get("codec_name") or "").lower() if a_stream else None,
        "audio_sample_rate": int(a_stream.get("sample_rate") or 0) if a_stream else 0,
        "audio_channels": int(a_stream.get("channels") or 0) if a_stream else 0,
        "size_bytes": int(fmt.get("size") or video_path.stat().st_size),
    }
