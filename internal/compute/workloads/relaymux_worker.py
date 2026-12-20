"""Private worker for a single reviewed runtime, with revision-scoped HTTP routes."""
import asyncio
import base64
import copy
import hashlib
import hmac
import io
import json
import math
import os
import re
import secrets
import tempfile
import time
import delivery
from runners import RUNNERS
from runners.flashvsr import MediaRunner
from runners.pipeline import scoped_media_url, upload_media
from contextlib import asynccontextmanager, suppress
from pathlib import Path

import httpx
from fastapi import FastAPI, HTTPException, Request
from fastapi.responses import JSONResponse, StreamingResponse

LOCAL = "http://127.0.0.1:8188"
REV = re.compile(r"rm-[a-f0-9]{24}")
REQUEST = re.compile(r"[A-Za-z0-9_-]{1,128}")


def decode_plan(encoded, engine):
    plan = json.loads(base64.b64decode(encoded, validate=True))
    if plan["engine"] != engine or not plan["weights"]:
        raise ValueError("incompatible runtime")
    if engine in RUNNERS:
        from prepared import PORTABLE, weights
        spec = PORTABLE[engine]
        if (plan.get("endpoint") != spec["endpoint"] or plan["model"] != spec["model"]
                or plan["weights"] != weights(engine)):
            raise ValueError("portable plan drift")
        if spec.get("modality") and (plan.get("job_timeout") != spec["timeout"] or plan.get("memory_mib") != spec["memory_mib"]
                or spec.get("snapshot_disabled") and plan["config"].get("snapshot_mode", "off") not in ("", "off")):
            raise ValueError("portable media plan drift")
        if spec.get("pipeline") and plan.get("pipeline") is not True:
            raise ValueError("required CPU pipeline missing from the plan")
        if spec.get("tier"):
            config = plan["config"]
            if (plan.get("tier") != spec["tier"] or config.get("idle_seconds") != 2 or config.get("min_workers") != 0
                    or config.get("max_workers") != 1 or config.get("concurrency") != 1):
                raise ValueError("H3 tier or capacity drift")
    return plan


def require(request, secret):
    if not secret or not hmac.compare_digest(request.headers.get("authorization", "").encode(),
                                           ("Bearer " + secret).encode()):
        raise HTTPException(403, "denied")


def mapped_graph(plan, values):
    workflow = plan["workflow"]
    graph = copy.deepcopy(workflow["graph"])
    fields = workflow["fields"]
    if set(values) - fields.keys():
        raise HTTPException(400, "unpublished parameter")
    for name, f in fields.items():
        value = values.get(name, f.get("default"))
        if f["type"] == "string":
            if not isinstance(value, str) or "://" in value or "\0" in value:
                raise HTTPException(400, "invalid text")
            n = len(value)
        elif f["type"] in ("integer", "number"):
            if type(value) not in (int, float) or not math.isfinite(value):
                raise HTTPException(400, "invalid number")
            if f["type"] == "integer" and type(value) is not int:
                raise HTTPException(400, "invalid integer")
            if f["param"] in ("width", "height") and value % 8:
                raise HTTPException(400, "invalid dimension")
            n = value
        else:
            raise HTTPException(400, "unknown type")
        if not f["min"] <= n <= f["max"]:
            raise HTTPException(400, "out of range")
        graph[f["node"]]["inputs"][f["param"]] = value
    return graph


