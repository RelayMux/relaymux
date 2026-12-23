"""Internal CPU transcription service. It never reserves a GPU or calls YuE2."""
import base64
from contextlib import asynccontextmanager
import asyncio
import hashlib
import hmac
import json
import os
from pathlib import Path
import tempfile
import time

from fastapi import FastAPI, HTTPException, Request

from .ace_step import prepare_reference
from .base import Runner, require_offline
from .flashvsr import require_media_tools
from .pipeline import HASH, MAX_ENVELOPE, MAX_REFERENCE, reference_audio, valid_score


SCORE_SPEC = {
    "inputs": "audio_base64 melody_only",
    "pins": {"MERT-v2-FullSong/model.safetensors": "e6dd2ab187d6dd62b6521cd7d8f932e237acf0c5757745a7232082e28391350d"},
    "required": ["SheetSage2/config.json", "SheetSage2/model.safetensors", "MERT-v2-FullSong/config.json"],
}


class SheetSage2(Runner):
    def __init__(self):
        super().__init__(SCORE_SPEC)

    def open_model(self, root):
        require_offline()
        require_media_tools()
        os.environ["CUDA_VISIBLE_DEVICES"] = ""
        import torch
        # The reviewed CPU image installs the pinned model package. Do not load
        # Python from the weight directories or enable remote code in Transformers.
        from modeling_sheetsage2 import SheetSage2Model

        self.model = SheetSage2Model.from_pretrained(str(root / "SheetSage2"),
            base_model_path=str(root / "MERT-v2-FullSong"), local_files_only=True,
            torch_dtype=torch.float32, attn_implementation="sdpa").to("cpu").eval()
        if any(parameter.device.type != "cpu" for parameter in self.model.parameters()):
            raise ValueError("SheetSage2 CPU isolation check failed")

    def transcribe(self, inputs, deadline):
        import torch

        require_offline()
        if not isinstance(inputs, dict) or set(inputs) != self.fields or type(inputs.get("melody_only")) is not bool:
            raise ValueError("invalid transcription input")
        encoded = reference_audio(inputs["audio_base64"])
        header = base64.b64decode(encoded[:24])
        fmt = "wav" if header[:4] == b"RIFF" else "flac" if header[:4] == b"fLaC" else "ogg" if header[:4] == b"OggS" else "mp4" if header[4:8] == b"ftyp" else "mpeg"
        with tempfile.TemporaryDirectory(prefix="portable-score-") as private:
            root = Path(private)
            cutoff = time.monotonic() + max(0, deadline - time.time())
            wav = prepare_reference(f"data:audio/{fmt};base64,{encoded}", root / "reference.wav", cutoff, max_inline=MAX_REFERENCE)
            with torch.inference_mode():
                result = self.model.transcribe(str(wav), output_dir=root, melody_only=inputs["melody_only"],
                                               dtype="fp32", preset="default", max_seconds=300)
        if time.time() >= deadline or result.get("abc_error"):
            raise ValueError("reference transcription incomplete")
        return valid_score(result.get("abc"))


