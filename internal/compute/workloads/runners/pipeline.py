"""CPU-only orchestration. Logical adapters own deployment and release of GPU leases."""
import asyncio
import base64
import binascii
from contextlib import asynccontextmanager, suppress
from dataclasses import dataclass
import hashlib
import hmac
import json
import os
from pathlib import Path
import re
import tempfile
import time
from urllib.parse import parse_qs, urlsplit

import httpx
from fastapi import FastAPI, HTTPException, Request
from fastapi.responses import JSONResponse

from delivery import Jobs, decode


H3 = frozenset({"minimax-h3-lite", "minimax-h3-highspeed", "minimax-h3"})
PIPELINES = H3 | {"yue2"}
SERVICES = PIPELINES | {"flashvsr-video", "sheetsage2"}
ID = re.compile(r"[a-zA-Z0-9_-]{1,128}")
HASH = re.compile(r"[a-f0-9]{64}")
MAX_MEDIA = 128 << 20
MAX_REFERENCE = 2 << 20
MAX_SCORE = 32000
MAX_ENVELOPE = 4 << 20


class PipelineFailed(ValueError):
    pass


class ReferenceProcessingFailed(PipelineFailed):
    pass


def remaining(deadline, cap):
    seconds = min(cap, deadline - time.time())
    if seconds <= 0:
        raise TimeoutError("pipeline deadline exceeded")
    return seconds


def valid_score(value):
    if type(value) is not str or not 0 < len(value) <= MAX_SCORE or "\0" in value:
        raise ValueError("invalid ABC score")
    lines = value.strip().splitlines()
    if (not any(line.startswith("K:") and line[2:].strip() for line in lines)
            or not any("|" in line and re.search("[A-Ga-gz]", line.rstrip("|"))
                       for line in lines if line and not re.match(r"[A-Za-z]:|%", line))
            or any(line.lstrip().startswith("%%") for line in lines)):
        raise ValueError("invalid ABC score")
    return value.strip()


