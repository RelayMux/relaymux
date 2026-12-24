"""
RelayMux Auto-Compiled ComfyUI Workflow Serverless App (Modal Two-Tier)
Blueprint: ComfyUI · 通用工作流转 API（免写 Python） (comfyui-workflow-starter)
Shared Volume: per-account RELAYMUX_SHARED_VOLUME (/models/comfyui)
"""
import base64
import copy
import hmac
import io
import json
import os
import subprocess
import time
import urllib.parse
import urllib.request
import uuid
from typing import Any

import modal

APP_NAME = os.environ["RELAYMUX_APP_NAME"]
MODEL_ID = "sdxl-turbo"
INFER_PATH = "/v1/images/generations"
VOLUME_NAME = os.environ.get("RELAYMUX_SHARED_VOLUME", "relaymux-shared-models")
AUTH_SECRET_NAME = os.environ["RELAYMUX_AUTH_SECRET_NAME"]
GPU_SPEC = "L40S"
SCALEDOWN_WINDOW = 30
ENABLE_GPU_SNAPSHOT = True
PROXY_AUTH = True
WEIGHTS_ROOT = "/models"
COMFY_MODELS_ROOT = "/models/comfyui"
COMFY_DIR = "/root/ComfyUI"
WORKFLOW_TEMPLATE = json.loads("""{"1":{"class_type":"CheckpointLoaderSimple","inputs":{"ckpt_name":"sd_xl_turbo_1.0_fp16.safetensors"}},"2":{"class_type":"CLIPTextEncode","inputs":{"text":"{{prompt}}","clip":["1",1]}},"3":{"class_type":"CLIPTextEncode","inputs":{"text":"{{negative_prompt}}","clip":["1",1]}},"4":{"class_type":"EmptyLatentImage","inputs":{"width":"{{width}}","height":"{{height}}","batch_size":1}},"5":{"class_type":"KSampler","inputs":{"model":["1",0],"positive":["2",0],"negative":["3",0],"latent_image":["4",0],"seed":"{{seed}}","steps":4,"cfg":1.5,"sampler_name":"euler_ancestral","scheduler":"normal","denoise":1}},"6":{"class_type":"VAEDecode","inputs":{"samples":["5",0],"vae":["1",2]}},"7":{"class_type":"SaveImage","inputs":{"filename_prefix":"relaymux_out","images":["6",0]}}}""")
WEIGHTS_MANIFEST = json.loads("""[{"hf_repo":"stabilityai/sdxl-turbo","hf_filename":"sd_xl_turbo_1.0_fp16.safetensors","target_rel_path":"checkpoints/sd_xl_turbo_1.0_fp16.safetensors"}]""")

