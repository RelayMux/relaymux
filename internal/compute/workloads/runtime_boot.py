"""Boot reviewed executables on loopback. No paths, commands or URLs come from requests."""
import asyncio
import os
import secrets
import sys
import subprocess
import time
from contextlib import asynccontextmanager

import httpx

CHECKPOINT = "sd_xl_turbo_1.0_fp16.safetensors"
CHECKSUMS = {
    "comfyui": {CHECKPOINT: "e869ac7d6942cb327d68d5ed83a40447aadf20e0c3358d98b2cc9e270db0da26"},
    "vllm": {"model.safetensors": "fdf756fa7fcbe7404d5c60e26bff1a0c8b8aa1f72ced49e7dd0210fe288fb7fe"},
}


def prepare(engine):
    from prepared import PORTABLE, manifest, weights
    if (os.environ.get("RM_ACTIVATED") != manifest(engine)
            or os.environ.get("HF_HUB_OFFLINE") != "1"
            or engine not in PORTABLE and CHECKSUMS[engine] != weights(engine)):
        raise ValueError("offline activation required")


def load_portable(engine):
    import json
    from pathlib import Path
    from prepared import BAKED, PORTABLE, weights
    from runners import RUNNERS
    prepare(engine)
    model = PORTABLE[engine]
    revisions = json.loads((BAKED / "revisions.json").read_bytes())
    if revisions.get(engine) != model.get("commit", ""):
        raise ValueError("unexpected portable source revision")
    runner = RUNNERS[engine](model)
    runner.load_tree(Path(os.environ["RM_LOCAL_WEIGHTS"]), weights(engine), verified=True)
    return runner


def start(engine):
    prepare(engine)
    if engine == "comfyui":
        # system_stats reports argv. A per-launch directory distinguishes a retained
        # engine from a different process that acquired the same loopback port.
        args = ["/opt/ComfyUI/main.py", "--listen", "127.0.0.1", "--port", "8188",
                "--disable-all-custom-nodes", "--disable-auto-launch",
                "--temp-directory", "/tmp/relaymux-" + secrets.token_hex(16)]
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
            reply = await client.get("/system_stats", timeout=3)
            if reply.status_code != 200:
                return False
            stats = reply.json()
            system = stats.get("system") if isinstance(stats, dict) else None
            devices = stats.get("devices") if isinstance(stats, dict) else None
            if (not isinstance(system, dict) or system.get("argv") != process.args[1:]
                    or system.get("comfyui_version") != "0.3.65"
                    or not isinstance(devices, list) or len(devices) != 1 or not isinstance(devices[0], dict)
                    or devices[0].get("type") != "cuda" or type(devices[0].get("vram_total")) is not int
                    or devices[0]["vram_total"] <= 0):
                raise ValueError("unexpected ComfyUI process or device")
            return process.poll() is None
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


async def initialize(engine, process=None, trace=None, before_start=None):
    from relaymux_worker import LOCAL, warmup
    # Do not capture a connection pool or a pending process waiter in a snapshot.
    async with httpx.AsyncClient(base_url=LOCAL, trust_env=False, timeout=115) as client:
        if process is not None:
            probe = time.monotonic()
            try:
                async with asyncio.timeout(5):
                    while process.poll() is None:
                        if await responsive(engine, client, process):
                            if trace:
                                trace("engine_probe", probe)
                            return process, "engine_retained"
                        await asyncio.sleep(.25)
            except TimeoutError:
                # The probe budget expired. Fall through to one controlled rebuild.
                if trace:
                    trace("probe_timeout", probe)
            if trace:
                trace("engine_probe", probe)
        stage = "engine_restart" if process is not None else "engine_start"
        stop(process)
        if before_start is not None:
            before_start()
        start_time = time.monotonic()
        process = start(engine)
        try:
            await ready(engine, client, process)
            if trace:
                trace("engine_ready", start_time)
            warm = time.monotonic()
            async with asyncio.timeout(150):
                await warmup(engine, client, trace)
            if trace:
                trace("warmup", warm)
            return process, stage
        except BaseException:
            stop(process)
            raise
