"""
RelayMux Managed Serverless Worker: MiniMax-H3 Hybrid Video+Audio Generation (Two-Tier Modal App)
Shared Volume: relaymux-shared-models (/models/minimax-h3)

Architecture (strictly matching RelayMux Hub Async Video Serverless Contract):
  1. Tier-1 CPU FastAPI Gateway (web_app, 1.0 CPU / 1024 MiB):
     - Serves GET /health and GET /v1/models with gpu_awakened=False (zero GPU wake).
     - Supports Modal Edge Proxy Auth (RELAYMUX_PROXY_AUTH=true) and Bearer token auth.
     - Accepts POST /v1/videos, normalizes tags and applies MiniMax-H3 structured Context-IR
       prompt hygiene (pink-elephant N/A music scrubber + unrequested speech guard), records
       initial state in modal.Dict, spawns MiniMaxH3Worker().generate.spawn(job_id, spec),
       and returns HTTP 202 immediately.
     - Serves GET /v1/videos/{job_id}, GET /v1/videos/{job_id}/content (from shared Volume),
       POST /v1/videos/{job_id}/cancel, and DELETE /v1/videos/{job_id} on CPU (zero GPU wake).
  2. Tier-2 Blackwell / Hopper GPU Worker (MiniMaxH3Worker, default RTX-PRO-6000 96GB SM120):
     - Runs pinned SGLang v0.5.23-cu130 with Patch 001 (-30 GiB host anon RAM) and Patch 002
       (SM120 SubBlock Sage FP8 VRAM lifecycle + head chunking fix).
     - Serves unified Hybrid b25-49 transformer weights (--model-variant hybrid) covering
       t2va, i2v/fl2va, and ref2va on a single GPU with native MXFP8 + LightX2V 4-step dynamic
       LoRA (--lora-merge-mode auto, never offline-merged) and BF16 resident video_vae (36 layers).
     - Auto-selects SM120 subblock_sparse_attn (sage_fp8, sparsity=0.70, skip_first_steps=1,
       min_seq_len=4096 + text_encoder=torch_sdpa) on compute capability 12.0, and torch_sdpa
       on Hopper / other architectures.

"""

import base64
from dataclasses import dataclass
import hmac
import ipaddress
import json
import math
import mimetypes
import os
from pathlib import Path
import py_compile
import re
import secrets
import shutil
import socket
import subprocess
import threading
import time
from typing import Any, Callable, Dict, List, Optional, Set, Tuple
import urllib.error
import urllib.parse
import urllib.request

import modal

WEIGHTS_ROOT = "/models"
H3_ROOT_DIR = "/models/minimax-h3"
BASE_MODEL_DIR = "/models/minimax-h3/MiniMax-H3"
HYBRID_MODEL_DIR = "/models/minimax-h3/MiniMax-H3-Hybrid-b25-49"
LORA_DIR = "/models/minimax-h3/loras/lightx2v"
LARRY_LORA_DIR = "/models/minimax-h3/loras/larryvrh"
NVFP4_TE_DIR = "/models/minimax-h3/text_encoders"
NVFP4_TE_REPO = os.environ.get("RELAYMUX_NVFP4_TE_REPO", "Comfy-Org/MiniMax-H3")
NVFP4_TE_SUBPATH = os.environ.get(
    "RELAYMUX_NVFP4_TE_SUBPATH",
    "text_encoders/qwen3vl_32b_minimax_h3_nvfp4_awq.safetensors",
)
NVFP4_TE_FILENAME = Path(NVFP4_TE_SUBPATH).name
INPUTS_DIR = "/models/minimax-h3-inputs"
OUTPUTS_DIR = "/models/minimax-h3-outputs"
ALLOWED_VOLUME_INPUT_ROOTS = ("minimax-h3-inputs",)
INPUT_UPLOAD_TTL_SEC = 7200
INPUT_TMP_TTL_SEC = 900
INPUT_SWEEP_INTERVAL_SEC = 600
_LAST_INPUT_SWEEP_TS = 0.0
FLASHVSR_OUTPUTS_DIR = "/models/flashvsr-video-outputs"
BENCH_DIR = "/models/minimax-h3-bench"
FLASHVSR_APP_NAME = os.environ.get("RELAYMUX_FLASHVSR_APP_NAME", "rm-flashvsr-video").strip() or "rm-flashvsr-video"
FLASHVSR_DEFAULT_MODE = os.environ.get("RELAYMUX_H3_UPSCALE_MODE", "turbo").strip().lower() or "turbo"
FLASHVSR_L40S_COST_PER_SEC_USD = 0.000553
FLASHVSR_WORKER_CPU_CORES = 4.0
FLASHVSR_WORKER_MEMORY_GIB = 32.0

