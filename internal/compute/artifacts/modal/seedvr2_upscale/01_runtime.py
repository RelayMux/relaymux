"""
RelayMux Managed Serverless Worker: SeedVR2 Image Upscaler (Two-Tier Modal App)
Shared Volume: relaymux-shared-models (/models/seedvr2)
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
SEEDVR2_REPO = "https://github.com/numz/ComfyUI-SeedVR2_VideoUpscaler.git"
SEEDVR2_GIT_COMMIT = "f7362118d67db1045f4374428a0f5c814c7d0b7a"
SEEDVR2_CODE_DIR = "/opt/seedvr2"
_CLONE_SEEDVR2_CMD = (
    f"rm -rf {SEEDVR2_CODE_DIR} && git init {SEEDVR2_CODE_DIR} "
    f"&& git -C {SEEDVR2_CODE_DIR} remote add origin {SEEDVR2_REPO} "
    f"&& git -C {SEEDVR2_CODE_DIR} fetch --depth 1 origin {SEEDVR2_GIT_COMMIT} "
    f"&& git -C {SEEDVR2_CODE_DIR} checkout FETCH_HEAD"
)
VOLUME_NAME = os.environ.get("RELAYMUX_SHARED_VOLUME", "relaymux-shared-models")
AUTH_SECRET_NAME = os.environ["RELAYMUX_AUTH_SECRET_NAME"]
WEIGHTS_ROOT = "/models"
WEIGHTS_DIR = "/models/seedvr2"
INPUTS_DIR = "/models/seedvr2-inputs"
ALLOWED_VOLUME_INPUT_ROOTS = ("seedvr2-inputs",)
DIT_MODEL = os.environ.get("SEEDVR2_DIT_MODEL", "seedvr2_ema_3b_fp16.safetensors")
GPU_SPEC = os.environ.get("RELAYMUX_GPU", "A10G")
SCALEDOWN_WINDOW = int(os.environ.get("RELAYMUX_SCALEDOWN_WINDOW", "5"))
ENABLE_GPU_SNAPSHOT = os.environ.get("RELAYMUX_GPU_SNAPSHOT", "true").lower() == "true"
PROXY_AUTH = True
MAX_INPUT_BYTES = 50 * 1024 * 1024
INPUT_UPLOAD_TTL_SEC = 7200
INPUT_TMP_TTL_SEC = 900
INPUT_SWEEP_INTERVAL_SEC = 300
_LAST_INPUT_SWEEP_TS = 0.0
MAX_OUTPUT_EDGE = 4096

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

gpu_image = (
    modal.Image.debian_slim(python_version="3.11")
    .apt_install("git", "libgl1", "libglib2.0-0")
    .pip_install(
        "torch>=2.5.0",
        "torchvision>=0.20.0",
        "safetensors>=0.4.5",
        "numpy>=1.26.4",
        "tqdm>=4.66.0",
        "psutil>=6.0.0",
        "einops>=0.8.0",
        "omegaconf>=2.3.0",
        "diffusers>=0.33.1",
        "peft>=0.17.0",
        "rotary_embedding_torch>=0.5.3",
        "opencv-python-headless>=4.10.0",
        "gguf>=0.10.0",
        "matplotlib>=3.9.0",
        "pillow>=10.4.0",
        "huggingface_hub>=0.27.0",
    )
    .run_commands(_CLONE_SEEDVR2_CMD)
    .env({"HF_HUB_ENABLE_HF_TRANSFER": "1", "HF_XET_HIGH_PERFORMANCE": "1", "HF_HOME": "/models/hf-cache"})
)

TARGET_SHORT_SIDE_MAP = {
    "720p": 720,
    "1080p": 1080,
    "1440p": 1440,
    "2k": 1440,
    "2160p": 2160,
    "4k": 2160,
}


@app.function(
    image=gpu_image,
    volumes={WEIGHTS_ROOT: weights_vol},
    secrets=[auth_secret],
    timeout=1800,
)
def download_weights() -> str:
    if SEEDVR2_CODE_DIR not in sys.path:
        sys.path.insert(0, SEEDVR2_CODE_DIR)

    from src.utils.debug import Debug
    from src.utils.downloads import download_weight
    from src.utils.model_registry import DEFAULT_VAE

    os.makedirs(WEIGHTS_DIR, exist_ok=True)
    debug = Debug(enabled=True)
    ok = download_weight(dit_model=DIT_MODEL, vae_model=DEFAULT_VAE, model_dir=WEIGHTS_DIR, debug=debug)
    if not ok:
        raise RuntimeError(f"Failed to download SeedVR2 weights ({DIT_MODEL} / {DEFAULT_VAE})")
    weights_vol.commit()
    return f"Weights ready in {WEIGHTS_DIR}: {DIT_MODEL} + {DEFAULT_VAE}"


@app.cls(
    cpu=4,
    memory=16384,
    image=gpu_image,
    gpu=GPU_SPEC,
    volumes={WEIGHTS_ROOT: weights_vol},
    secrets=[auth_secret],
    scaledown_window=SCALEDOWN_WINDOW,
    timeout=300,
    enable_memory_snapshot=ENABLE_GPU_SNAPSHOT,
    experimental_options={"enable_gpu_snapshot": ENABLE_GPU_SNAPSHOT},
    max_containers=5,
)
@modal.concurrent(max_inputs=1)
class SeedVR2Worker:
    @modal.enter(snap=ENABLE_GPU_SNAPSHOT)
    def load_model(self) -> None:
        if SEEDVR2_CODE_DIR not in sys.path:
            sys.path.insert(0, SEEDVR2_CODE_DIR)

        os.environ.setdefault("PYTORCH_CUDA_ALLOC_CONF", "backend:cudaMallocAsync")

        from src.core.generation_utils import (
            load_text_embeddings,
            prepare_runner,
            script_directory,
            setup_generation_context,
        )
        from src.utils.debug import Debug
        from src.utils.downloads import download_weight
        from src.utils.model_registry import DEFAULT_VAE

        self.debug = Debug(enabled=False)
        os.makedirs(WEIGHTS_DIR, exist_ok=True)
        download_weight(dit_model=DIT_MODEL, vae_model=DEFAULT_VAE, model_dir=WEIGHTS_DIR, debug=self.debug)

        self.ctx = setup_generation_context(
            dit_device="cuda:0",
            vae_device="cuda:0",
            dit_offload_device=None,
            vae_offload_device=None,
            tensor_offload_device="cpu",
            debug=self.debug,
        )
        self.runner, self.cache_context = prepare_runner(
            dit_model=DIT_MODEL,
            vae_model=DEFAULT_VAE,
            model_dir=WEIGHTS_DIR,
            debug=self.debug,
            ctx=self.ctx,
            dit_cache=True,
            vae_cache=True,
            dit_id="modal_dit",
            vae_id="modal_vae",
            block_swap_config={"blocks_to_swap": 0, "swap_io_components": False, "offload_device": None},
            encode_tiled=True,
            encode_tile_size=(1024, 1024),
            encode_tile_overlap=(128, 128),
            decode_tiled=True,
            decode_tile_size=(1024, 1024),
            decode_tile_overlap=(128, 128),
            tile_debug="false",
            attention_mode="sdpa",
            torch_compile_args_dit=None,
            torch_compile_args_vae=None,
        )
        self.text_embeds = load_text_embeddings(
            script_directory, self.ctx["dit_device"], self.ctx["compute_dtype"], self.debug
        )

        # Materialize lazy VAE + DiT weights & CUDA kernels into the Modal GPU snapshot
        keep_keys = {
            "dit_device",
            "vae_device",
            "dit_offload_device",
            "vae_offload_device",
            "tensor_offload_device",
            "compute_dtype",
        }
        import torch

        try:
            from src.core.generation_phases import (
                decode_all_batches,
                encode_all_batches,
                postprocess_all_batches,
                upscale_all_batches,
            )
            from src.core.generation_utils import compute_generation_info

            t_warm = time.perf_counter()
            self.ctx["cache_context"] = self.cache_context
            self.ctx["text_embeds"] = self.text_embeds
            warmup_frames = torch.zeros((1, 64, 64, 3), dtype=torch.float16)
            with torch.inference_mode():
                warmup_frames, _ = compute_generation_info(
                    ctx=self.ctx,
                    images=warmup_frames,
                    resolution=64,
                    max_resolution=64,
                    batch_size=1,
                    uniform_batch_size=False,
                    seed=42,
                    prepend_frames=0,
                    temporal_overlap=0,
                    debug=self.debug,
                )
                self.ctx = encode_all_batches(
                    self.runner,
                    ctx=self.ctx,
                    images=warmup_frames,
                    debug=self.debug,
                    batch_size=1,
                    uniform_batch_size=False,
                    seed=42,
                    progress_callback=None,
                    temporal_overlap=0,
                    resolution=64,
                    max_resolution=64,
                    input_noise_scale=0.0,
                    color_correction="none",
                )
                self.ctx = upscale_all_batches(
                    self.runner,
                    ctx=self.ctx,
                    debug=self.debug,
                    progress_callback=None,
                    seed=42,
                    latent_noise_scale=0.0,
                    cache_model=True,
                )
                self.ctx = decode_all_batches(
                    self.runner,
                    ctx=self.ctx,
                    debug=self.debug,
                    progress_callback=None,
                    cache_model=True,
                )
                self.ctx = postprocess_all_batches(
                    ctx=self.ctx,
                    debug=self.debug,
                    progress_callback=None,
                    color_correction="none",
                    prepend_frames=0,
                    temporal_overlap=0,
                    batch_size=1,
                )
            print(f"[seedvr2] GPU snapshot warmup completed in {time.perf_counter() - t_warm:.2f}s")
        except Exception as exc:
            print(f"[seedvr2] WARNING: GPU snapshot warmup failed (weights will materialize lazily): {exc}")
        finally:
            warmup_frames = None
            for k in list(self.ctx.keys()):
                if k not in keep_keys:
                    del self.ctx[k]
            if torch.cuda.is_available():
                torch.cuda.empty_cache()

    @modal.method()
    def upscale(
        self,
        image_bytes: bytes,
        upscale_mode: str = "factor",
        upscale_factor: float = 2.0,
        target_resolution: str | None = None,
        noise_scale: float = 0.1,
        output_format: str = "png",
        seed: int | None = None,
    ) -> dict[str, Any]:
        if SEEDVR2_CODE_DIR not in sys.path:
            sys.path.insert(0, SEEDVR2_CODE_DIR)

        import numpy as np
        import torch
        from PIL import Image
        from src.core.generation_phases import (
            decode_all_batches,
            encode_all_batches,
            postprocess_all_batches,
            upscale_all_batches,
        )
        from src.core.generation_utils import compute_generation_info

        t0 = time.perf_counter()
        src_img = Image.open(io.BytesIO(image_bytes))
        has_alpha = src_img.mode in ("RGBA", "LA") or (src_img.mode == "P" and "transparency" in src_img.info)
        src_img = src_img.convert("RGBA" if has_alpha else "RGB")
        src_w, src_h = src_img.size

        mode = str(upscale_mode or "factor").strip().lower()
        if mode == "target" and target_resolution:
            target_short = TARGET_SHORT_SIDE_MAP.get(str(target_resolution).strip().lower(), 2160)
        else:
            factor = max(1.0, min(10.0, float(upscale_factor or 2.0)))
            target_short = int(round(min(src_w, src_h) * factor))
        target_short = max(256, min(MAX_OUTPUT_EDGE, target_short))

        arr = np.asarray(src_img, dtype=np.float32) / 255.0
        frames_tensor = torch.from_numpy(arr[None, ...]).to(torch.float16)
        effective_seed = int(seed) if seed is not None else int(time.time() * 1000) % 2_147_483_647
        safe_noise = max(0.0, min(1.0, float(noise_scale or 0.0)))

        keep_keys = {
            "dit_device", "vae_device", "dit_offload_device",
            "vae_offload_device", "tensor_offload_device", "compute_dtype",
        }
        for k in list(self.ctx.keys()):
            if k not in keep_keys:
                del self.ctx[k]
        self.ctx["cache_context"] = self.cache_context
        self.ctx["text_embeds"] = self.text_embeds

        with torch.inference_mode():
            frames_tensor, _ = compute_generation_info(
                ctx=self.ctx, images=frames_tensor, resolution=target_short, max_resolution=MAX_OUTPUT_EDGE,
                batch_size=1, uniform_batch_size=False, seed=effective_seed, prepend_frames=0,
                temporal_overlap=0, debug=self.debug,
            )
            self.ctx = encode_all_batches(
                self.runner, ctx=self.ctx, images=frames_tensor, debug=self.debug, batch_size=1,
                uniform_batch_size=False, seed=effective_seed, progress_callback=None, temporal_overlap=0,
                resolution=target_short, max_resolution=MAX_OUTPUT_EDGE, input_noise_scale=safe_noise,
                color_correction="lab",
            )
            self.ctx = upscale_all_batches(
                self.runner, ctx=self.ctx, debug=self.debug, progress_callback=None,
                seed=effective_seed, latent_noise_scale=0.0, cache_model=True,
            )
            self.ctx = decode_all_batches(
                self.runner, ctx=self.ctx, debug=self.debug, progress_callback=None, cache_model=True,
            )
            self.ctx = postprocess_all_batches(
                ctx=self.ctx, debug=self.debug, progress_callback=None,
                color_correction="lab", prepend_frames=0, temporal_overlap=0, batch_size=1,
            )
            result_tensor = self.ctx["final_video"]
            if result_tensor.is_cuda:
                result_tensor = result_tensor.cpu()
            result_np = (result_tensor[0].to(torch.float32).clamp(0.0, 1.0).numpy() * 255.0).round().astype(np.uint8)

        out_img = Image.fromarray(result_np, mode="RGBA" if result_np.shape[-1] == 4 else "RGB")
        out_w, out_h = out_img.size
        fmt_raw = str(output_format or "png").strip().lower()
        buf = io.BytesIO()
        if fmt_raw in ("jpg", "jpeg"):
            out_img.convert("RGB").save(buf, format="JPEG", quality=94, optimize=True)
            mime_type = "image/jpeg"
        elif fmt_raw == "webp":
            out_img.save(buf, format="WEBP", quality=92, method=4)
            mime_type = "image/webp"
        else:
            out_img.save(buf, format="PNG", compress_level=1)
            mime_type = "image/png"

        return {
            "image": {"b64_json": base64.b64encode(buf.getvalue()).decode("ascii"), "mime_type": mime_type, "width": out_w, "height": out_h},
            "width": out_w,
            "height": out_h,
            "gpu_seconds": round(time.perf_counter() - t0, 3),
        }
