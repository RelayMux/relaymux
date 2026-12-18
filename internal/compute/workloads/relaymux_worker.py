"""Private worker for a single reviewed runtime, with revision-scoped HTTP routes."""
import asyncio
import base64
import copy
import hashlib
import hmac
import json
import math
import os
import re
import secrets
import time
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


async def generate(client, graph, output):
    # SaveImage caches filenames after the file is collected. Invalidate only this
    # output node once per accepted job, including across revisions on a shared Pod.
    graph[output]["inputs"]["filename_prefix"] = "relaymux_" + secrets.token_hex(12)
    result = await client.post("/prompt", json={"prompt": graph})
    pid = result.raise_for_status().json()["prompt_id"]
    if not REQUEST.fullmatch(pid):
        raise ValueError("invalid prompt ID")
    async with asyncio.timeout(480):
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
                await client.post("/history", json={"delete": [pid]})
                (Path("/opt/ComfyUI/output") / name).unlink(missing_ok=True)
                return {"image": {"mime_type": "image/png", "b64_json": base64.b64encode(raw).decode()}}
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


class Revision:
    def __init__(self, plan, secret, client, lock):
        self.plan, self.secret, self.client, self.lock = plan, secret, client, lock
        self.jobs = {}
        self.tasks = set()

    async def run(self, key, graph):
        try:
            async with self.lock:
                result = await generate(self.client, graph, self.plan["workflow"]["output"])
            job = {"status": "completed", "result": result}
        except Exception:
            job = {"status": "failed", "error": {"code": "inference_failed"}}
        self.jobs[key] = (time.monotonic(), job)

    def submit(self, body):
        key = body.pop("request_id", "")
        if not isinstance(key, str) or not REQUEST.fullmatch(key):
            raise HTTPException(400, "request ID required")
        graph = mapped_graph(self.plan, body)
        now = time.monotonic()
        for old in list(self.jobs):
            if now - self.jobs[old][0] > 900:
                del self.jobs[old]
        if key not in self.jobs:
            if len(self.jobs) >= 128 or len(self.tasks) >= 4:
                raise HTTPException(429, "worker busy")
            self.jobs[key] = (now, {"status": "in_progress"})
            task = asyncio.create_task(self.run(key, graph))
            self.tasks.add(task)
            task.add_done_callback(self.tasks.discard)
        return JSONResponse({"id": key}, status_code=202)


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
                app.state.weights = weights
                app.state.client = client
                if static:
                    plan = decode_plan(static, engine)
                    if not plan["weights"].items() <= weights.items():
                        raise ValueError("weights differ from plan")
                    revisions["default"] = Revision(plan, None, client, lock)
                yield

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
            if revision in revisions and revisions[revision].tasks:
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
        if path.startswith("v1/image-jobs/") and request.method == "GET":
            key = path.split("/")[-1]
            if key not in rev.jobs:
                raise HTTPException(404)
            return rev.jobs[key][1]
        if request.method != "POST":
            raise HTTPException(404)
        body = await request.json()
        if not isinstance(body, dict) or body.pop("model", None) != rev.plan["model"]:
            raise HTTPException(400, "invalid model")
        if path == "v1/chat/completions" and engine == "vllm":
            return await chat(rev.client, body, rev.plan["model"])
        if path == "v1/images/generations" and engine == "comfyui":
            return rev.submit(body)
        raise HTTPException(404)
    return app


if __name__ == "__main__":
    import uvicorn
    uvicorn.run(create_app(), host="0.0.0.0", port=8000, access_log=False)