TIER_PRESETS: Dict[str, Dict[str, Any]] = {
    "lite": {
        "app_name": "relaymux-minimax-h3-lite",
        "public_model_id": "minimax-h3-lite",
        "default_steps": 4,
        "min_steps": 4,
        "max_steps": 12,
        "sparsity": 0.70,
        "skip_first_steps": 1,
        "scaledown_window": 60,
        "lora_cfg": {
            "repo": "lightx2v/Minimax-h3-Turbo",
            "dir": LORA_DIR,
            "weight_name": "minimax_h3_fl2v_turbo_4step_v1.3_768p_bf16.safetensors",
            "nickname": "lx2v-fl2v-4s",
            "scale": 1.0,
            "alpha": 8,
        },
        "enable_cache_dit": False,
        "cache_dit_params": None,
    },
    "highspeed": {
        "app_name": "relaymux-minimax-h3-highspeed",
        "public_model_id": "minimax-h3-highspeed",
        "default_steps": 6,
        "min_steps": 4,
        "max_steps": 12,
        "sparsity": 0.50,
        "skip_first_steps": 2,
        "scaledown_window": 90,
        "lora_cfg": {
            "repo": "larryvrh/MiniMax-H3-Turbo-Lora",
            "dir": LARRY_LORA_DIR,
            "weight_name": "minimax_h3_turbo_v4_step600_ema.safetensors",
            "nickname": "larry-v4-600-ema",
            "scale": 1.0,
            "alpha": None,
        },
        "enable_cache_dit": False,
        "cache_dit_params": None,
    },
    "pro": {
        "app_name": "relaymux-minimax-h3",
        "public_model_id": "minimax-h3",
        "default_steps": 20,
        "min_steps": 16,
        "max_steps": 30,
        "sparsity": 0.50,
        "skip_first_steps": 4,
        "scaledown_window": 120,
        "lora_cfg": None,
        "enable_cache_dit": True,
        "cache_dit_params": {
            "Fn_compute_blocks": 1,
            "Bn_compute_blocks": 0,
            "max_warmup_steps": 4,
            "residual_diff_threshold": 0.14,
            "max_continuous_cached_steps": 2,
            "enable_taylorseer": True,
            "taylorseer_order": 1,
        },
    },
}


def resolve_tier_config(raw_tier: Optional[str] = None) -> Tuple[str, Dict[str, Any]]:
    key = str(raw_tier if raw_tier is not None else os.environ.get("RELAYMUX_H3_TIER", "pro")).strip().lower()
    if key not in TIER_PRESETS:
        raise ValueError(f"Unsupported RELAYMUX_H3_TIER '{key}'; expected one of: {', '.join(sorted(TIER_PRESETS))}")
    return key, TIER_PRESETS[key]