def create_app(runner=None, jobs_token=None, lifecycle_token=None):
    if runner is None:
        runner = SheetSage2()
        root = Path(os.environ["RM_SCORE_ROOT"])
        pins = json.loads(Path(os.environ["RM_SCORE_MANIFEST"]).read_bytes())
        runner.load_tree(root, pins)
        jobs_token = os.environ["RM_SCORE_JOBS_TOKEN"]
        lifecycle_token = os.environ["RM_SCORE_LIFECYCLE_TOKEN"]
    if (not isinstance(jobs_token, str) or not isinstance(lifecycle_token, str) or min(len(jobs_token), len(lifecycle_token)) < 24
            or hmac.compare_digest(jobs_token, lifecycle_token)):
        raise ValueError("independent transcription credentials required")
    records, tasks = {}, set()
    serial = asyncio.Lock()

    @asynccontextmanager
    async def lifespan(_app):
        yield
        if tasks:
            await asyncio.gather(*tasks, return_exceptions=True)

    app = FastAPI(lifespan=lifespan, docs_url=None, redoc_url=None, openapi_url=None)

    def require(request, token):
        if not hmac.compare_digest(request.headers.get("authorization", "").encode(), ("Bearer " + token).encode()):
            raise HTTPException(403, "denied")

    async def run(row, inputs):
        try:
            async with serial:
                if time.time() >= row["until"] or row.get("release_requested"):
                    raise ValueError("transcription expired")
                row["state"] = "running"
                abc = await asyncio.to_thread(runner.transcribe, inputs, row["until"])
                row.update(state="completed", result={"abc_score": valid_score(abc)})
        except Exception:
            row["state"] = "failed"
        finally:
            if row.get("release_requested"):
                row["state"] = "released"
                row.pop("result", None)

    @app.put("/v1/stages/{stage_id}")
    async def submit(stage_id: str, request: Request):
        require(request, jobs_token)
        raw = bytearray()
        async for chunk in request.stream():
            raw.extend(chunk)
            if len(raw) > MAX_ENVELOPE:
                raise HTTPException(413, "transcription request too large")
        try:
            body = json.loads(raw)
            if not HASH.fullmatch(stage_id) or body["service"] != "sheetsage2" or body["stage_id"] != stage_id:
                raise ValueError
            deadline = body["deadline"]
            if type(deadline) not in (float, int) or not 0 < deadline - time.time() <= 1500:
                raise ValueError
            inputs = body["inputs"]
            if set(inputs) != {"audio_base64", "melody_only"} or type(inputs["melody_only"]) is not bool:
                raise ValueError
            reference_audio(inputs["audio_base64"])
        except (KeyError, TypeError, ValueError):
            raise HTTPException(400, "invalid transcription request") from None
        digest = hashlib.sha256(raw).hexdigest()
        for key in tuple(records):
            if records[key]["until"] + 60 < time.time() and records[key]["state"] not in ("pending", "running"):
                del records[key]
        if stage_id in records:
            row = records[stage_id]
            if row["digest"] != digest:
                raise HTTPException(409, "conflicting transcription")
        else:
            if len(records) >= 64:
                raise HTTPException(429, "transcription queue full")
            row = dict(stage_id=stage_id, service="sheetsage2", lease="score-" + stage_id, until=deadline,
                       digest=digest, state="pending")
            records[stage_id] = row
            task = asyncio.create_task(run(row, inputs))
            tasks.add(task)
            task.add_done_callback(tasks.discard)
        return identity(row)

    def identity(row):
        return {key: row[key] for key in ("stage_id", "service", "lease")}

    @app.get("/v1/stages/{stage_id}")
    async def status(stage_id: str, request: Request):
        require(request, jobs_token)
        row = records.get(stage_id)
        if row is None:
            raise HTTPException(404, "unknown transcription")
        return dict(identity(row), state=row["state"], result=row.get("result"))

    def lookup(lease):
        row = records.get(lease.removeprefix("score-"))
        if row is None or row["lease"] != lease:
            raise HTTPException(404, "unknown transcription lease")
        return row

    @app.post("/v1/leases/{lease}/release")
    async def release(lease: str, request: Request):
        require(request, lifecycle_token)
        row = lookup(lease)
        if await request.json() != identity(row):
            raise HTTPException(409, "conflicting transcription lease")
        row["release_requested"] = True
        if row["state"] not in ("pending", "running"):
            row["state"] = "released"
            row.pop("result", None)
        return identity(row)

    @app.get("/v1/leases/{lease}")
    async def observe(lease: str, request: Request):
        require(request, lifecycle_token)
        row = lookup(lease)
        return dict(identity(row), state=row["state"], terminal=row["state"] == "released",
                    active_gpu=0, allocation_absent=True)

    return app