def execution_evidence(row, pid, graph, output):
    """Only infer execution on the requested, successful, uncached dependency path."""
    unknown = dict(checkpoint_cached="unknown", sampled="unknown", decoded="unknown")
    try:
        status = row["status"]
        prompt = row["prompt"]
        if (status["status_str"] != "success" or status["completed"] is not True
                or prompt[1] != pid or prompt[2] != graph or prompt[4] != [output]):
            return unknown
        messages = status["messages"]
        if ([name for name, _ in messages] != ["execution_start", "execution_cached", "execution_success"]
                or any(data["prompt_id"] != pid for _, data in messages)):
            return unknown
        nodes = messages[1][1]["nodes"]
        if not isinstance(nodes, list) or len(set(nodes)) != len(nodes) or not set(nodes) <= graph.keys():
            return unknown
        # The reviewed graph is acyclic. A cached downstream node can skip all its ancestors.
        path = [output]
        node = graph[output]["inputs"]["images"][0]
        while graph[node]["class_type"] == "ImageScale":
            if node in path:
                return unknown
            path.append(node)
            node = graph[node]["inputs"]["image"][0]
        decoder = graph[node]
        sampler = decoder["inputs"]["samples"][0]
        loader = graph[sampler]["inputs"]["model"][0]
        if (decoder["class_type"] != "VAEDecode" or graph[sampler]["class_type"] != "KSampler"
                or graph[loader]["class_type"] != "CheckpointLoaderSimple"
                or decoder["inputs"]["vae"][0] != loader):
            return unknown
        decoded = not set(nodes).intersection(path + [node])
        return dict(checkpoint_cached=loader in nodes, sampled=decoded and sampler not in nodes, decoded=decoded)
    except (KeyError, IndexError, TypeError, ValueError):
        return unknown


class WarmupProgress:
    """Log bounded node timings for the startup prompt without logging ComfyUI payloads."""

    def __init__(self, graph, trace):
        self.graph, self.trace = graph, trace
        self.started = self.changed = self.queue_at = time.monotonic()
        self.client_id = secrets.token_hex(16)
        self.pid = None
        self.ready = asyncio.Event()
        self.phase = "submit"

    def accepted(self, pid):
        self.pid = pid
        self.advance("accepted")
        self.ready.set()

    def advance(self, phase):
        self.trace("warmup_diagnostic", self.changed, phase=self.phase, next_phase=phase)
        self.phase, self.changed = phase, time.monotonic()

    async def watch(self, socket):
        await self.ready.wait()
        phases = {"CheckpointLoaderSimple": "checkpoint", "KSampler": "sample", "VAEDecode": "decode",
                  "CLIPTextEncode": "encode", "EmptyLatentImage": "latent", "SaveImage": "save"}
        async for event in socket:
            if not isinstance(event.data, str):
                continue
            try:
                row = json.loads(event.data)
                kind, data = row["type"], row["data"]
                if data.get("prompt_id") != self.pid:
                    continue
                if kind == "executing":
                    node = data["node"]
                    self.advance("history" if node is None else phases.get(self.graph[node]["class_type"], "other"))
                elif kind in ("execution_error", "execution_interrupted"):
                    self.trace("warmup_diagnostic", self.changed, phase=self.phase, outcome="engine_error")
            except (KeyError, AttributeError, TypeError, ValueError):
                continue

    async def queue(self, client):
        if time.monotonic() < self.queue_at:
            return
        self.queue_at = time.monotonic() + 10
        state = "unavailable"
        try:
            data = (await client.get("/queue", timeout=2)).raise_for_status().json()
            running, pending = (data[k] for k in ("queue_running", "queue_pending"))
            state = "history_pending"
            if any(row[1] == self.pid for row in running):
                state = "running"
            elif any(row[1] == self.pid for row in pending):
                state = "queued"
        except (httpx.HTTPError, ValueError, KeyError, TypeError, IndexError):
            pass
        self.trace("warmup_diagnostic", self.changed, phase=self.phase, queue=state)