H3_TIER, _TIER_CFG = resolve_tier_config()
APP_NAME = os.environ["RELAYMUX_APP_NAME"]
VOLUME_NAME = os.environ.get("RELAYMUX_SHARED_VOLUME", "relaymux-shared-models")
AUTH_SECRET_NAME = os.environ["RELAYMUX_AUTH_SECRET_NAME"]
GPU_SPEC = os.environ.get("RELAYMUX_GPU", "RTX-PRO-6000")
SCALEDOWN_WINDOW = int(os.environ.get("RELAYMUX_SCALEDOWN_WINDOW", str(_TIER_CFG["scaledown_window"])))
ENABLE_GPU_SNAPSHOT = os.environ.get("RELAYMUX_GPU_SNAPSHOT", "false").lower() == "true"
PROXY_AUTH = True

HF_MODEL_REPO = os.environ.get("RELAYMUX_HF_REPO", "MiniMaxAI/MiniMax-H3")
_DEFAULT_LORA = _TIER_CFG["lora_cfg"]
HF_LORA_REPO = os.environ.get("RELAYMUX_LORA_REPO", _DEFAULT_LORA["repo"] if _DEFAULT_LORA else "")
LORA_WEIGHT_NAME = os.environ.get(
    "RELAYMUX_LORA_FILENAME",
    _DEFAULT_LORA["weight_name"] if _DEFAULT_LORA else "",
)
TEXT_ENCODER_MODE = os.environ.get("RELAYMUX_H3_TEXT_ENCODER_MODE", "nvfp4_awq").strip().lower() or "nvfp4_awq"
LOCK_TIER_STEPS = os.environ.get("RELAYMUX_H3_LOCK_TIER_STEPS", "true").strip().lower() not in ("0", "false", "no", "off")

PUBLIC_MODEL_ID = os.environ.get("RELAYMUX_PUBLIC_MODEL_ID") or str(_TIER_CFG["public_model_id"])
TIER_DEFAULT_STEPS = int(_TIER_CFG["default_steps"])
TIER_MIN_STEPS = int(_TIER_CFG["min_steps"])
TIER_MAX_STEPS = int(_TIER_CFG["max_steps"])
TIER_SPARSITY = float(_TIER_CFG["sparsity"])
TIER_SKIP_FIRST_STEPS = int(_TIER_CFG["skip_first_steps"])
TIER_ENABLE_CACHE_DIT = bool(_TIER_CFG["enable_cache_dit"])
TIER_CACHE_DIT_PARAMS: Optional[Dict[str, Any]] = _TIER_CFG["cache_dit_params"]

SGLANG_PORT = 30010
SGLANG_BASE_URL = f"http://127.0.0.1:{SGLANG_PORT}"
MAX_INPUT_BYTES = 100 * 1024 * 1024
INLINE_SPEC_STAGE_THRESHOLD = 512 * 1024
RTX_PRO_6000_COST_PER_SEC_USD = 0.000942
MODAL_CPU_CORE_COST_PER_SEC_USD = 0.0000131
MODAL_MEMORY_GIB_COST_PER_SEC_USD = 0.00000222
WORKER_CPU_CORES = float(os.environ.get("RELAYMUX_WORKER_CPU", "6.0"))
WORKER_MEMORY_MIB = int(os.environ.get("RELAYMUX_WORKER_MEMORY_MIB", "49152"))
WORKER_MEMORY_GIB = WORKER_MEMORY_MIB / 1024.0
USD_TO_CNY = float(os.environ.get("RELAYMUX_USD_TO_CNY", "7.2"))


def compute_modal_container_rate_per_sec_usd(
    gpu_cost_per_sec_usd: float = RTX_PRO_6000_COST_PER_SEC_USD,
    cpu_cores: float = WORKER_CPU_CORES,
    memory_gib: float = WORKER_MEMORY_GIB,
) -> float:
    return round(
        float(gpu_cost_per_sec_usd)
        + float(cpu_cores) * MODAL_CPU_CORE_COST_PER_SEC_USD
        + float(memory_gib) * MODAL_MEMORY_GIB_COST_PER_SEC_USD,
        8,
    )