def reference_audio(value):
    if not isinstance(value, str) or not value or len(value) > (MAX_REFERENCE * 4 // 3) + 128:
        raise ValueError("invalid reference audio")
    value = value.strip()
    if value.startswith("data:"):
        label, sep, value = value.partition(",")
        if not sep or not re.fullmatch(r"data:audio/(?:mpeg|mp3|wav|flac|ogg|mp4|x-wav);base64", label):
            raise ValueError("invalid reference audio")
    try:
        audio = base64.b64decode(value, validate=True)
    except binascii.Error:
        raise ValueError("invalid reference audio") from None
    if not 0 < len(audio) <= MAX_REFERENCE:
        raise ValueError("invalid reference audio")
    return base64.b64encode(audio).decode("ascii")


def fetch_reference(url, deadline):
    from .flashvsr import fetch_media

    with tempfile.TemporaryDirectory(prefix="portable-reference-") as private:
        path = Path(private) / "reference"
        cutoff = time.monotonic() + remaining(deadline, 45)
        fetch_media(url, path, deadline=cutoff, maximum=MAX_REFERENCE, allowed_inline=())
        return base64.b64encode(path.read_bytes()).decode("ascii")


def h3_resolution(inputs):
    target = inputs.get("target")
    if target is not None and not isinstance(target, dict):
        raise ValueError("invalid video target")
    if target and target.keys() - {"short_edge", "duration_seconds", "aspect_ratio"}:
        raise ValueError("invalid video target field")
    value = inputs.get("resolution") or inputs.get("size") or (target or {}).get("short_edge") or 768
    if type(value) not in (int, str):
        raise ValueError("invalid video resolution")
    labels = {"480p": 480, "768p": 768, "1080p": 1080, "1440p": 1440, "2k": 1440}
    value = labels.get(str(value).lower(), str(value))
    if str(value) not in ("480", "768", "1080", "1440"):
        raise ValueError("unsupported video resolution")
    return int(value)


@dataclass(frozen=True)
class Blob:
    key: str
    size_bytes: int
    sha256: str

    @classmethod
    def for_stage(cls, value, stage_id):
        if (not isinstance(value, dict) or value.get("key") != stage_id + "/media"
                or type(value.get("size_bytes")) is not int or not 0 < value["size_bytes"] <= MAX_MEDIA
                or not HASH.fullmatch(str(value.get("sha256", "")))):
            raise PipelineFailed("unbound intermediate object")
        return cls(value["key"], value["size_bytes"], value["sha256"])

    def wire(self):
        return {"key": self.key, "size_bytes": self.size_bytes, "sha256": self.sha256}


@dataclass(frozen=True)
class Stage:
    service: str
    id: str
    result: dict
    blob: Blob | None = None


def trusted_https(url):
    if type(url) is not str or len(url) > 512 or not url.isascii() or any(c.isspace() for c in url) or "\\" in url:
        raise ValueError("invalid logical service endpoint")
    parsed = urlsplit(url)
    if (parsed.scheme != "https" or not parsed.hostname or parsed.username is not None or parsed.query
            or parsed.fragment or parsed.port not in (None, 443)
            or not re.fullmatch(r"(?:/[a-zA-Z0-9_-]+)*/?", parsed.path)):
        raise ValueError("invalid logical service endpoint")
    return url.rstrip("/")


@dataclass(frozen=True)
class Binding:
    jobs: str
    jobs_token: str
    lifecycle: str
    lifecycle_token: str

    @classmethod
    def parse(cls, value):
        if not isinstance(value, dict) or set(value) != {"jobs", "jobs_token", "lifecycle", "lifecycle_token"}:
            raise ValueError("incomplete logical service binding")
        for token in (value["jobs_token"], value["lifecycle_token"]):
            if type(token) is not str or not re.fullmatch(r"[A-Za-z0-9._~-]{24,256}", token):
                raise ValueError("invalid logical service credentials")
        if hmac.compare_digest(value["jobs_token"], value["lifecycle_token"]):
            raise ValueError("independent lifecycle authorization required")
        return cls(trusted_https(value["jobs"]), value["jobs_token"],
                   trusted_https(value["lifecycle"]), value["lifecycle_token"])


class LogicalServices:
    """Fixed stage and lifecycle endpoints. Release is verified separately from generation."""

    def __init__(self, client, bindings):
        if not isinstance(bindings, dict) or not bindings or not bindings.keys() <= SERVICES:
            raise ValueError("unknown logical service")
        self.client = client
        self.bindings = {name: Binding.parse(value) for name, value in bindings.items()}

    async def request(self, method, base, token, path, deadline, **kwargs):
        try:
            async with self.client.stream(method, base + path, headers={"Authorization": "Bearer " + token},
                                          timeout=remaining(deadline, 20), **kwargs) as response:
                response.raise_for_status()
                raw = bytearray()
                async for chunk in response.aiter_bytes(16384):
                    remaining(deadline, 20)
                    raw.extend(chunk)
                    if len(raw) > 128 << 10:
                        raise PipelineFailed("invalid logical service response")
                data = json.loads(raw)
                if type(data) is not dict:
                    raise PipelineFailed("invalid logical service response")
                return data
        except (httpx.HTTPError, ValueError, TimeoutError):
            raise PipelineFailed("logical service unavailable") from None

    async def run(self, ref, stage_id, payload, deadline, source=None):
        if ref not in self.bindings or not HASH.fullmatch(stage_id):
            raise PipelineFailed("logical service is unavailable")
        binding = self.bindings[ref]
        job = "/v1/stages/" + stage_id
        run_payload = dict(service=ref, stage_id=stage_id, inputs=payload, deadline=deadline)
        if source:
            run_payload["source"] = source.wire()
        # The broker keys both allocation and submission by stage_id. There is no alternate retry key.
        ack = await self.request("PUT", binding.jobs, binding.jobs_token, job, deadline, json=run_payload)
        lease = ack.get("lease")
        if (ack.get("stage_id") != stage_id or ack.get("service") != ref or not isinstance(lease, str)
                or not ID.fullmatch(lease)):
            raise PipelineFailed("unbound logical lease")
        try:
            while True:
                state = await self.request("GET", binding.jobs, binding.jobs_token, job, deadline - 15)
                if (state.get("service"), state.get("stage_id"), state.get("lease")) != (ref, stage_id, lease):
                    raise PipelineFailed("unbound stage result")
                if state.get("state") == "completed":
                    result = state.get("result")
                    if not isinstance(result, dict):
                        raise PipelineFailed("invalid stage result")
                    blob = None if ref == "sheetsage2" else Blob.for_stage(state.get("blob"), stage_id)
                    return Stage(ref, stage_id, result, blob)
                if state.get("state") not in ("pending", "running"):
                    raise PipelineFailed("stage failed")
                await asyncio.sleep(min(1, remaining(deadline - 15, 1)))
        finally:
            await self.release(binding, ref, stage_id, lease, deadline)

    async def release(self, binding, ref, stage_id, lease, deadline):
        route = "/v1/leases/" + lease
        expected = dict(service=ref, stage_id=stage_id, lease=lease)
        await self.request("POST", binding.lifecycle, binding.lifecycle_token, route + "/release", deadline, json=expected)
        while True:
            view = await self.request("GET", binding.lifecycle, binding.lifecycle_token, route, deadline)
            if any(view.get(k) != v for k, v in expected.items()):
                raise PipelineFailed("unbound release observation")
            if (view.get("state") == "released" and type(view.get("active_gpu")) is int and view["active_gpu"] == 0
                    and view.get("terminal") is True and view.get("allocation_absent") is True):
                return
            await asyncio.sleep(min(1, remaining(deadline, 1)))

    async def copy_result(self, stage, path, deadline):
        if stage.blob is None or stage.service not in self.bindings:
            raise PipelineFailed("missing final media")
        binding = self.bindings[stage.service]
        url = binding.jobs + "/v1/stages/" + stage.id + "/content"
        digest, count = hashlib.sha256(), 0
        try:
            async with self.client.stream("GET", url, headers={"Authorization": "Bearer " + binding.jobs_token},
                                          timeout=remaining(deadline, 20)) as response:
                response.raise_for_status()
                with path.open("xb") as output:
                    async for chunk in response.aiter_bytes(1 << 20):
                        remaining(deadline, 20)
                        count += len(chunk)
                        if count > stage.blob.size_bytes:
                            raise PipelineFailed("final media length mismatch")
                        digest.update(chunk)
                        output.write(chunk)
        except (httpx.HTTPError, OSError):
            raise PipelineFailed("final media unavailable") from None
        if count != stage.blob.size_bytes or digest.hexdigest() != stage.blob.sha256:
            raise PipelineFailed("final media checksum mismatch")


async def run_pipeline(engine, job_key, inputs, services, deadline):
    def stage_id(index, ref):
        return hashlib.sha256(f"{job_key}/{index}/{ref}".encode()).hexdigest()

    body = dict(inputs)
    if engine == "yue2":
        if "reference_audio" in body or "reference_audio_url" in body:
            try:
                has_inline, has_url = "reference_audio" in body, "reference_audio_url" in body
                if has_inline == has_url or body.get("abc") or body.get("abc_score") or body.get("cot") == "off":
                    raise ValueError("incompatible music reference")
                if has_inline:
                    source = reference_audio(body.pop("reference_audio"))
                else:
                    source = await asyncio.to_thread(fetch_reference, body.pop("reference_audio_url"), deadline - 60)
                score = await services.run("sheetsage2", stage_id(0, "sheetsage2"),
                                           {"audio_base64": source, "melody_only": body.get("cot") == "melody"}, deadline - 30)
                body["abc_score"] = valid_score(score.result.get("abc_score"))
            except (ValueError, OSError) as exc:
                raise ReferenceProcessingFailed("reference score unavailable") from exc
        return await services.run(engine, stage_id(1, engine), body, deadline)
    if engine not in H3:
        raise PipelineFailed("unknown workflow")
    resolution = h3_resolution(body)
    native = min(resolution, 768)
    target = dict(body.get("target") or {})
    target["short_edge"] = native
    body.update(target=target, resolution=f"{native}p")
    body.pop("size", None)
    mode = body.pop("upscale_mode", "turbo")
    if mode not in ("base", "turbo"):
        raise ValueError("unsupported upscale mode")
    pre = await services.run(engine, stage_id(0, engine), body, deadline - (90 if resolution > 768 else 0))
    if resolution <= 768:
        return pre
    if pre.blob is None:
        raise PipelineFailed("missing native video")
    return await services.run("flashvsr-video", stage_id(1, "flashvsr-video"),
                              {"target_resolution": "1080p" if resolution == 1080 else "2k", "variant": mode},
                              deadline, source=pre.blob)


def scoped_media_url(envelope):
    value = envelope["urls"].get("media", "")
    if not isinstance(value, str):
        raise ValueError("invalid media storage grant")
    media, result = urlsplit(value), urlsplit(envelope["urls"]["result"])
    params = parse_qs(media.query)
    if (media.scheme != "https" or media.netloc != result.netloc or media.fragment
            or media.path != result.path.removesuffix("result") + "media"
            or params.get("X-Amz-SignedHeaders") != ["host;if-none-match"] or not params.get("X-Amz-Signature")):
        raise ValueError("invalid media storage grant")
    return value


async def upload_media(url, path, info):
    digest = hashlib.sha256()
    size = path.stat().st_size
    length = 0

    async def content():
        nonlocal length
        with path.open("rb") as stream:
            while block := await asyncio.to_thread(stream.read, 1 << 20):
                digest.update(block)
                length += len(block)
                yield block

    try:
        async with httpx.AsyncClient(timeout=30, trust_env=False, follow_redirects=False) as client:
            reply = await client.put(url, content=content(), headers={"Content-Length": str(size), "If-None-Match": "*"})
            if reply.status_code not in (200, 201, 204) or length != size:
                raise ValueError("media upload not confirmed")
    except httpx.HTTPError:
        raise ValueError("media upload not confirmed") from None
    return dict(info, size_bytes=size, sha256=digest.hexdigest())


async def execute_pipeline(plan, services, envelope, body, media_url):
    deadline = envelope["deadline"] - 30
    async with httpx.AsyncClient(timeout=10, trust_env=False, follow_redirects=False) as client:
        jobs = Jobs(envelope, client)
        async with asyncio.timeout(remaining(deadline, 1500)):
            if not await jobs.claim(envelope["trial"]):
                return
            beat = asyncio.create_task(jobs.heartbeat())
            try:
                result = await run_pipeline(plan["engine"], envelope["key"], body, services, deadline - 15)
                with tempfile.TemporaryDirectory(prefix="portable-pipeline-") as private:
                    path = Path(private) / "media"
                    await services.copy_result(result, path, deadline)
                    info = {k: result.result[k] for k in ("format", "duration_seconds", "width", "height", "mode", "metadata", "abc_score")
                            if k in result.result}
                    await jobs.finish(await upload_media(media_url, path, info))
            except ReferenceProcessingFailed:
                await jobs.write("result", status="failed", result=None, error_code="reference_processing_failed")
            except (ValueError, TimeoutError):
                await jobs.finish(None)
            finally:
                beat.cancel()
                with suppress(asyncio.CancelledError):
                    await beat


def create_app(plan=None, bindings=None, token=None):
    """Deploy this factory on a CPU host. GPU workers use the ordinary stage endpoints."""
    if plan is None:
        plan = json.loads(base64.b64decode(os.environ["RM_PLAN"], validate=True))
        bindings = json.loads(os.environ["RM_LOGICAL_SERVICES"])
        token = os.environ["RM_PIPELINE_TOKEN"]
    engine = plan.get("engine")
    if (engine not in PIPELINES or plan.get("endpoint") != ("/v1/audio/music" if engine == "yue2" else "/v1/videos")
            or plan.get("model") != engine or not isinstance(token, str) or len(token) < 24):
        raise ValueError("invalid CPU pipeline binding")
    required = {engine, "sheetsage2" if engine == "yue2" else "flashvsr-video"}
    if not isinstance(bindings, dict) or not required <= bindings.keys():
        raise ValueError("missing logical service binding")

    @asynccontextmanager
    async def lifespan(app):
        async with httpx.AsyncClient(trust_env=False, follow_redirects=False) as client:
            app.state.services = LogicalServices(client, bindings)
            yield

    app = FastAPI(lifespan=lifespan, docs_url=None, redoc_url=None, openapi_url=None)

    @app.post(plan["endpoint"])
    async def submit(request: Request):
        if not hmac.compare_digest(request.headers.get("authorization", "").encode(), ("Bearer " + token).encode()):
            raise HTTPException(403, "denied")
        raw = bytearray()
        async for chunk in request.stream():
            raw.extend(chunk)
            if len(raw) > MAX_ENVELOPE:
                raise HTTPException(413, "pipeline request too large")
        try:
            envelope = json.loads(raw)
            inputs = decode(plan, envelope)
            grant = scoped_media_url(envelope)
        except (ValueError, TypeError):
            raise HTTPException(400, "invalid pipeline dispatch") from None
        await execute_pipeline(plan, app.state.services, envelope, inputs, grant)
        return JSONResponse({"id": envelope["request_id"], "handle": envelope["key"]}, status_code=202)

    return app