async def generate(client, graph, output, finish=None, *, trace=None, request_id=None, progress=None):
    started = time.monotonic()
    # SaveImage caches filenames after the file is collected. Invalidate only this
    # output node once per accepted job, including across revisions on a shared Pod.
    graph[output]["inputs"]["filename_prefix"] = "relaymux_" + secrets.token_hex(12)
    payload = {"prompt": graph}
    if progress:
        payload["client_id"] = progress.client_id
    result = await client.post("/prompt", json=payload)
    pid = result.raise_for_status().json()["prompt_id"]
    if not REQUEST.fullmatch(pid):
        raise ValueError("invalid prompt ID")
    if progress:
        progress.accepted(pid)
    async with asyncio.timeout(660):
        while True:
            history = await client.get("/history/" + pid)
            row = history.raise_for_status().json().get(pid)
            if row:
                if row.get("status", {}).get("status_str") == "error":
                    raise ValueError("execution failed")
                images = row["outputs"][output]["images"]
                if len(images) != 1 or images[0]["type"] != "output":
                    raise ValueError("unexpected output")
                name = images[0]["filename"]
                if not re.fullmatch(r"[A-Za-z0-9_.-]+\.png", name):
                    raise ValueError("invalid file")
                reply = await client.get("/view", params={"filename": name, "type": "output"})
                raw = reply.raise_for_status().content
                if len(raw) > 10 << 20 or not raw.startswith(b"\x89PNG\r\n\x1a\n"):
                    raise ValueError("invalid output")
                if trace:
                    evidence = execution_evidence(row, pid, graph, output)
                    if not name.startswith(graph[output]["inputs"]["filename_prefix"] + "_"):
                        raise ValueError("output identity mismatch")
                    if request_id is None:
                        from PIL import Image
                        with Image.open(io.BytesIO(raw), formats=["PNG"]) as image:
                            status = row.get("status", {})
                            if (image.size != (256, 256) or status.get("completed") is not True
                                    or status.get("status_str") != "success"):
                                raise ValueError("invalid warmup")
                            image.load()
                        trace("warmup_graph", started, **evidence)
                    else:
                        trace("generation", started, **evidence, png_sha256=hashlib.sha256(raw).hexdigest(),
                              output_hash=hashlib.sha256(name.encode()).hexdigest(),
                              request_hash=hashlib.sha256(request_id.encode()).hexdigest())
                result = {"image": {"mime_type": "image/png", "b64_json": base64.b64encode(raw).decode()}}
                if finish:
                    await finish(result)
                (await client.post("/history", json={"delete": [pid]})).raise_for_status()
                (Path("/opt/ComfyUI/output") / name).unlink(missing_ok=not trace or request_id is not None)
                if trace and request_id is None:
                    queue = (await client.get("/queue")).raise_for_status().json()
                    if (queue.get("queue_running") != [] or queue.get("queue_pending") != []
                            or (await client.get("/history/" + pid)).raise_for_status().json() != {}):
                        raise ValueError("warmup not drained")
                return result
            if progress:
                await progress.queue(client)
            await asyncio.sleep(.5)


async def chat(client, body, model):
    allowed = {"model", "messages", "stream", "temperature", "max_tokens", "top_p",
               "seed", "stop", "stream_options", "frequency_penalty", "presence_penalty"}
    if (body.keys() - allowed or not isinstance(body.get("messages"), list)
            or type(body.get("stream", False)) is not bool):
        raise HTTPException(400, "invalid chat options")
    for m in body["messages"]:
        if (not isinstance(m, dict) or set(m) != {"role", "content"} or
                not isinstance(m["content"], str) or m["role"] not in ("user", "system", "assistant")):
            raise HTTPException(400, "only text messages are enabled")
    body["model"] = model
    if body.get("stream"):
        body["stream_options"] = {"include_usage": True}
    req = client.build_request("POST", "/v1/chat/completions", json=body)
    response = await client.send(req, stream=True)
    if response.status_code != 200:
        await response.aclose()
        raise HTTPException(502, "text inference failed")
    if not body.get("stream"):
        try:
            return JSONResponse(json.loads(await response.aread()))
        finally:
            await response.aclose()

    async def chunks():
        try:
            async for data in response.aiter_bytes():
                yield data
        finally:
            await response.aclose()
    return StreamingResponse(chunks(), media_type="text/event-stream",
                             headers={"X-Accel-Buffering": "no", "Cache-Control": "no-cache"})


async def warmup(engine, client, trace=None):
    if engine == "comfyui":
        flow = json.loads(Path(__file__).with_name("sdxl.json").read_bytes())
        graph = mapped_graph({"workflow": flow}, {"prompt": "warmup", "width": 256, "height": 256})
        if trace and os.getenv("RM_CACHE_ROOT") == "/runpod-volume":
            await runpod_warmup(client, graph, flow["output"], trace)
        else:
            await generate(client, graph, flow["output"], trace=trace)
    else:
        await chat(client, {"messages": [{"role": "user", "content": "ready"}], "max_tokens": 1}, "qwen2.5-0.5b")


