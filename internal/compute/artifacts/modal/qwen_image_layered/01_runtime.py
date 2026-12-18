"""
RelayMux Managed Serverless Worker: Qwen-Image-Layered (Two-Tier Modal App)
Shared Volume: relaymux-shared-models (/models/qwen-image-layered)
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
import time
from typing import Any

import modal

APP_NAME = os.environ["RELAYMUX_APP_NAME"]
MODEL_ID = os.environ.get("RELAYMUX_HF_REPO", "Qwen/Qwen-Image-Layered")
LORA_REPO = os.environ.get("RELAYMUX_LORA_REPO", "lightx2v/Qwen-Image-Lightning")
LORA_FILENAME = os.environ.get("RELAYMUX_LORA_FILENAME", "Qwen-Image-Lightning-8steps-V2.0-bf16.safetensors")
DIFFUSERS_GIT_COMMIT = "e502c0c5da3d25121e17942b795197dcfdb10bad"
VOLUME_NAME = os.environ.get("RELAYMUX_SHARED_VOLUME", "relaymux-shared-models")
AUTH_SECRET_NAME = os.environ["RELAYMUX_AUTH_SECRET_NAME"]
GPU_SPEC = os.environ.get("RELAYMUX_GPU", "H100")
SCALEDOWN_WINDOW = int(os.environ.get("RELAYMUX_SCALEDOWN_WINDOW", "5"))
ENABLE_GPU_SNAPSHOT = os.environ.get("RELAYMUX_GPU_SNAPSHOT", "true").lower() == "true"
PROXY_AUTH = True
WEIGHTS_ROOT = "/models"
MODEL_DIR = "/models/qwen-image-layered"
LORA_DIR = "/models/qwen-image-layered-loras"
INPUTS_DIR = "/models/qwen-image-layered-inputs"
ALLOWED_VOLUME_INPUT_ROOTS = ("qwen-image-layered-inputs",)
MAX_INPUT_BYTES = 50 * 1024 * 1024
INPUT_UPLOAD_TTL_SEC = 7200
INPUT_TMP_TTL_SEC = 900
INPUT_SWEEP_INTERVAL_SEC = 300
_LAST_INPUT_SWEEP_TS = 0.0
CAPTION_MAX_NEW_TOKENS = 96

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
        "transformers>=4.51.3",
        "accelerate>=1.2.0",
        "safetensors>=0.4.5",
        "torchao>=0.8.0",
        "peft>=0.15.0",
        "kernels>=0.12.0",
        "sentencepiece",
        "protobuf>=4.25.0",
        "pillow>=10.4.0",
        "numpy>=1.26.4",
        "huggingface_hub[hf_transfer]>=0.27.0",
        f"git+https://github.com/huggingface/diffusers.git@{DIFFUSERS_GIT_COMMIT}",
    )
    .env({"HF_HUB_ENABLE_HF_TRANSFER": "1", "HF_XET_HIGH_PERFORMANCE": "1", "HF_HOME": "/models/hf-cache"})
)


@app.function(
    image=gpu_image,
    volumes={WEIGHTS_ROOT: weights_vol},
    secrets=[auth_secret],
    timeout=1800,
)
def download_weights() -> str:
    from huggingface_hub import hf_hub_download, snapshot_download

    os.makedirs(MODEL_DIR, exist_ok=True)
    hf_tok = os.environ.get("HF_TOKEN") or None
    snapshot_download(
        repo_id=MODEL_ID,
        local_dir=MODEL_DIR,
        token=hf_tok,
        ignore_patterns=["*.md", "README*"],
    )
    lora_status = "skipped"
    try:
        os.makedirs(LORA_DIR, exist_ok=True)
        lora_path = os.path.join(LORA_DIR, LORA_FILENAME)
        if not os.path.exists(lora_path) or os.path.getsize(lora_path) == 0:
            hf_hub_download(
                repo_id=LORA_REPO,
                filename=LORA_FILENAME,
                local_dir=LORA_DIR,
                token=hf_tok,
            )
        lora_status = f"ready ({lora_path})"
    except Exception as lora_exc:
        lora_status = f"failed ({lora_exc})"
        print(f"[qwen-layered] optional Lightning LoRA download skipped: {lora_exc}", flush=True)
    weights_vol.commit()
    return f"Weights ready in {MODEL_DIR}; lightning_lora={lora_status}"


@app.cls(
    image=gpu_image,
    gpu=GPU_SPEC,
    memory=73728,
    volumes={WEIGHTS_ROOT: weights_vol},
    secrets=[auth_secret],
    scaledown_window=SCALEDOWN_WINDOW,
    timeout=300,
    enable_memory_snapshot=ENABLE_GPU_SNAPSHOT,
    experimental_options={"enable_gpu_snapshot": ENABLE_GPU_SNAPSHOT},
    max_containers=5,
)
@modal.concurrent(max_inputs=1)
class QwenImageLayeredWorker:
    def _discover_fbc_leader_hooks(self) -> list[Any]:
        transformer = getattr(getattr(self, "pipe", None), "transformer", None)
        if transformer is None or not hasattr(transformer, "modules"):
            return []
        found: list[Any] = []
        seen_ids: set[int] = set()
        for mod in transformer.modules():
            reg = getattr(mod, "_diffusers_hook", None)
            hooks = getattr(reg, "hooks", None)
            if not isinstance(hooks, dict):
                continue
            for hook_name, hook in hooks.items():
                if id(hook) in seen_ids:
                    continue
                cls_name = type(hook).__name__
                is_leader = (
                    hook_name == "fbc_leader_block_hook"
                    or cls_name == "FBCHeadBlockHook"
                    or ("fbc" in str(hook_name).lower() and hasattr(hook, "threshold"))
                )
                if is_leader and hasattr(hook, "threshold"):
                    seen_ids.add(id(hook))
                    found.append(hook)
        return found

    def _set_fbc_threshold(self, threshold: float, disable_for_lightning: bool = False) -> float:
        clamped = max(0.0, min(0.30, float(threshold)))
        # FBCHeadBlockHook checks (diff > self.threshold); -1.0 guarantees 0 skipped blocks with zero hook churn.
        effective = -1.0 if (disable_for_lightning or clamped <= 0.0) else clamped
        hooks = getattr(self, "_fbc_leader_hooks", None)
        if not hooks:
            hooks = self._discover_fbc_leader_hooks()
            self._fbc_leader_hooks = hooks
        for hook in hooks:
            hook.threshold = effective
        self._fbc_active_threshold = effective
        return effective

    def _reset_fbc_cache(self) -> None:
        transformer = getattr(getattr(self, "pipe", None), "transformer", None)
        if transformer is None:
            return
        if hasattr(transformer, "reset_stateful_cache"):
            transformer.reset_stateful_cache()
        elif hasattr(transformer, "_reset_stateful_cache"):
            transformer._reset_stateful_cache()
        elif hasattr(transformer, "modules"):
            for mod in transformer.modules():
                reg = getattr(mod, "_diffusers_hook", None)
                if reg is None:
                    continue
                if hasattr(reg, "reset_stateful_hooks"):
                    reg.reset_stateful_hooks(recurse=False)
                else:
                    for hook in (getattr(reg, "hooks", None) or {}).values():
                        if hasattr(hook, "reset_state"):
                            hook.reset_state(mod)
                        elif hasattr(hook, "state_manager") and hasattr(hook.state_manager, "reset"):
                            hook.state_manager.reset()
        for hook in getattr(self, "_fbc_leader_hooks", ()):
            sm = getattr(hook, "state_manager", None)
            if sm is not None:
                state_cache = getattr(sm, "_state_cache", None)
                if isinstance(state_cache, dict) and state_cache:
                    sm.reset()
                    state_cache.clear()

    def _configure_attention_and_warmup(self, major: int, minor: int) -> tuple[str, float]:
        import torch
        from PIL import Image

        candidates = ("_flash_3_hub", "flash_hub", "native") if (major, minor) >= (9, 0) else ("flash_hub", "native")
        transformer = getattr(self.pipe, "transformer", None)
        has_backend_api = transformer is not None and hasattr(transformer, "set_attention_backend")
        if not has_backend_api:
            candidates = ("native",)

        warmup_img = Image.new("RGBA", (64, 64), (128, 128, 128, 255))
        gen_device = "cuda" if getattr(self, "full_cuda", False) else "cpu"
        t_warm = time.perf_counter()
        verified_backend = "native"

        for idx, backend in enumerate(candidates):
            try:
                if has_backend_api:
                    transformer.set_attention_backend(backend)
                warmup_gen = torch.Generator(device=gen_device).manual_seed(0)
                with torch.inference_mode():
                    _ = self.pipe(
                        image=warmup_img,
                        prompt="warmup",
                        negative_prompt=None,
                        true_cfg_scale=1.0,
                        num_inference_steps=1,
                        sigmas=[0.5],
                        num_images_per_prompt=1,
                        layers=2,
                        resolution=640,
                        cfg_normalize=False,
                        use_en_prompt=True,
                        generator=warmup_gen,
                    )
                verified_backend = backend
                break
            except Exception as exc:
                next_backend = candidates[idx + 1] if idx + 1 < len(candidates) else "native"
                print(
                    f"[qwen-layered] attn_backend={backend} warmup failed (downgrading to {next_backend}): {exc}",
                    flush=True,
                )
                if torch.cuda.is_available():
                    torch.cuda.empty_cache()
                if idx == len(candidates) - 1 and has_backend_api:
                    try:
                        if hasattr(transformer, "reset_attention_backend"):
                            transformer.reset_attention_backend()
                        else:
                            transformer.set_attention_backend("native")
                    except Exception:
                        pass
                    verified_backend = "native"

        if torch.cuda.is_available():
            torch.cuda.empty_cache()
        return verified_backend, round(time.perf_counter() - t_warm, 2)