def compute_modal_container_cost_usd(
    seconds: float,
    gpu_cost_per_sec_usd: float = RTX_PRO_6000_COST_PER_SEC_USD,
    cpu_cores: float = WORKER_CPU_CORES,
    memory_gib: float = WORKER_MEMORY_GIB,
) -> float:
    sec = max(0.0, float(seconds))
    rate = compute_modal_container_rate_per_sec_usd(
        gpu_cost_per_sec_usd=gpu_cost_per_sec_usd,
        cpu_cores=cpu_cores,
        memory_gib=memory_gib,
    )
    return round(sec * rate, 6)


# SGLang maps output_compression -> crf = int((1 - output_compression/100) * 51).
# Default None = 50 -> CRF 25 (crushes dark-scene skin detail to 1-2 Mbps); 68 -> CRF 16 (~6-10 Mbps).
OUTPUT_COMPRESSION = max(10, min(95, int(os.environ.get("RELAYMUX_H3_OUTPUT_COMPRESSION", "68"))))
X264_PRESET = os.environ.get("RELAYMUX_H3_X264_PRESET", "fast").strip() or "fast"

JOB_ID_RE = re.compile(r"^[A-Za-z0-9_-]{1,128}$")
DATA_URI_RE = re.compile(r"^data:([a-zA-Z0-9.+/-]+);base64,(.+)$", re.DOTALL)
ALLOWED_ASPECT_RATIOS = {"16:9", "9:16", "1:1", "4:3", "3:4", "21:9", "auto"}

EXT_BY_MIME = {
    "image/png": ".png",
    "image/jpeg": ".jpg",
    "image/jpg": ".jpg",
    "image/webp": ".webp",
    "video/mp4": ".mp4",
    "video/quicktime": ".mov",
    "video/webm": ".webm",
    "audio/wav": ".wav",
    "audio/x-wav": ".wav",
    "audio/mpeg": ".mp3",
    "audio/mp3": ".mp3",
    "audio/mp4": ".m4a",
    "audio/flac": ".flac",
    "audio/ogg": ".ogg",
}

# App modules are imported again in remote containers, outside the deploy CLI environment.
runtime_names = modal.Secret.from_dict({
    "RELAYMUX_APP_NAME": APP_NAME,
    "RELAYMUX_AUTH_SECRET_NAME": AUTH_SECRET_NAME,
})
app = modal.App(APP_NAME, secrets=[runtime_names])
weights_vol = modal.Volume.from_name(VOLUME_NAME, create_if_missing=True)
auth_secret = modal.Secret.from_name(AUTH_SECRET_NAME)
_RUNTIME_SECRETS: List[Any] = [auth_secret]
jobs_dict = modal.Dict.from_name(f"{APP_NAME}-jobs", create_if_missing=True)

# ---------------------------------------------------------------------------
# SGLang v0.5.23 Verified Patches (Patch 001 + Patch 002)
# ---------------------------------------------------------------------------