async def runpod_warmup(client, graph, output, trace):
    import aiohttp

    progress = WarmupProgress(graph, trace)
    task = None
    async with aiohttp.ClientSession(trust_env=False) as session:
        try:
            async with asyncio.timeout(2):
                socket = await session.ws_connect(LOCAL + "/ws", params={"clientId": progress.client_id})
            task = asyncio.create_task(progress.watch(socket))
        except (aiohttp.ClientError, TimeoutError):
            trace("warmup_diagnostic", progress.started, phase="submit", outcome="observer_unavailable")
        try:
            await generate(client, graph, output, trace=trace, progress=progress)
        except asyncio.CancelledError:
            trace("warmup_diagnostic", progress.changed, phase=progress.phase, outcome="cancelled")
            raise
        except (httpx.HTTPError, TimeoutError, ValueError):
            trace("warmup_diagnostic", progress.changed, phase=progress.phase, outcome="failed")
            raise
        finally:
            if task is not None:
                task.cancel()
                with suppress(asyncio.CancelledError, aiohttp.ClientError):
                    await task


class Revision:
    def __init__(self, plan, secret, client, lock, runtime=None):
        self.plan, self.secret, self.client, self.lock = plan, secret, client, lock
        self.active = 0
        self.runtime = runtime

    async def submit(self, envelope, limit=720, *, trace=None):
        body = delivery.decode(self.plan, envelope)
        graph = None
        if self.plan["engine"] == "comfyui":
            graph = mapped_graph(self.plan, body)
        elif self.runtime is not None:
            try:
                self.runtime.validate_inputs(body)
                if isinstance(self.runtime, MediaRunner):
                    media_url = scoped_media_url(envelope)
            except ValueError:
                raise HTTPException(400, "invalid model inputs") from None
        elif not envelope["trial"] or body.get("stream"):
            raise HTTPException(400, "invalid trial")

        async def infer(finish):
            async with self.lock:
                if graph is not None:
                    await generate(self.client, graph, self.plan["workflow"]["output"], finish,
                                   trace=trace, request_id=envelope["request_id"])
                elif self.runtime is not None:
                    if isinstance(self.runtime, MediaRunner):
                        remaining = min(limit, envelope["deadline"] - time.time() - 30)
                        with tempfile.TemporaryDirectory(prefix="portable-result-") as directory:
                            path = Path(directory) / "result"
                            summary = await wait_native(self.runtime.render_job, body, path, remaining)
                            await finish(await upload_media(media_url, path, summary))
                    else:
                        result = await wait_native(lambda: json.loads(b"".join(self.runtime.infer(body))))
                        await finish(result)
                else:
                    reply = await chat(self.client, body, self.plan["model"])
                    await finish({"text": json.loads(reply.body)["choices"][0]["message"]["content"]})

        if self.active or self.lock.locked():
            raise HTTPException(429, "worker busy", headers={"X-Execution-State": "unclaimed"})
        self.active += 1
        try:
            await delivery.execute(envelope, infer, limit)
            return JSONResponse({"id": envelope["request_id"], "handle": envelope["key"]}, status_code=202)
        finally:
            self.active -= 1


async def wait_native(fn, *args):
    task = asyncio.create_task(asyncio.to_thread(fn, *args))
    try:
        return await asyncio.shield(task)
    except asyncio.CancelledError:
        # Keep the worker lock and job directory until native code has stopped.
        with suppress(ValueError):
            await task
        raise


