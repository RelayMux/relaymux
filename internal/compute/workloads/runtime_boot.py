"""Boot reviewed executables on loopback. No paths, commands or URLs come from requests."""
import asyncio
import os
import sys
import subprocess
from contextlib import asynccontextmanager

import httpx

CHECKPOINT = "sd_xl_turbo_1.0_fp16.safetensors"
CHECKSUMS = {
    "comfyui": {CHECKPOINT: "e869ac7d6942cb327d68d5ed83a40447aadf20e0c3358d98b2cc9e270db0da26"},
    "vllm": {"model.safetensors": "fdf756fa7fcbe7404d5c60e26bff1a0c8b8aa1f72ced49e7dd0210fe288fb7fe"},
}


def prepare(engine):
    from prepared import FILES, manifest
    if (os.environ.get("RM_ACTIVATED") != manifest(engine)
            or os.environ.get("HF_HUB_OFFLINE") != "1"
            or CHECKSUMS[engine] != {k: v[0] for k, v in FILES[engine].items() if k.endswith(".safetensors")}):
        raise ValueError("offline activation required")


def start(engine):
    prepare(engine)
    if engine == "comfyui":
        args = ["/opt/ComfyUI/main.py", "--listen", "127.0.0.1", "--port", "8188",
                "--disable-all-custom-nodes", "--disable-auto-launch"]
    else:
        args = ["-m", "vllm.entrypoints.openai.api_server", "--model", "/opt/model",
                "--served-model-name", "qwen2.5-0.5b", "--host", "127.0.0.1", "--port", "8188",
                "--max-model-len", "4096", "--disable-log-requests", "--enforce-eager"]
    env = {k: v for k, v in os.environ.items()
           if not k.startswith(("RM_", "RELAYMUX_")) and not any(x in k for x in ("SECRET", "KEY", "TOKEN"))}
    env.update(HF_HUB_OFFLINE="1", VLLM_NO_USAGE_STATS="1", PIP_NO_INDEX="1",
               HF_HUB_DISABLE_TELEMETRY="1", TRANSFORMERS_OFFLINE="1")
    return subprocess.Popen([sys.executable, *args], env=env)


def stop(process):
    if process is not None and process.poll() is None:
        process.terminate()
        try:
            process.wait(timeout=10)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait(timeout=10)


async def responsive(engine, client, process):
    if process is None or process.poll() is not None:
        return False
    try:
        if engine == "comfyui":
            return (await client.get("/system_stats", timeout=3)).status_code == 200
        r = await client.get("/v1/models", timeout=3)
        return r.status_code == 200 and any(m["id"] == "qwen2.5-0.5b" for m in r.json()["data"])
    except httpx.HTTPError:
        return False


async def ready(engine, client, process):
    async with asyncio.timeout(420):
        while not await responsive(engine, client, process):
            if process.poll() is not None:
                raise RuntimeError("engine exited during initialization")
            await asyncio.sleep(1)


@asynccontextmanager
async def launch(engine, client):
    process = start(engine)
    try:
        await ready(engine, client, process)
        yield CHECKSUMS[engine]
    finally:
        await asyncio.to_thread(stop, process)


async def initialize(engine, process=None):
    from relaymux_worker import LOCAL, warmup
    # Do not capture a connection pool or a pending process waiter in a snapshot.
    async with httpx.AsyncClient(base_url=LOCAL, trust_env=False, timeout=115) as client:
        if await responsive(engine, client, process):
            return process, "engine_retained"
        stage = "engine_restart" if process is not None else "engine_start"
        stop(process)
        process = start(engine)
        try:
            await ready(engine, client, process)
            async with asyncio.timeout(150):
                await warmup(engine, client)
            return process, stage
        except BaseException:
            stop(process)
            raise