_PATCH_SCRIPT_SRC = """\
import py_compile
import shutil
import subprocess
from pathlib import Path

SGLANG_ROOT = Path("/sgl-workspace/sglang/python/sglang")
LORA_LINEAR_REL = Path("multimodal_gen/runtime/layers/lora/linear.py")
SUBBLOCK_ATTN_REL = Path("multimodal_gen/runtime/layers/attention/backends/subblock_sparse_attn.py")

LORA_OLD = (
    '        if snapshot_base:\\n'
    '            self.cpu_weight = base_layer.weight.detach().to("cpu").clone()'
)
LORA_NEW = (
    '        if snapshot_base and self.can_merge_base_weight:\\n'
    '            self.cpu_weight = base_layer.weight.detach().to("cpu").clone()'
)

SAGE_OLD = '''def _sm120_sage_fp8_sparse_attention(
    q: torch.Tensor,
    k: torch.Tensor,
    v: torch.Tensor,
    q2k_block_index: torch.Tensor,
    topk: int,
    softmax_scale: float,
    block_counts: torch.Tensor | None = None,
) -> torch.Tensor:
    \"\"\"Quantize BSHD activations online and execute a Q64 x K64 Sage plan.\"\"\"
    quantize, attention = _load_sm120_sage_ops()
    q_hnd, k_hnd, v_hnd = (x.transpose(1, 2).contiguous() for x in (q, k, v))
    quantized = quantize(q_hnd, k_hnd, v_hnd)
    out = attention(
        *quantized,
        q2k_block_index.contiguous(),
        topk,
        block_sizes=_cached_block_sizes(k.shape[1], k.device),
        q2k_block_nums=(
            block_counts.contiguous() if block_counts is not None else None
        ),
        softmax_scale=softmax_scale,
        backend="cute_dsl",
    )
    return out.transpose(1, 2).contiguous()'''

SAGE_NEW = '''def _sm120_sage_fp8_sparse_attention(
    q: torch.Tensor,
    k: torch.Tensor,
    v: torch.Tensor,
    q2k_block_index: torch.Tensor,
    topk: int,
    softmax_scale: float,
    block_counts: torch.Tensor | None = None,
) -> torch.Tensor:
    \"\"\"Quantize BSHD activations online and execute a Q64 x K64 Sage plan.\"\"\"
    quantize, attention = _load_sm120_sage_ops()
    q_hnd = q.transpose(1, 2).contiguous()
    k_hnd = k.transpose(1, 2).contiguous()
    v_hnd = v.transpose(1, 2).contiguous()
    quantized = quantize(q_hnd, k_hnd, v_hnd)
    del q_hnd, k_hnd, v_hnd
    out = attention(
        *quantized,
        q2k_block_index.contiguous(),
        topk,
        block_sizes=_cached_block_sizes(k.shape[1], k.device),
        q2k_block_nums=(
            block_counts.contiguous() if block_counts is not None else None
        ),
        softmax_scale=softmax_scale,
        backend="cute_dsl",
    )
    del quantized
    out_bshd = out.transpose(1, 2).contiguous()
    del out
    return out_bshd'''

CHUNK_OLD = '''        block_pairs = -(-q.shape[1] // SUBBLOCK_SPARSE_BLOCK_SIZE) * -(
            -k.shape[1] // SUBBLOCK_SPARSE_BLOCK_SIZE
        )
        heads_per_call = max(1, _MAX_ROUTED_BLOCK_PAIRS // block_pairs)'''

CHUNK_NEW = '''        block_pairs = -(-q.shape[1] // SUBBLOCK_SPARSE_BLOCK_SIZE) * -(
            -k.shape[1] // SUBBLOCK_SPARSE_BLOCK_SIZE
        )
        max_pairs = (
            (2**26)
            if (self.schedule.compute_mode == "sage_fp8" and k.shape[1] >= 65536)
            else _MAX_ROUTED_BLOCK_PAIRS
        )
        heads_per_call = max(1, max_pairs // block_pairs)
        if self.schedule.compute_mode == "sage_fp8" and k.shape[1] >= 65536:
            heads_per_call = min(heads_per_call, 14)'''

CALL_OLD = '''        return _run_subblock_sparse_attention(
            q,
            k,
            v,
            block_index,
            kernel_topk,
            self.softmax_scale,
            block_counts,
            self.schedule.compute_mode,
        )'''

CALL_NEW = '''        del plan
        return _run_subblock_sparse_attention(
            q,
            k,
            v,
            block_index,
            kernel_topk,
            self.softmax_scale,
            block_counts,
            self.schedule.compute_mode,
        )'''


def apply_hunk(src: str, old: str, new: str, label: str):
    if new in src:
        return src, "ALREADY_APPLIED"
    if old not in src:
        raise RuntimeError(f"Strict patch anchor missing for {label}")
    if src.count(old) != 1:
        raise RuntimeError(f"Expected unique match for {label}, found {src.count(old)}")
    return src.replace(old, new, 1), "APPLIED"


if not shutil.which("ffmpeg") or not shutil.which("ffprobe"):
    subprocess.run(["apt-get", "update"], check=True)
    subprocess.run(["apt-get", "install", "-y", "--no-install-recommends", "ffmpeg"], check=True)
    subprocess.run(["rm", "-rf", "/var/lib/apt/lists/*"], check=True)

lora_path = SGLANG_ROOT / LORA_LINEAR_REL
attn_path = SGLANG_ROOT / SUBBLOCK_ATTN_REL
if not lora_path.is_file():
    raise FileNotFoundError(f"Missing SGLang target: {lora_path}")
if not attn_path.is_file():
    raise FileNotFoundError(f"Missing SGLang target: {attn_path}")

lora_src, st001 = apply_hunk(lora_path.read_text(encoding="utf-8"), LORA_OLD, LORA_NEW, "001-lora-skip-cpu-backup")
lora_path.write_text(lora_src, encoding="utf-8")
py_compile.compile(str(lora_path), doraise=True)

attn_src = attn_path.read_text(encoding="utf-8")
st002 = []
for o, n, lbl in (
    (SAGE_OLD, SAGE_NEW, "002-sm120-sage-fp8-vram/hunk1"),
    (CHUNK_OLD, CHUNK_NEW, "002-sm120-sage-fp8-vram/hunk2"),
    (CALL_OLD, CALL_NEW, "002-sm120-sage-fp8-vram/hunk3"),
):
    attn_src, st = apply_hunk(attn_src, o, n, lbl)
    st002.append(st)
attn_path.write_text(attn_src, encoding="utf-8")
py_compile.compile(str(attn_path), doraise=True)
print(f"[sglang-patch] 001={st001} 002={st002} ffmpeg={shutil.which('ffmpeg')}", flush=True)
"""

