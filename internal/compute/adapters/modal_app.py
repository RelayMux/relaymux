"""Fixed ASGI entrypoint. The image and the JSON plan come from the signed-off build."""
import asyncio
import base64
import json
import os
from pathlib import Path
import time

import modal

settings = {key: os.environ[key] for key in ("RELAYMUX_APP_NAME", "RM_IMAGE", "RM_PLAN",
                                             "RM_VOLUME", "RM_ENGINE", "RM_ARCHIVE", "RM_MANIFEST")}
settings["RM_CACHE_ROOT"] = "/rm-volume"
plan = json.loads(base64.b64decode(settings["RM_PLAN"], validate=True))
config = plan["config"]
mode = config["snapshot_mode"]
engine = settings["RM_ENGINE"]
if (mode not in ("off", "cpu", "gpu") or config["min_workers"] != 0 or config["max_workers"] != 1
        or config["concurrency"] != 1 or not 2 <= config["idle_seconds"] <= 1800
        or plan["engine"] != engine or not settings["RM_VOLUME"] or not settings["RM_ARCHIVE"]):
    raise ValueError("invalid startup policy")
mounts = {"/rm-volume": modal.Volume.from_name(settings["RM_VOLUME"], create_if_missing=False).read_only()}
app = modal.App(settings["RELAYMUX_APP_NAME"], secrets=[modal.Secret.from_dict(settings)])
# Resolve the reference only at image pull time. Never attach registry credentials to the function.
pull_name = os.environ.get("RM_PULL_SECRET")
pull = modal.Secret.from_name(pull_name, required_keys=["REGISTRY_USERNAME", "REGISTRY_PASSWORD"]) if pull_name else None
image = modal.Image.from_registry(settings["RM_IMAGE"], secret=pull).entrypoint([])


def modal_volume_root():
    # Volume v2 exposes a platform-owned symlink. Resolve once and pass the actual mount.
    root = Path("/rm-volume").resolve(strict=True)
    if (root != Path("/rm-volume") and root.parent != Path("/__modal/volumes")) or not root.is_dir() or not os.path.ismount(root):
        raise ValueError("unexpected Modal volume mount")
    return root


gpu_options = dict(image=image, volumes=mounts, gpu="L4", timeout=750, startup_timeout=900,
                   min_containers=0, buffer_containers=0, max_containers=1,
                   scaledown_window=config["idle_seconds"], enable_memory_snapshot=mode != "off")
if mode == "gpu":
    gpu_options["experimental_options"] = {"enable_gpu_snapshot": True}


def trace(stage, started):
    print(json.dumps(dict(stage=stage, elapsed_ms=round((time.monotonic()-started)*1000),
                          mode=mode, artifact=plan["artifact"], container=os.getenv("MODAL_TASK_ID", "unknown"))))


def activate():
    root = modal_volume_root()
    activate_runtime(root)
    from runtime_boot import CHECKSUMS, prepare
    prepare(engine)
    if plan["weights"] != CHECKSUMS[engine]:
        raise ValueError("weight identity mismatch")
    return root


@app.cls(**gpu_options)
class Worker:
    process = None

    async def load(self):
        from runtime_boot import initialize
        start = time.monotonic()
        self.process, stage = await initialize(engine, self.process)
        trace(stage, start)

    if mode == "off":
        @modal.enter()
        async def cold(self):
            start = time.monotonic()
            activate()
            trace("activation", start)
            await self.load()
    else:
        @modal.enter(snap=True)
        async def capture(self):
            start = time.monotonic()
            self.root = activate()
            self.artifact = plan["artifact"]
            if mode == "gpu":
                await self.load()
            trace("capture_ready", start)

        @modal.enter(snap=False)
        async def resume(self):
            from prepared import FILES, populate
            from runtime_boot import prepare
            start = time.monotonic()
            root = modal_volume_root()
            if root != self.root or plan["artifact"] != self.artifact or os.environ["RM_PLAN"] != settings["RM_PLAN"]:
                raise ValueError("stale snapshot")
            prepare(engine)
            populate(root, FILES[engine], engine, verify_only=True)
            trace("revalidated", start)
            await self.load()

    @modal.exit()
    def shutdown(self):
        from runtime_boot import stop
        stop(self.process)

    @modal.method()
    async def run_job(self, envelope):
        import httpx
        from relaymux_worker import LOCAL, Revision
        async with httpx.AsyncClient(base_url=LOCAL, trust_env=False, timeout=115) as client:
            await Revision(plan, None, client, asyncio.Lock()).submit(envelope)

    @modal.method(is_generator=True)
    async def text(self, body):
        import httpx
        from relaymux_worker import LOCAL, chat
        async with httpx.AsyncClient(base_url=LOCAL, trust_env=False, timeout=115) as client:
            result = await chat(client, body, plan["model"])
            if body.get("stream"):
                async for chunk in result.body_iterator:
                    yield chunk
            else:
                yield result.body


# Keep the authenticated edge on CPU. No model imports, mount or GPU for health
# and no worker URL for status reads. Results are read by the trusted gateway.
@app.function(image=image, timeout=150, max_containers=1, min_containers=0)
@modal.concurrent(max_inputs=8)
@modal.asgi_app(requires_proxy_auth=True)
def web():
    async def app(scope, receive, send):
        if scope["type"] == "lifespan":
            await receive()
            await send({"type": "lifespan.startup.complete"})
            await receive()
            await send({"type": "lifespan.shutdown.complete"})
            return

        async def begin(status, mime=b"application/json"):
            await send({"type": "http.response.start", "status": status,
                        "headers": [(b"content-type", mime), (b"x-accel-buffering", b"no")]})

        async def reply(status, value=None):
            await begin(status)
            await send({"type": "http.response.body", "body": json.dumps(value).encode()})

        if scope["method"] == "GET" and scope["path"] == "/health":
            return await reply(200, {"artifact": plan["artifact"], "control": True, "config": config})
        expected = "/v1/images/generations" if engine == "comfyui" else "/v1/chat/completions"
        if scope["method"] != "POST" or scope["path"] != expected:
            return await reply(404)
        data = bytearray()
        while True:
            msg = await receive()
            if msg["type"] == "http.disconnect":
                return
            data.extend(msg.get("body", b""))
            if len(data) > 4 << 20:
                return await reply(413)
            if not msg.get("more_body"):
                break
        try:
            body = json.loads(data)
            if not isinstance(body, dict):
                raise ValueError
        except ValueError:
            return await reply(400)
        if "urls" in body:
            if body.get("artifact") != plan["artifact"] or not body.get("request_id"):
                return await reply(409)
            call = await Worker().run_job.spawn.aio(body)
            return await reply(202, {"id": body["request_id"], "handle": call.object_id})
        if engine != "vllm" or body.get("model") != plan["model"] or not isinstance(body.get("messages"), list):
            return await reply(400)
        started = False
        async for chunk in Worker().text.remote_gen.aio(body):
            if not started:
                await begin(200, b"text/event-stream" if body.get("stream") else b"application/json")
                started = True
            await send({"type": "http.response.body", "body": chunk, "more_body": True})
        if not started:
            return await reply(502)
        await send({"type": "http.response.body", "body": b""})
    return app
