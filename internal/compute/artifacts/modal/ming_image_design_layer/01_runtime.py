"""
RelayMux Managed Serverless Worker: Ming-Image-0.1-Design-Layer (Two-Tier Modal H100 App)
Shared Volume: relaymux-shared-models (/models/ming-image-0.1-design-layer)

Architecture (strictly matching RelayMux Hub Serverless Contract):
  1. Tier-1 CPU FastAPI Gateway (`web_app`, 1.0 CPU / 1024 MiB):
     - Serves `GET /health` with `gpu_awakened: false` — NEVER triggers GPU cold start.
     - Supports Modal Edge Proxy Auth (`RELAYMUX_PROXY_AUTH=true`) and Bearer token auth.
     - Accepts `POST /v1/images/layer-split` and returns direct `json.dumps` `Response`.
  2. Tier-2 H100 80GB GPU Snapshot Worker (`MingDesignLayerWorker`, 96 GiB RAM):
     - Loads `inclusionAI/Ming-Image-0.1-Design-Layer` (65.2 GB shards) in lossless `torch.bfloat16`
       on single GPU (`cuda:0`) with FlashAttention-2 on `BailingMoeV2` MLLM (`flash_attention_2`,
       graceful `eager` fallback; never `sdpa` because `BailingMoeV2` rejects `sdpa`).
     - Accelerates `DiffusionTransformer` (~31.7k tokens at 1024 6-layer) via:
       * Hopper FlashAttention-3 (`kernels-community/flash-attn3` preloaded into GPU snapshot,
         graceful tiered fallback to `flash_attn_func` / `flash_attn_varlen_func` for padded masks
         -> unmasked SDPA -> native), preserving exact FP32 `complex64` RoPE phase precision.
       * Native fused PyTorch CUDA `F.rms_norm` (bit-exact 0.0 diff vs `diffusers` `RMSNorm`).
       * Sliced 3D-VAE (`vae.enable_slicing()`) + bit-exact Frame-0 composite decode/postprocess skip
         (discards unused `images[0]` composite reconstruction before `vae.decode` & `LANCZOS` resize)
         + zero-`/tmp` in-memory PIL preprocessing.
       * 0s hot-tunable First-Block Relative-L1 Residual Cache (`fbc_threshold`, default `0.09`,
         `<= 0` disables cleanly; protects steps `0..2` and final step, caps consecutive skips,
         evaluates CFG branches independently with zero cross-contamination, and resets all cache
         state in `try/finally` on every call).
     - Pure prompt pass-through (zero external VLM calls): forwards caller `prompt` verbatim when
       supplied, parsing explicit layer counts only when `"decompose this image into N layers"` or
       `"number of layers:"` appears in `prompt` (otherwise honoring caller `layers`), strictly
       clamped to `[2, 6]` layers (`scaledown_window=5`).
     - Reverses `images[1:]` (front-to-back -> bottom-to-top) so `data[0]` is `role="background"`
       and `data[1..]` are `role="foreground"` in ascending z-order with NumPy `alpha >= 12`
       tight-crop and normalized `[0, 1]` bounds.

"""

import base64
import hmac
import io
import json
import mimetypes
import os
from pathlib import Path
import re
import secrets
import sys
import time
from typing import Any

import modal

APP_NAME = os.environ["RELAYMUX_APP_NAME"]
MODEL_ID = os.environ.get("RELAYMUX_HF_REPO", "inclusionAI/Ming-Image-0.1-Design-Layer")
MING_REPO = "https://github.com/inclusionAI/Ming-Image.git"
MING_GIT_COMMIT = "041945f5c36d20cbf0fc6debc0a810a747e19644"
MING_CODE_DIR = "/opt/ming-image"
_CLONE_MING_CMD = (
    f"rm -rf {MING_CODE_DIR} && git init {MING_CODE_DIR} "
    f"&& git -C {MING_CODE_DIR} remote add origin {MING_REPO} "
    f"&& git -C {MING_CODE_DIR} fetch --depth 1 origin {MING_GIT_COMMIT} "
    f"&& git -C {MING_CODE_DIR} checkout FETCH_HEAD"
)
VOLUME_NAME = os.environ.get("RELAYMUX_SHARED_VOLUME", "relaymux-shared-models")
AUTH_SECRET_NAME = os.environ["RELAYMUX_AUTH_SECRET_NAME"]
GPU_SPEC = os.environ.get("RELAYMUX_GPU", "H100")
SCALEDOWN_WINDOW = int(os.environ.get("RELAYMUX_SCALEDOWN_WINDOW", "5"))
ENABLE_GPU_SNAPSHOT = os.environ.get("RELAYMUX_GPU_SNAPSHOT", "true").lower() == "true"
PROXY_AUTH = True
WEIGHTS_ROOT = "/models"
MODEL_DIR = "/models/ming-image-0.1-design-layer"
INPUTS_DIR = "/models/ming-image-design-layer-inputs"
ALLOWED_VOLUME_INPUT_ROOTS = ("ming-image-design-layer-inputs",)
MAX_INPUT_BYTES = 50 * 1024 * 1024
INPUT_UPLOAD_TTL_SEC = 7200
INPUT_TMP_TTL_SEC = 900
INPUT_SWEEP_INTERVAL_SEC = 300
_LAST_INPUT_SWEEP_TS = 0.0