def create_app():
    import readiness
    from runtime_boot import launch, load_portable
    engine = os.environ["RM_ENGINE"]
    control = os.environ.get("RM_CONTROL")
    static = os.environ.get("RM_PLAN")
    trace = readiness.trace if static or os.getenv("PORT_HEALTH") == "8001" else None
    if bool(control) == bool(static):
        raise ValueError("choose exactly one registration mechanism")
    revisions = {}
    lock = asyncio.Lock()

    @asynccontextmanager
    async def boot(client):
        if engine in RUNNERS:
            from prepared import weights
            yield weights(engine), await asyncio.to_thread(load_portable, engine)
        else:
            async with launch(engine, client) as weights:
                yield weights, None

    @asynccontextmanager
    async def lifespan(app):
        async with httpx.AsyncClient(base_url=LOCAL, trust_env=False, timeout=115) as client:
            started = time.monotonic()
            async with boot(client) as (weights, runtime):
                if trace:
                    trace("engine_ready", started)
                warm = time.monotonic()
                if runtime is None:
                    async with asyncio.timeout(150):
                        await warmup(engine, client, trace)
                    if trace:
                        trace("warmup", warm)
                app.state.weights = weights
                app.state.client = client
                app.state.runtime = runtime
                if static:
                    plan = decode_plan(static, engine)
                    if not plan["weights"].items() <= weights.items():
                        raise ValueError("weights differ from plan")
                    revisions["default"] = Revision(plan, None, client, lock, runtime)
                readiness.mark_ready()
                try:
                    yield
                finally:
                    readiness.ready.clear()
                    close = getattr(runtime, "close", None)
                    if close is not None:
                        await asyncio.to_thread(close)

    app = FastAPI(lifespan=lifespan, docs_url=None, redoc_url=None, openapi_url=None)

    @app.get("/ping")
    async def ping():
        return {"ready": True}

    @app.api_route("/control/{revision}", methods=["GET", "PUT", "DELETE"])
    async def manage(request: Request, revision: str):
        require(request, control)
        if not REV.fullmatch(revision):
            raise HTTPException(400, "bad revision")
        if request.method == "PUT":
            body = await request.json()
            plan = decode_plan(body["plan"], engine)
            prev = revisions.get(revision)
            if (not plan["weights"].items() <= app.state.weights.items() or not body["secret"] or
                    (prev and (prev.secret != body["secret"] or prev.plan != plan))):
                raise HTTPException(409, "conflicting revision")
            revisions.setdefault(revision, Revision(plan, body["secret"], app.state.client, lock, app.state.runtime))
        if request.method == "DELETE":
            if revision in revisions and revisions[revision].active:
                raise HTTPException(409, "busy")
            revisions.pop(revision, None)
        return {"revision": revision, "state": "active" if revision in revisions else "absent"}

    @app.api_route("/{path:path}", methods=["GET", "POST"])
    async def serve(request: Request, path: str):
        name = "default"
        if control:
            parts = path.split("/", 2)
            if len(parts) != 3 or parts[0] != "r":
                raise HTTPException(404)
            _, name, path = parts
        rev = revisions.get(name)
        if not rev:
            raise HTTPException(404)
        if control:
            require(request, rev.secret)
        # Single-revision images are behind mandatory platform edge authentication.
        if path == "health" and request.method == "GET":
            if rev.runtime is None:
                ready = await rev.client.get("/system_stats" if engine == "comfyui" else "/health")
                ready.raise_for_status()
            return {"blueprint": rev.plan["blueprint"], "runtime": rev.plan["runtime"]}
        if request.method != "POST":
            raise HTTPException(404)
        body = await request.json()
        if path == "v1/images/generations" and engine == "comfyui":
            return await rev.submit(body, limit=285 if static else 720, trace=trace)
        if rev.runtime is not None and "/" + path == rev.plan["endpoint"]:
            return await rev.submit(body, limit=285 if static else 720, trace=trace)
        if isinstance(body, dict) and "urls" in body and path == "v1/chat/completions" and engine == "vllm":
            return await rev.submit(body, limit=285 if static else 720)
        if not isinstance(body, dict) or body.pop("model", None) != rev.plan["model"]:
            raise HTTPException(400, "invalid model")
        if path == "v1/chat/completions" and engine == "vllm":
            return await chat(rev.client, body, rev.plan["model"])
        raise HTTPException(404)
    return app


if __name__ == "__main__":
    import uvicorn
    uvicorn.run(create_app(), host="0.0.0.0", port=8000, access_log=False)
