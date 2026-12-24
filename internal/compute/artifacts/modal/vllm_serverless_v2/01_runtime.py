"""
RelayMux Auto-Compiled vLLM Serverless App (Modal Two-Tier OpenAI Compatible)
Blueprint: vLLM · 按秒弹性大语言模型 / VLM (vllm-serverless-llm)
Shared Volume: per-account RELAYMUX_SHARED_VOLUME (/models/hf-cache)
"""
import json
import os
import time
from typing import Any

import modal

APP_NAME = os.environ["RELAYMUX_APP_NAME"]
HF_REPO = "Qwen/Qwen2.5-7B-Instruct"
SERVED_MODEL_NAME = "qwen2.5-7b-serverless"
MAX_MODEL_LEN = 8192
DTYPE = "auto"
VOLUME_NAME = os.environ.get("RELAYMUX_SHARED_VOLUME", "relaymux-shared-models")
AUTH_SECRET_NAME = os.environ["RELAYMUX_AUTH_SECRET_NAME"]
GPU_SPEC = "A10G"
SCALEDOWN_WINDOW = 45
ENABLE_GPU_SNAPSHOT = False
PROXY_AUTH = True

# App modules are imported again in remote containers, outside the deploy CLI environment.
runtime_names = modal.Secret.from_dict({
    "RELAYMUX_APP_NAME": APP_NAME,
    "RELAYMUX_AUTH_SECRET_NAME": AUTH_SECRET_NAME,
    "RELAYMUX_SHARED_VOLUME": VOLUME_NAME,
})
app = modal.App(APP_NAME, secrets=[runtime_names])
weights_vol = modal.Volume.from_name(VOLUME_NAME, create_if_missing=True)
auth_secret = modal.Secret.from_name(AUTH_SECRET_NAME)

cpu_image = modal.Image.debian_slim(python_version="3.11").pip_install("fastapi[standard]>=0.115.0")

gpu_image = (
    modal.Image.debian_slim(python_version="3.11")
    .pip_install("vllm>=0.6.6", "huggingface_hub[hf_transfer]>=0.27.0")
    .env({"HF_HUB_ENABLE_HF_TRANSFER": "1", "HF_XET_HIGH_PERFORMANCE": "1", "HF_HOME": "/models/hf-cache"})
)


@app.function(
    image=gpu_image,
    volumes={"/models": weights_vol},
    secrets=[auth_secret],
    timeout=1800,
)
def download_weights() -> str:
    from huggingface_hub import snapshot_download

    hf_tok = os.environ.get("HF_TOKEN") or None
    snapshot_download(repo_id=HF_REPO, token=hf_tok, ignore_patterns=["*.md"])
    weights_vol.commit()
    return f"vLLM weights cached for {HF_REPO}"


@app.cls(
    image=gpu_image,
    gpu=GPU_SPEC,
    volumes={"/models": weights_vol},
    secrets=[auth_secret],
    scaledown_window=SCALEDOWN_WINDOW,
    timeout=300,
    enable_memory_snapshot=ENABLE_GPU_SNAPSHOT,
    experimental_options={"enable_gpu_snapshot": ENABLE_GPU_SNAPSHOT},
    max_containers=5,
)
@modal.concurrent(max_inputs=1)
class VllmWorker:
    @modal.enter(snap=ENABLE_GPU_SNAPSHOT)
    def load_engine(self) -> None:
        from vllm import LLM

        self.llm = LLM(
            model=HF_REPO,
            dtype=DTYPE,
            max_model_len=MAX_MODEL_LEN,
            trust_remote_code=False,
        )

    @modal.method()
    def chat(self, body: dict[str, Any]) -> dict[str, Any]:
        from vllm import SamplingParams

        t0 = time.perf_counter()
        messages = body.get("messages") or []
        sampling = SamplingParams(
            temperature=float(body.get("temperature", 0.7)),
            top_p=float(body.get("top_p", 0.95)),
            max_tokens=int(body.get("max_completion_tokens") or body.get("max_tokens") or 1024),
        )
        outputs = self.llm.chat(messages=messages, sampling_params=sampling)
        first = outputs[0]
        if not first.outputs:
            raise RuntimeError("Empty chat completion")
        text = first.outputs[0].text
        prompt_tokens = len(first.prompt_token_ids or [])
        completion_tokens = len(first.outputs[0].token_ids or [])
        return {
            "id": f"chatcmpl-rm-{int(time.time() * 1000)}",
            "object": "chat.completion",
            "created": int(time.time()),
            "model": SERVED_MODEL_NAME,
            "choices": [
                {
                    "index": 0,
                    "message": {"role": "assistant", "content": text},
                    "finish_reason": first.outputs[0].finish_reason or "stop",
                }
            ],
            "usage": {
                "prompt_tokens": prompt_tokens,
                "completion_tokens": completion_tokens,
                "total_tokens": prompt_tokens + completion_tokens,
                "gpu_seconds": round(time.perf_counter() - t0, 3),
            },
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
        return {"ok": True, "service": APP_NAME, "engine": "vllm_llm", "model": SERVED_MODEL_NAME, "gpu_awakened": False}

    @api.get("/v1/models")
    async def models(authorization: str | None = Header(default=None)):
        return {
            "object": "list",
            "data": [{"id": SERVED_MODEL_NAME, "object": "model", "owned_by": "self-hosted"}],
        }

    @api.post("/v1/chat/completions")
    async def chat_completions(request: Request, authorization: str | None = Header(default=None)):
        body = await request.json()
        from fastapi.responses import StreamingResponse

        messages = body.get("messages")
        if not isinstance(messages, list) or not messages:
            raise HTTPException(status_code=400, detail="Missing chat messages")
        if any(not isinstance(m, dict) or not isinstance(m.get("content"), str) for m in messages):
            raise HTTPException(status_code=400, detail="This template supports text messages only")
        result = await VllmWorker().chat.remote.aio(body)
        if not body.get("stream"):
            return result

        # The offline vLLM engine returns one complete answer, packaged as a buffered SSE response.
        def chunks():
            header = {key: result[key] for key in ("id", "model", "created")}
            header["object"] = "chat.completion.chunk"
            answer = result["choices"][0]
            for delta, finish in ((answer["message"], None), ({}, answer["finish_reason"])):
                choice = {"index": 0, "delta": delta, "finish_reason": finish}
                yield "data: " + json.dumps({**header, "choices": [choice]}) + "\n\n"
            yield "data: " + json.dumps({**header, "choices": [], "usage": result["usage"]}) + "\n\n"
            yield "data: [DONE]\n\n"

        return StreamingResponse(chunks(), media_type="text/event-stream")

    return api
