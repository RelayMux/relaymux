"""One authenticated, signed delivery envelope per immutable deployment/request."""
import asyncio
import base64
import hashlib
import json
import re
import time
from urllib.parse import urlsplit, parse_qs

import httpx
from fastapi import HTTPException


def decode(plan, envelope):
    try:
        raw = base64.b64decode(envelope["payload"], validate=True)
        payload = json.loads(raw)
        key = envelope["key"]
        if (not isinstance(payload, dict) or envelope["artifact"] != plan["artifact"]
                or not re.fullmatch("[a-f0-9]{64}", key)
                or hashlib.sha256(raw).hexdigest() != envelope["digest"]
                or payload.pop("model") != plan["model"]
                or not re.fullmatch("[a-zA-Z0-9_-]{1,128}", envelope["request_id"])
                or not 30 < envelope["deadline"] - time.time() <= 1500
                or (plan["engine"] == "comfyui" and payload.pop("request_id") != envelope["request_id"])):
            raise ValueError
        for op in ("claim", "read_claim", "result", "progress"):
            url = envelope["urls"][op]
            parts = urlsplit(url)
            path = key + "/" + ("claim" if op == "read_claim" else op)
            root = url.split("?", 1)[0].removesuffix(path)
            if (parts.scheme != "https" or parts.username is not None or parts.fragment
                    or not parts.path.endswith("/"+path)
                    or hashlib.sha256(root.encode()).hexdigest() != plan["delivery_root"]
                    or "X-Amz-Signature" not in parse_qs(parts.query)):
                raise ValueError
        return payload
    except (KeyError, TypeError, ValueError, AttributeError):
        raise HTTPException(400, "invalid dispatch") from None


class Jobs:
    def __init__(self, envelope, client):
        self.urls = envelope["urls"]
        self.client = client
        self.identity = {k: envelope[k] for k in ("request_id", "digest", "artifact")}

    async def write(self, part, **data):
        headers = {} if part == "progress" else {"If-None-Match": "*"}
        record = dict(self.identity, at=int(time.time()), **data)
        for attempt in range(3):
            try:
                response = await self.client.put(self.urls[part], json=record, headers=headers)
                if response.status_code in (200, 201, 204):
                    return True
                if response.status_code == 412 and headers:
                    return False
            except httpx.HTTPError:
                pass
            if attempt < 2:
                await asyncio.sleep(1 << attempt)
        raise HTTPException(503, "delivery uncertain")

    async def observe(self):
        try:
            response = await self.client.get(self.urls["read_claim"])
            if response.status_code == 200:
                return json.loads(response.content)
        except (httpx.HTTPError, ValueError):
            pass
        raise HTTPException(503, "claim unknown")

    async def claim(self, trial):
        acquired = await self.write("claim", status="running")
        if acquired and not trial:
            return True
        # A trial must prove that this object store actually enforces CAS.
        if acquired and await self.write("claim", status="duplicate"):
            await self.finish(None)
            raise HTTPException(503, "conditional writes unavailable")
        old = await self.observe()
        if old.get("status") != "running" or any(old.get(k) != v for k, v in self.identity.items()):
            raise HTTPException(409, "conflicting execution")
        return acquired

    async def heartbeat(self):
        while True:
            await self.write("progress", status="running")
            await asyncio.sleep(15)

    async def finish(self, result):
        if not await self.write("result", status="completed" if result else "failed", result=result):
            raise HTTPException(409, "immutable result")


async def execute(envelope, infer, limit):
    async with httpx.AsyncClient(timeout=10, trust_env=False, follow_redirects=False) as client:
        jobs = Jobs(envelope, client)
        async with asyncio.timeout(min(limit, envelope["deadline"] - time.time() - 30)):
            if not await jobs.claim(envelope["trial"]):
                return
            beat = asyncio.create_task(jobs.heartbeat())
            try:
                await infer(jobs.finish)
            except ValueError:
                await jobs.finish(None)
            finally:
                beat.cancel()
                try:
                    await beat
                except asyncio.CancelledError:
                    pass