# App modules are imported again in remote containers, outside the deploy CLI environment.
runtime_names = modal.Secret.from_dict({
    "RELAYMUX_APP_NAME": APP_NAME,
    "RELAYMUX_AUTH_SECRET_NAME": AUTH_SECRET_NAME,
    "RELAYMUX_SHARED_VOLUME": VOLUME_NAME,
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
    .apt_install("git", "ffmpeg", "libgl1", "libglib2.0-0", "wget")
    .pip_install(
        "torch>=2.5.0",
        "torchvision>=0.20.0",
        "torchaudio>=2.5.0",
        "safetensors>=0.4.5",
        "pillow>=10.4.0",
        "numpy>=1.26.4",
        "httpx>=0.27.0",
        "huggingface_hub[hf_transfer]>=0.27.0",
    )
    .run_commands(
        f"git clone --depth 1 https://github.com/comfyanonymous/ComfyUI.git {COMFY_DIR}",
        f"pip install -r {COMFY_DIR}/requirements.txt",
    )
    .env({"HF_HUB_ENABLE_HF_TRANSFER": "1", "HF_XET_HIGH_PERFORMANCE": "1", "HF_HOME": "/models/hf-cache"})
)


def _ensure_weight_files() -> list[str]:
    from huggingface_hub import hf_hub_download

    downloaded: list[str] = []
    hf_tok = os.environ.get("HF_TOKEN") or None
    for item in WEIGHTS_MANIFEST:
        if not isinstance(item, dict):
            continue
        rel = str(item.get("target_rel_path") or "").strip().lstrip("/")
        if not rel or ".." in rel:
            continue
        dest = os.path.join(COMFY_MODELS_ROOT, rel)
        if os.path.exists(dest) and os.path.getsize(dest) > 0:
            downloaded.append(dest)
            continue
        os.makedirs(os.path.dirname(dest), exist_ok=True)
        if item.get("hf_repo") and item.get("hf_filename"):
            cached = hf_hub_download(
                repo_id=str(item["hf_repo"]).strip(),
                filename=str(item["hf_filename"]).strip(),
                token=hf_tok,
                local_dir=os.path.dirname(dest),
            )
            if os.path.abspath(cached) != os.path.abspath(dest) and os.path.exists(cached):
                os.replace(cached, dest)
            downloaded.append(dest)
        elif item.get("url"):
            req = urllib.request.Request(str(item["url"]).strip(), headers={"User-Agent": "python-urllib/3.11"})
            with urllib.request.urlopen(req, timeout=600) as resp, open(dest, "wb") as f:
                while True:
                    chunk = resp.read(1024 * 1024)
                    if not chunk:
                        break
                    f.write(chunk)
            downloaded.append(dest)
    return downloaded


@app.function(
    image=gpu_image,
    volumes={WEIGHTS_ROOT: weights_vol},
    secrets=[auth_secret],
    timeout=1800,
)
def download_weights() -> str:
    os.makedirs(COMFY_MODELS_ROOT, exist_ok=True)
    files = _ensure_weight_files()
    weights_vol.commit()
    return f"ComfyUI weights ready ({len(files)} files) in {COMFY_MODELS_ROOT}"


def _substitute_placeholders(node: Any, values: dict[str, Any]) -> Any:
    if isinstance(node, dict):
        return {k: _substitute_placeholders(v, values) for k, v in node.items()}
    if isinstance(node, list):
        return [_substitute_placeholders(v, values) for v in node]
    if isinstance(node, str):
        stripped = node.strip()
        if stripped.startswith("{{") and stripped.endswith("}}") and stripped.count("{{") == 1:
            key = stripped[2:-2].strip()
            if key in values:
                return values[key]
        out = node
        for k, v in values.items():
            token = "{{" + k + "}}"
            if token in out:
                out = out.replace(token, str(v))
        return out
    return node


@app.cls(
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
class ComfyUiWorker:
    @modal.enter(snap=ENABLE_GPU_SNAPSHOT)
    def start_comfy(self) -> None:
        os.makedirs(COMFY_MODELS_ROOT, exist_ok=True)
        _ensure_weight_files()
        # Write extra_model_paths.yaml so ComfyUI reads directly from shared Volume
        yaml_path = os.path.join(COMFY_DIR, "extra_model_paths.yaml")
        subdirs = [
            "checkpoints", "clip", "clip_vision", "configs", "controlnet",
            "diffusion_models", "embeddings", "loras", "text_encoders",
            "unet", "upscale_models", "vae", "SEEDVR2",
        ]
        lines = ["relaymux_shared:", f"  base_path: {COMFY_MODELS_ROOT}/"]
        for d in subdirs:
            os.makedirs(os.path.join(COMFY_MODELS_ROOT, d), exist_ok=True)
            lines.append(f"  {d}: {d}/")
        with open(yaml_path, "w", encoding="utf-8") as f:
            f.write("\n".join(lines) + "\n")

        self.proc = subprocess.Popen(
            ["python", "main.py", "--listen", "127.0.0.1", "--port", "8188", "--disable-auto-launch", "--extra-model-paths-config", yaml_path],
            cwd=COMFY_DIR,
        )
        deadline = time.time() + 120
        while time.time() < deadline:
            try:
                with urllib.request.urlopen("http://127.0.0.1:8188/system_stats", timeout=2) as r:
                    if r.status == 200:
                        return
            except Exception:
                pass
            time.sleep(0.5)
        raise RuntimeError("ComfyUI server failed to become ready within 120s")

    @modal.method()
    def run_workflow(self, params: dict[str, Any], image_bytes: bytes | None = None) -> dict[str, Any]:
        from PIL import Image

        t0 = time.perf_counter()
        input_filename = ""
        src_w, src_h = 1024, 1024
        if image_bytes:
            in_dir = os.path.join(COMFY_DIR, "input")
            os.makedirs(in_dir, exist_ok=True)
            input_filename = f"wf_{uuid.uuid4().hex[:12]}.png"
            img = Image.open(io.BytesIO(image_bytes))
            src_w, src_h = img.size
            img.save(os.path.join(in_dir, input_filename), format="PNG")

        size_str = str(params.get("size") or "")
        w = int(params.get("width") or 0)
        h = int(params.get("height") or 0)
        if (not w or not h) and "x" in size_str.lower():
            parts = size_str.lower().split("x", 1)
            if parts[0].isdigit() and parts[1].isdigit():
                w, h = int(parts[0]), int(parts[1])
        w = w or src_w or 1024
        h = h or src_h or 1024

        if not (64 <= w <= 2048 and 64 <= h <= 2048):
            raise ValueError("Invalid output dimensions")
        seed = int(params["seed"]) if params.get("seed") is not None else int(time.time() * 1000) % 2_147_483_647
        values = {
            "image": input_filename,
            "prompt": str(params.get("prompt") or ""),
            "negative_prompt": str(params.get("negative_prompt") or ""),
            "layers": int(params.get("layers") or 4),
            "upscale_factor": float(params.get("upscale_factor") or 2.0),
            "target_resolution": str(params.get("target_resolution") or "2160p"),
            "resolution": int(params.get("resolution") or 1024) if str(params.get("resolution") or "").isdigit() else 1024,
            "width": w,
            "height": h,
            "seed": seed,
            "steps": int(params.get("steps") or 20),
        }
        for pk, pv in params.items():
            if pk in ("image_base64", "image_url", "workflow_override") or pk in values:
                continue
            if isinstance(pv, (bool, int, float, str)):
                values[pk] = pv

        base_wf = WORKFLOW_TEMPLATE
        prompt_graph = _substitute_placeholders(copy.deepcopy(base_wf), values)
        client_id = uuid.uuid4().hex
        req_body = json.dumps({"prompt": prompt_graph, "client_id": client_id}).encode("utf-8")
        req = urllib.request.Request(
            "http://127.0.0.1:8188/prompt",
            data=req_body,
            headers={"Content-Type": "application/json"},
            method="POST",
        )
        with urllib.request.urlopen(req, timeout=30) as resp:
            queued = json.loads(resp.read().decode("utf-8"))
        prompt_id = queued.get("prompt_id")
        if not prompt_id:
            raise RuntimeError(f"ComfyUI rejected workflow: {queued}")

        # Poll /history/<prompt_id>
        deadline = time.time() + 260
        history_entry = None
        while time.time() < deadline:
            with urllib.request.urlopen(f"http://127.0.0.1:8188/history/{prompt_id}", timeout=10) as r:
                hist = json.loads(r.read().decode("utf-8"))
            if prompt_id in hist:
                history_entry = hist[prompt_id]
                status = history_entry.get("status") or {}
                if status.get("status_str") == "error":
                    raise RuntimeError(f"ComfyUI execution failed: {status.get('messages')}")
                if status.get("completed") or history_entry.get("outputs"):
                    break
            time.sleep(0.5)

        if not history_entry:
            raise RuntimeError("ComfyUI workflow timed out")

        outputs_raw = history_entry.get("outputs") or {}
        collected: list[dict[str, Any]] = []
        for _node_id, node_out in outputs_raw.items():
            for img_meta in node_out.get("images") or []:
                qs = urllib.parse.urlencode(
                    {
                        "filename": img_meta["filename"],
                        "subfolder": img_meta.get("subfolder", ""),
                        "type": img_meta.get("type", "output"),
                    }
                )
                with urllib.request.urlopen(f"http://127.0.0.1:8188/view?{qs}", timeout=30) as vr:
                    img_data = vr.read()
                im = Image.open(io.BytesIO(img_data))
                iw, ih = im.size
                ext = os.path.splitext(img_meta["filename"])[1].lower()
                mime = "image/jpeg" if ext in (".jpg", ".jpeg") else "image/webp" if ext == ".webp" else "image/png"
                collected.append(
                    {
                        "layer_index": len(collected),
                        "role": "background" if len(collected) == 0 else "foreground",
                        "b64_json": base64.b64encode(img_data).decode("ascii"),
                        "mime_type": mime,
                        "width": iw,
                        "height": ih,
                        "already_cropped": False,
                    }
                )

        if not collected:
            raise RuntimeError("ComfyUI workflow completed with zero image outputs (ensure workflow contains a SaveImage node)")

        gpu_seconds = round(time.perf_counter() - t0, 3)
        return {
            "canvas": {"width": collected[0]["width"], "height": collected[0]["height"]},
            "image": collected[0],
            "images": collected,
            "data": collected,
            "layers": collected,
            "gpu_seconds": gpu_seconds,
        }


@app.function(
    image=cpu_image,
    cpu=0.25,
    memory=256,
    secrets=[auth_secret],
    scaledown_window=60,
)
@modal.asgi_app(requires_proxy_auth=PROXY_AUTH)
def web_app():
    from fastapi import FastAPI, Header, HTTPException, Request

    api = FastAPI(title="Model Worker API")

    @api.get("/health")
    async def health(authorization: str | None = Header(default=None)):
        return {"ok": True, "service": APP_NAME, "engine": "comfyui_workflow", "model": MODEL_ID, "gpu_awakened": False}

    async def _handle_infer(request: Request, authorization: str | None = Header(default=None)):
        body = await request.json()
        image_bytes: bytes | None = None
        if isinstance(body.get("image_base64"), str) and body["image_base64"].strip():
            raw_b64 = body["image_base64"].strip()
            if "," in raw_b64 and raw_b64.lower().startswith("data:"):
                raw_b64 = raw_b64.split(",", 1)[1]
            image_bytes = base64.b64decode(raw_b64, validate=False)
        if body.get("workflow_override") is not None or body.get("image_url"):
            raise HTTPException(status_code=400, detail="Only the built-in workflow with inline inputs is supported")
        if not 1 <= int(body.get("steps") or 20) <= 60:
            raise HTTPException(status_code=400, detail="Invalid step count")
        call = await ComfyUiWorker().run_workflow.spawn.aio(params=body, image_bytes=image_bytes)
        return await queue_image(call)

    api.add_api_route(INFER_PATH, _handle_infer, methods=["POST"])
    queue_image = install_image_tasks(api)
    return api