IMAGE_EXT_BY_MIME = {
    "image/png": ".png",
    "image/jpeg": ".jpg",
    "image/webp": ".webp",
    "image/gif": ".gif",
    "image/bmp": ".bmp",
    "image/tiff": ".tiff",
}


def _pick_upload_ext(content_type: str, filename: str = "") -> str:
    clean_ct = str(content_type or "").split(";", 1)[0].strip().lower()
    if clean_ct in IMAGE_EXT_BY_MIME:
        return IMAGE_EXT_BY_MIME[clean_ct]
    if filename:
        suf = Path(str(filename)).suffix.lower()
        if re.fullmatch(r"\.[a-z0-9]{1,5}", suf):
            return suf
    guessed = mimetypes.guess_extension(clean_ct) if clean_ct else None
    if guessed and re.fullmatch(r"\.[a-z0-9]{1,5}", guessed.lower()):
        return guessed.lower()
    return ".png"


def resolve_volume_input_uri(
    uri: str,
    *,
    weights_root: Path | str = WEIGHTS_ROOT,
    max_bytes: int = MAX_INPUT_BYTES,
) -> Path:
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
        raise ValueError("Shared volume input image missing or out of bounds")
    size = candidate.stat().st_size
    if size <= 0 or size > max_bytes:
        raise ValueError(f"Shared volume input image size invalid ({size} bytes; limit {max_bytes} bytes)")
    return candidate


