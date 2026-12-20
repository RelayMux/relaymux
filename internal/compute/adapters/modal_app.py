"""Fixed ASGI entrypoint. The image and the JSON plan come from the signed-off build."""
import asyncio
import base64
import json
import os
from pathlib import Path
import re
import time

import modal

settings = {key: os.environ[key] for key in ("RELAYMUX_APP_NAME", "RM_IMAGE", "RM_PLAN",
                                             "RM_VOLUME", "RM_ENGINE", "RM_MANIFEST")}
layouts = ("RM_ARCHIVE", "RM_IMAGE_RUNTIME")
settings.update({k: os.environ[k] for k in layouts if os.environ.get(k)})
settings["RM_CACHE_ROOT"] = "/rm-volume"
plan = json.loads(base64.b64decode(settings["RM_PLAN"], validate=True))
config = plan["config"]
mode = config["snapshot_mode"]
engine = settings["RM_ENGINE"]
portable = engine not in ("comfyui", "vllm") and "endpoint" in plan
tier = plan.get("tier")
gpu = os.environ.get("RM_GPU", "L4")
if "RM_GPU" in os.environ:
    settings["RM_GPU"] = gpu
if portable and (mode == "gpu" or tier is not None and mode == "cpu"):
    settings["PYTORCH_CUDA_ALLOC_CONF"] = "expandable_segments:False"
    settings["PYTORCH_ALLOC_CONF"] = "expandable_segments:False"
if tier is not None:
    if (tier not in ("lite", "highspeed", "pro") or gpu != "RTX-PRO-6000"
            or config["idle_seconds"] != 2 or plan.get("pipeline") is not True):
        raise ValueError("invalid H3 deployment policy")
    settings.update(RM_H3_TIER=tier, RM_H3_SNAPSHOT=mode)
if (mode not in ("off", "cpu", "gpu") or config["min_workers"] != 0 or config["max_workers"] != 1
        or config["concurrency"] != 1 or not 2 <= config["idle_seconds"] <= 1800
        or plan["engine"] != engine or not settings["RM_VOLUME"]
        or len(settings.keys() & set(layouts)) != 1
        or ("RM_IMAGE_RUNTIME" in settings and engine != "comfyui" and not portable)
        or (portable and "RM_IMAGE_RUNTIME" not in settings)
        or not re.fullmatch(r".+@sha256:[a-f0-9]{64}", settings["RM_IMAGE"])
        or any(not re.fullmatch("[a-f0-9]{64}", settings[k]) for k in (*layouts, "RM_MANIFEST") if k in settings)):
    raise ValueError("invalid startup policy")
mounts = {"/rm-volume": modal.Volume.from_name(settings["RM_VOLUME"], create_if_missing=False).read_only()}
app = modal.App(settings["RELAYMUX_APP_NAME"], secrets=[modal.Secret.from_dict(settings)])
# Resolve the reference only at image pull time. Never attach registry credentials to the function.
pull_name = os.environ.get("RM_PULL_SECRET")
pull = modal.Secret.from_name(pull_name, required_keys=["REGISTRY_USERNAME", "REGISTRY_PASSWORD"]) if pull_name else None
image = modal.Image.from_registry(settings["RM_IMAGE"], secret=pull).entrypoint([])


VOLUME_PARENT = Path("/__modal/volumes")


def modal_volume_root():
    try:
        root = Path("/rm-volume").resolve(strict=True)
        direct = root == Path("/rm-volume")
        if not direct and (root.parent != VOLUME_PARENT or not re.fullmatch(r"[A-Za-z0-9_.-]+", root.name)):
            raise ValueError("unexpected Modal volume parent or name")
        if not root.is_dir() or root.is_symlink():
            raise ValueError("invalid Modal volume mount directory")
        if os.path.ismount(root):
            return root
        if direct:
            raise ValueError("unverified direct Modal volume ismount=False")
        # Volume v2 shares a 9p mount. Read-only access is enforced per volume by the server.
        parent_mounted = os.path.ismount(root.parent)
        if parent_mounted and os.stat(root).st_dev == os.stat(root.parent).st_dev:
            return root
        raise ValueError(f"unverified Modal volume ismount=False parent_ismount={parent_mounted}")
    except (OSError, RuntimeError):
        raise ValueError("cannot inspect Modal volume mount") from None


gpu_options = dict(image=image, volumes=mounts, gpu=gpu, timeout=750, startup_timeout=900,
                   min_containers=0, buffer_containers=0, max_containers=1,
                   scaledown_window=config["idle_seconds"], enable_memory_snapshot=mode != "off")
