"""Boot reviewed executables on loopback. No paths, commands or URLs come from requests."""
import asyncio
import hashlib
import json
import re
import os
import sys
from contextlib import asynccontextmanager
from pathlib import Path

import httpx

CHECKPOINT = "sd_xl_turbo_1.0_fp16.safetensors"
CHECKSUMS = {
    "comfyui": {CHECKPOINT: "e869ac7d6942cb327d68d5ed83a40447aadf20e0c3358d98b2cc9e270db0da26"},
    "vllm": {"model.safetensors": "fdf756fa7fcbe7404d5c60e26bff1a0c8b8aa1f72ced49e7dd0210fe288fb7fe"},
}


def prepare(engine):
    if os.environ.get("RM_ARCHIVE"):
        # activate() already checked every file and linked the fixed model paths.
        from prepared import FILES
        if CHECKSUMS[engine] != {k: v[0] for k, v in FILES[engine].items() if k.endswith(".safetensors")}:
            raise ValueError("cache manifest drift")
        return
    extra = Path("/opt/worker/checkpoints.json")
    if engine == "comfyui" and extra.exists():
        for name, digest in json.loads(extra.read_text()).items():
            if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.-]{0,112}\.safetensors", name) or name == CHECKPOINT:
                raise ValueError("invalid checkpoint name")
            CHECKSUMS[engine][name] = digest
    from huggingface_hub import hf_hub_download, snapshot_download
    if engine == "comfyui":
        folder = Path("/opt/ComfyUI/models/checkpoints")
        hf_hub_download("stabilityai/sdxl-turbo", revision="71153311d3dbb46851df1931d3ca6e939de83304",
                        filename=CHECKPOINT, local_dir=folder, token=False)
    elif engine == "vllm":
        folder = Path("/opt/model")
        snapshot_download("Qwen/Qwen2.5-0.5B-Instruct", revision="7ae557604adf67be50417f59c2c2f167def9a775",
                          allow_patterns=["*.safetensors", "*.json", "merges.txt"], local_dir=folder, token=False)
    else:
        raise ValueError("unsupported engine")
    for name, digest in CHECKSUMS[engine].items():
        with (folder / name).open("rb") as f:
            if hashlib.file_digest(f, "sha256").hexdigest() != digest:
                raise ValueError("weight checksum mismatch")


@asynccontextmanager
async def launch(engine, client):
    await asyncio.to_thread(prepare, engine)
    if engine == "comfyui":
        args = ["/opt/ComfyUI/main.py", "--listen", "127.0.0.1", "--port", "8188",
                "--disable-all-custom-nodes", "--disable-auto-launch"]
        path = "/system_stats"
    else:
        args = ["-m", "vllm.entrypoints.openai.api_server", "--model", "/opt/model",
                "--served-model-name", "qwen2.5-0.5b", "--host", "127.0.0.1", "--port", "8188",
                "--max-model-len", "4096", "--disable-log-requests", "--enforce-eager"]
        path = "/health"
    env = {k: v for k, v in os.environ.items()
           if not k.startswith(("RM_", "RELAYMUX_")) and not any(x in k for x in ("SECRET", "KEY", "TOKEN"))}
    env.update(HF_HUB_OFFLINE="1", VLLM_NO_USAGE_STATS="1")
    process = await asyncio.create_subprocess_exec(sys.executable, *args, env=env)
    try:
        async with asyncio.timeout(420):
            while True:
                if process.returncode is not None:
                    raise RuntimeError("engine exited during initialization")
                try:
                    if (await client.get(path, timeout=3)).status_code == 200:
                        break
                except httpx.HTTPError:
                    pass
                await asyncio.sleep(1)
        yield CHECKSUMS[engine]
    finally:
        if process.returncode is None:
            process.terminate()
            try:
                await asyncio.wait_for(process.wait(), 10)
            except TimeoutError:
                process.kill()
                await process.wait()