def cleanup_uploaded_volume_input(
    uri: str,
    *,
    inputs_root: Path | str = INPUTS_DIR,
    weights_root: Path | str = WEIGHTS_ROOT,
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
    inputs_root: Path | str = INPUTS_DIR,
    ttl_sec: int = INPUT_UPLOAD_TTL_SEC,
    tmp_ttl_sec: int = INPUT_TMP_TTL_SEC,
    now_ts: float | None = None,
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


def consume_volume_input_bytes(
    uri: str,
    *,
    weights_root: Path | str = WEIGHTS_ROOT,
    inputs_root: Path | str = INPUTS_DIR,
    max_bytes: int = MAX_INPUT_BYTES,
    vol: Any = None,
) -> bytes:
    if vol is not None and hasattr(vol, "reload"):
        try:
            vol.reload()
        except Exception:
            pass
    try:
        path = resolve_volume_input_uri(uri, weights_root=weights_root, max_bytes=max_bytes)
        return path.read_bytes()
    finally:
        cleaned = cleanup_uploaded_volume_input(uri, inputs_root=inputs_root, weights_root=weights_root)
        if cleaned and vol is not None and hasattr(vol, "commit"):
            try:
                vol.commit()
            except Exception:
                pass

FLASH_ATTN_WHEEL_URL = os.environ.get(
    "RELAYMUX_MING_FLASH_ATTN_WHEEL_URL",
    "https://github.com/Dao-AILab/flash-attention/releases/download/v2.7.4.post1/"
    "flash_attn-2.7.4.post1%2Bcu12torch2.6cxx11abiFALSE-cp311-cp311-linux_x86_64.whl",
)

# App modules are imported again in remote containers, outside the deploy CLI environment.
runtime_names = modal.Secret.from_dict({
    "RELAYMUX_APP_NAME": APP_NAME,
    "RELAYMUX_AUTH_SECRET_NAME": AUTH_SECRET_NAME,
})
app = modal.App(APP_NAME, secrets=[runtime_names])
weights_vol = modal.Volume.from_name(VOLUME_NAME, create_if_missing=True)
auth_secret = modal.Secret.from_name(AUTH_SECRET_NAME)

cpu_image = modal.Image.debian_slim(python_version="3.11").pip_install(
    "fastapi[standard]>=0.115.0",
    "httpx>=0.27.0",
)
if PROXY_AUTH:
    cpu_image = cpu_image.env({"RELAYMUX_PROXY_AUTH": "true"})

# Verified Python 3.11 manylinux_x86_64 wheels on PyPI + prebuilt FA2 wheel for torch 2.6 + cu12 (cxx11abiFALSE)
# + kernels==0.12.3 for Hopper FlashAttention-3 (`kernels-community/flash-attn3` build/torch26-cxx98-cu124-x86_64-linux).
# transformer-engine is intentionally omitted (verified optional in qwen2_5_vit.py & modeling_bailing_moe_v2.py);
# numpy==1.26.4 replaces upstream's Python-3.10-only numpy==1.23.1 so cp311 installs cleanly from wheel.
gpu_image = (
    modal.Image.debian_slim(python_version="3.11")
    .apt_install("git", "libgl1", "libglib2.0-0")
    .pip_install(
        "torch==2.6.0",
        "torchvision==0.21.0",
        "transformers==4.57.1",
        "diffusers==0.36.0",
        "accelerate==1.13.0",
        "safetensors==0.7.0",
        "tokenizers==0.22.2",
        "huggingface-hub==0.34.0",
        "hf_transfer==0.1.9",
        "peft==0.17.0",
        "kernels==0.12.3",
        "Pillow==10.4.0",
        "numpy==1.26.4",
        "einops==0.8.1",
        "requests==2.32.3",
        "tqdm==4.67.1",
        "typing-extensions==4.15.0",
        FLASH_ATTN_WHEEL_URL,
    )
    .run_commands(_CLONE_MING_CMD)
    .env(
        {
            "HF_HUB_ENABLE_HF_TRANSFER": "1",
            "HF_XET_HIGH_PERFORMANCE": "1",
            "HF_HOME": "/models/hf-cache",
        }
    )
)


def _resolve_prompt_and_layers(prompt: str | None, layers: int) -> tuple[str, int]:
    """Pure prompt pass-through with explicit layer count parsing when present (hard-clamped to [2, 6])."""
    safe_layers = max(2, min(6, int(layers)))
    clean_prompt = str(prompt or "").strip()
    if not clean_prompt:
        return f"Decompose this image into {safe_layers} layers.", safe_layers

    parsed_layers: int | None = None
    decompose_match = re.search(
        r"decompose this image into\s+(\d+)\s+layers?",
        clean_prompt.lower(),
    )
    if decompose_match:
        parsed_layers = int(decompose_match.group(1))
    else:
        for line in clean_prompt.splitlines():
            s = line.strip().lower()
            if s.startswith("number of layers:"):
                try:
                    parsed_layers = int(s.split(":", 1)[1].strip())
                    break
                except ValueError:
                    pass

    effective_layers = max(2, min(6, parsed_layers)) if parsed_layers is not None else safe_layers
    return clean_prompt, effective_layers


@app.function(
    image=gpu_image,
    memory=32768,
    volumes={WEIGHTS_ROOT: weights_vol},
    secrets=[auth_secret],
    timeout=3600,
)
def download_weights() -> str:
    from huggingface_hub import snapshot_download

    os.makedirs(MODEL_DIR, exist_ok=True)
    hf_tok = os.environ.get("HF_TOKEN") or None
    snapshot_download(
        repo_id=MODEL_ID,
        local_dir=MODEL_DIR,
        token=hf_tok,
        ignore_patterns=["*.md", "assets/*"],
    )
    weights_vol.commit()
    return f"Weights ready in {MODEL_DIR} ({MODEL_ID})"


@app.cls(
    image=gpu_image,
    gpu=GPU_SPEC,
    memory=98304,
    volumes={WEIGHTS_ROOT: weights_vol},
    secrets=[auth_secret],
    scaledown_window=SCALEDOWN_WINDOW,
    timeout=300,
    enable_memory_snapshot=ENABLE_GPU_SNAPSHOT,
    experimental_options={"enable_gpu_snapshot": ENABLE_GPU_SNAPSHOT},
    max_containers=5,
)
@modal.concurrent(max_inputs=1)
class MingDesignLayerWorker:
    def _reset_infer_state(self) -> None:
        st = getattr(self, "_fbc_state", None)
        if isinstance(st, dict):
            st["active"] = False
            st["threshold"] = 0.0
            st["step_idx"] = 0
            st["num_steps"] = 12
            st["consec_skips"] = 0
            st["anchor_first_res"] = None
            st["anchor_tail_res"] = None
            st["step_static_cache"] = None
            st["skipped_steps"] = []
        self._skip_frame0_active = False