if mode == "gpu":
    gpu_options["experimental_options"] = {"enable_gpu_snapshot": True}
if portable:
    gib = 1 << 30
    gpu_options["ephemeral_disk"] = 1024 * (20 + (plan["weight_bytes"] + gib - 1) // gib)
    if "memory_mib" in plan:
        gpu_options["memory"] = plan["memory_mib"]
        gpu_options["timeout"] = max(750, plan["job_timeout"] + 30)
    else:
        gpu_options["memory"] = {"lokarts-cv-onnx": 8192, "seedvr2-upscale": 16384,
                                 "qwen-image-layered": 73728, "ming-image-design-layer": 98304}[engine]


def trace(stage, started, **fields):
    print(json.dumps(dict(stage=stage, elapsed_ms=round((time.monotonic()-started)*1000),
                          mode=mode, artifact=plan["artifact"], container=os.getenv("MODAL_TASK_ID", "unknown"),
                          **fields)), flush=True)


def trace_version():
    # Earlier archive images predate the trace keyword on all three entry points.
    import prepared
    version = getattr(prepared, "EXECUTION_TRACE_VERSION", 0)
    if version == 0 and "RM_ARCHIVE" in settings:
        return 0
    if version not in (1, 2):
        raise ValueError("incompatible worker trace version")
    return version


def trace_options():
    return {"trace": trace} if trace_version() else {}


def activate():
    root = modal_volume_root()
    activate_runtime(root, **trace_options())
    from runtime_boot import CHECKSUMS, prepare
    prepare(engine)
    if tier is not None:
        from prepared import PORTABLE
        if (PORTABLE[engine].get("tier") != tier or os.environ.get("RM_H3_TIER") != tier
                or os.environ.get("RM_H3_SNAPSHOT") != mode or os.environ.get("RM_GPU") != gpu
                or (mode != "off" and os.environ.get("PYTORCH_CUDA_ALLOC_CONF") != "expandable_segments:False")):
            raise ValueError("H3 settings drift")
    if portable:
        from prepared import weights
        expected = weights(engine)
    else:
        expected = CHECKSUMS[engine]
    if plan["weights"] != expected:
        raise ValueError("weight identity mismatch")
    return root


@app.cls(**gpu_options)
class Worker:
    process = None
    runtime = None

    async def load(self, before_start=None):
        if portable:
            from runtime_boot import load_portable
            start = time.monotonic()
            if self.runtime is None:
                self.runtime = await asyncio.to_thread(load_portable, engine)
            elif tier is not None:
                await asyncio.to_thread(self.runtime.revalidate)
            self.lock = asyncio.Lock()
            trace("engine_ready", start)
            return
        from runtime_boot import initialize
        start = time.monotonic()
        options = trace_options()
        if before_start is not None:
            options["before_start"] = before_start
        self.process, stage = await initialize(engine, self.process, **options)
        if not options and stage == "engine_retained":
            stage = "engine_unknown"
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
            if root != self.root and (root.parent != VOLUME_PARENT or not Path("/rm-volume").is_symlink()):
                raise ValueError("stale snapshot: root")
            if plan["artifact"] != self.artifact:
                raise ValueError("stale snapshot: artifact")
            if any(os.environ.get(k, "") != settings.get(k, "") for k in settings.keys() | set(layouts)):
                raise ValueError("stale snapshot: env")
            prepare(engine)
            if mode == "gpu" and self.process is not None and trace_version() >= 2:
                populate(root, FILES[engine], engine, verify_only=True, check_digest=False)
                trace("revalidated", start, verify="stat")
                await self.load(before_start=lambda: populate(root, FILES[engine], engine, verify_only=True))
                return
            populate(root, FILES[engine], engine, verify_only=True)
            trace("revalidated", start, verify="sha256")
            await self.load()

    @modal.exit()
    def shutdown(self):
        from runtime_boot import stop
        stop(self.process)
        close = getattr(self.runtime, "close", None)
        if close is not None:
            close()

    @modal.method()
    async def run_job(self, envelope):
        import httpx
        from relaymux_worker import LOCAL, Revision
        async with httpx.AsyncClient(base_url=LOCAL, trust_env=False, timeout=115) as client:
            if portable:
                await Revision(plan, None, client, self.lock, self.runtime).submit(
                    envelope, limit=plan.get("job_timeout", 720), **trace_options())
            else:
                await Revision(plan, None, client, asyncio.Lock()).submit(envelope, **trace_options())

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
        expected = plan["endpoint"] if portable else "/v1/images/generations" if engine == "comfyui" else "/v1/chat/completions"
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