_PATCH_SCRIPT_B64 = base64.b64encode(_PATCH_SCRIPT_SRC.encode("utf-8")).decode("ascii")

# Patch 003: SGLang layerwise offload moves VocabParallelEmbedding.weight to CPU while leaving
# ComfyInt8EmbeddingMethod's weight_scale on CUDA; align index/scale devices on lookup.
_PATCH003_SRC = """\
import py_compile
from pathlib import Path

p = Path("/sgl-workspace/sglang/python/sglang/multimodal_gen/runtime/layers/quantization/comfy_int8.py")
src = p.read_text(encoding="utf-8")
old = '''        weight = F.embedding(input_, layer.weight)
        if self.tensorwise:
            # scalar-scale exports multiply in FP32 before rounding to the activation dtype
            return (weight.float() * layer.weight_scale).to(self.output_dtype)
        scale = F.embedding(input_, layer.weight_scale).to(self.output_dtype)
        return weight.to(self.output_dtype) * scale'''
new = '''        w_idx = input_.to(layer.weight.device) if input_.device != layer.weight.device else input_
        weight = F.embedding(w_idx, layer.weight)
        if self.tensorwise:
            # scalar-scale exports multiply in FP32 before rounding to the activation dtype
            out = (weight.float() * layer.weight_scale.to(weight.device)).to(self.output_dtype)
            return out.to(input_.device) if out.device != input_.device else out
        s_idx = input_.to(layer.weight_scale.device) if input_.device != layer.weight_scale.device else input_
        scale = F.embedding(s_idx, layer.weight_scale).to(device=weight.device, dtype=self.output_dtype)
        out = weight.to(self.output_dtype) * scale
        return out.to(input_.device) if out.device != input_.device else out'''
if new in src:
    st = "ALREADY_APPLIED"
elif old in src:
    p.write_text(src.replace(old, new, 1), encoding="utf-8")
    py_compile.compile(str(p), doraise=True)
    st = "APPLIED"
else:
    raise RuntimeError("Strict patch anchor missing for 003-comfy-int8-embedding-device")
print(f"[sglang-patch] 003={st}", flush=True)
"""
_PATCH003_B64 = base64.b64encode(_PATCH003_SRC.encode("utf-8")).decode("ascii")

