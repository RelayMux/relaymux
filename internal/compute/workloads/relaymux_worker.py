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
import time
import delivery
from contextlib import asynccontextmanager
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


async def generate(client, graph, output, finish=None, *, trace=None, request_id=None):
    started = time.monotonic()
    # SaveImage caches filenames after the file is collected. Invalidate only this
    # output node once per accepted job, including across revisions on a shared Pod.
    graph[output]["inputs"]["filename_prefix"] = "relaymux_" + secrets.token_hex(12)
    result = await client.post("/prompt", json={"prompt": graph})
    pid = result.raise_for_status().json()["prompt_id"]
    if not REQUEST.fullmatch(pid):
        raise ValueError("invalid prompt ID")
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
        await generate(client, graph, flow["output"], trace=trace)
    else:
        await chat(client, {"messages": [{"role": "user", "content": "ready"}], "max_tokens": 1}, "qwen2.5-0.5b")


class Revision:
    def __init__(self, plan, secret, client, lock):
        self.plan, self.secret, self.client, self.lock = plan, secret, client, lock
        self.active = 0

    async def submit(self, envelope, limit=720, *, trace=None):
        body = delivery.decode(self.plan, envelope)
        graph = None
        if self.plan["engine"] == "comfyui":
            graph = mapped_graph(self.plan, body)
        elif not envelope["trial"] or body.get("stream"):
            raise HTTPException(400, "invalid trial")

        async def infer(finish):
            async with self.lock:
                if graph is not None:
                    await generate(self.client, graph, self.plan["workflow"]["output"], finish,
                                   trace=trace, request_id=envelope["request_id"])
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


def create_app():
    from runtime_boot import launch
    engine = os.environ["RM_ENGINE"]
    control = os.environ.get("RM_CONTROL")
    static = os.environ.get("RM_PLAN")
    if bool(control) == bool(static):
        raise ValueError("choose exactly one registration mechanism")
    revisions = {}
    lock = asyncio.Lock()

    @asynccontextmanager
    async def lifespan(app):
        async with httpx.AsyncClient(base_url=LOCAL, trust_env=False, timeout=115) as client:
            async with launch(engine, client) as weights:
                async with asyncio.timeout(150):
                    await warmup(engine, client)
                app.state.weights = weights
                app.state.client = client
                if static:
                    plan = decode_plan(static, engine)
                    if not plan["weights"].items() <= weights.items():
                        raise ValueError("weights differ from plan")
                    revisions["default"] = Revision(plan, None, client, lock)
                import readiness
                readiness.mark_ready()
                try:
                    yield
                finally:
                    readiness.ready.clear()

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
            revisions.setdefault(revision, Revision(plan, body["secret"], app.state.client, lock))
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
            ready = await rev.client.get("/system_stats" if engine == "comfyui" else "/health")
            ready.raise_for_status()
            return {"blueprint": rev.plan["blueprint"], "runtime": rev.plan["runtime"]}
        if request.method != "POST":
            raise HTTPException(404)
        body = await request.json()
        if path == "v1/images/generations" and engine == "comfyui":
            return await rev.submit(body, limit=285 if static else 720)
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