# Propagate deploy-time tier & container settings into remote Modal containers without invalidating base layers.
_TIER_RUNTIME_ENV: Dict[str, str] = {
    "RELAYMUX_H3_TIER": H3_TIER,
    "RELAYMUX_APP_NAME": APP_NAME,
    "RELAYMUX_PUBLIC_MODEL_ID": PUBLIC_MODEL_ID,
    "RELAYMUX_H3_TEXT_ENCODER_MODE": TEXT_ENCODER_MODE,
    "RELAYMUX_WORKER_CPU": str(WORKER_CPU_CORES),
    "RELAYMUX_WORKER_MEMORY_MIB": str(WORKER_MEMORY_MIB),
    "RELAYMUX_SCALEDOWN_WINDOW": str(SCALEDOWN_WINDOW),
    "RELAYMUX_H3_OUTPUT_COMPRESSION": str(OUTPUT_COMPRESSION),
    "RELAYMUX_H3_X264_PRESET": X264_PRESET,
    "RELAYMUX_H3_LOCK_TIER_STEPS": "true" if LOCK_TIER_STEPS else "false",
    "RELAYMUX_PROXY_AUTH": "true" if PROXY_AUTH else "false",
}

cpu_image = (
    modal.Image.debian_slim(python_version="3.11")
    .pip_install(
        "fastapi[standard]>=0.115.0",
        "httpx>=0.27.0",
    )
    .env(_TIER_RUNTIME_ENV)
)

dl_image = (
    modal.Image.debian_slim(python_version="3.11")
    .pip_install(
        "huggingface_hub>=0.27.0",
        "hf_transfer>=0.1.8",
        "numpy>=1.26.4",
        "pillow>=10.4.0",
        "safetensors>=0.4.5",
        "torch>=2.5.0",
    )
    .env(
        {
            "HF_HUB_ENABLE_HF_TRANSFER": "1",
            "HF_XET_HIGH_PERFORMANCE": "1",
            "HF_HOME": "/models/hf-cache",
            **_TIER_RUNTIME_ENV,
        }
    )
)

gpu_image = (
    modal.Image.from_registry("lmsysorg/sglang:v0.5.23-cu130")
    .entrypoint([])
    .run_commands(
        f"/opt/sglang/bin/python -c \"import base64; exec(base64.b64decode('{_PATCH_SCRIPT_B64}').decode('utf-8'))\""
    )
    .env(
        {
            "PATH": "/opt/sglang/bin:/usr/local/nvidia/bin:/usr/local/cuda/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
            "PYTORCH_CUDA_ALLOC_CONF": "expandable_segments:True",
            "HF_HOME": "/models/hf-cache",
        }
    )
    .run_commands(
        f"/opt/sglang/bin/python -c \"import base64; exec(base64.b64decode('{_PATCH003_B64}').decode('utf-8'))\""
    )
    .env(_TIER_RUNTIME_ENV)
)


# ---------------------------------------------------------------------------
# Hybrid b25-49 Weight Merge & Volume Caching
# ---------------------------------------------------------------------------


def build_swap_keys(start_block: int = 25, end_block: int = 49) -> Set[str]:
    if start_block < 0 or end_block < start_block:
        raise ValueError(f"Invalid block range: {start_block}..{end_block}")
    keys: Set[str] = set()
    for b in range(start_block, end_block + 1):
        keys.add(f"blocks.{b}.adaln_proj.linear.weight")
        keys.add(f"blocks.{b}.adaln_proj.linear.bias")
    return keys
