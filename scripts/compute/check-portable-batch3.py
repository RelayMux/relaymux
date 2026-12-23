"""Offline regression tests for authenticated serial staging and release evidence."""
import asyncio
import base64
import hashlib
import json
import os
from pathlib import Path
import runpy
import sys
import tempfile
import time
import unittest
from unittest.mock import Mock, patch

import httpx
from fastapi.testclient import TestClient

SCRIPTS = Path(__file__).resolve().parent
ROOT = SCRIPTS.parents[1] / "internal" / "compute" / "workloads"
sys.path.insert(0, str(ROOT))
import prepared
from relaymux_worker import decode_plan
from runners import RUNNERS
from runners import pipeline
from runners.ace_step import probe_decoded_audio
from runners.minimax_h3 import native_options
from runners.sheetsage2 import create_app as score_app, SCORE_SPEC
from runners.yue2 import DISCLOSURE, classify_abc_score, yue_options


ABC = "X:1\nM:4/4\nL:1/4\nK:C\nC D E F|"
REFERENCE = base64.b64encode(b"fixture audio").decode()
SECRET = "job-token-abcdefghijklmnopqrstuvwxyz"
LIFECYCLE = "lease-token-abcdefghijklmnopqrstuvwxyz"


class Staging:
    def __init__(self, testcase, *, refuse_release=False):
        self.test = testcase
        self.active = set()
        self.jobs = {}
        self.calls = []
        self.refuse_release = refuse_release

    def api(self, req):
        self.test.assertEqual(req.url.host, "services.example.test")
        kind, selected, _, resource, key, *action = req.url.path.strip("/").split("/")
        self.test.assertEqual(req.headers["authorization"], "Bearer " + (SECRET if kind == "jobs" else LIFECYCLE))
        self.calls.append((selected, req.method, resource))
        if req.method == "PUT":
            data = json.loads(req.content)
            self.test.assertEqual(data["stage_id"], key)
            self.test.assertEqual(data["service"], selected)
            self.test.assertFalse(self.active, "a downstream GPU was started before release")
            self.active.add(selected)
            lease = "lease-" + selected
            self.jobs[selected] = (key, lease)
            if selected.startswith("minimax-h3"):
                self.test.assertEqual(data["inputs"]["target"]["short_edge"], 768)
            if selected == "flashvsr-video":
                parent = next(job for name, job in self.jobs.items() if name.startswith("minimax-h3"))
                self.test.assertEqual(data["source"], dict(key=parent[0] + "/media", sha256="a" * 64, size_bytes=42))
                self.test.assertEqual(data["inputs"]["target_resolution"], "2k")
            return httpx.Response(202, json={"service": selected, "stage_id": key, "lease": lease})
        job, lease = self.jobs[selected]
        identity = dict(service=selected, stage_id=job, lease=lease)
        if kind == "jobs":
            return httpx.Response(200, json=dict(identity, state="completed", result={"format": "mp4"},
                                                blob=dict(key=job + "/media", sha256="a" * 64, size_bytes=42)))
        if req.method == "POST":
            self.test.assertEqual(action, ["release"])
            self.test.assertEqual(json.loads(req.content), identity)
            return httpx.Response(200, json=identity)
        if self.refuse_release:
            return httpx.Response(200, json=dict(identity, state="released", terminal=True, active_gpu=0, allocation_absent=False))
        self.active.remove(selected)
        return httpx.Response(200, json=dict(identity, state="released", terminal=True, active_gpu=0, allocation_absent=True))

    async def run(self, model):
        bindings = {ref: dict(jobs=f"https://services.example.test/jobs/{ref}", jobs_token=SECRET,
                              lifecycle=f"https://services.example.test/control/{ref}", lifecycle_token=LIFECYCLE)
                    for ref in (model, "flashvsr-video")}
        async with httpx.AsyncClient(transport=httpx.MockTransport(self.api)) as client:
            service = pipeline.LogicalServices(client, bindings)
            return await pipeline.run_pipeline(model, "a" * 64, {"prompt": "fixture", "resolution": "2k"}, service, time.time() + 400)


class Batch3(unittest.TestCase):
    def test_no_nested_gpu_calls(self):
        rules = runpy.run_path(str(SCRIPTS / "check-workloads.py"))
        for code in ("from .pipeline import run_pipeline", "from runners.sheetsage2 import create_app",
                     "worker.remote(inputs)", "LogicalServices(client, bindings)"):
            with self.subTest(code=code), self.assertRaises(ValueError):
                rules["check_single_gpu_stage"](code)
        for name in ("minimax_h3", "yue2", "flashvsr"):
            source = (ROOT / "runners" / (name + ".py")).read_text(encoding="utf-8")
            rules["check_single_gpu_stage"](source)
            rules["check_imports"](source)

    def test_three_h3_tiers_wait_for_release(self):
        for engine in sorted(pipeline.H3):
            with self.subTest(engine=engine):
                server = Staging(self)
                result = asyncio.run(server.run(engine))
                self.assertEqual(result.service, "flashvsr-video")
                self.assertEqual(server.calls, [(name, method, kind) for name in (engine, "flashvsr-video")
                                               for method, kind in (("PUT", "stages"), ("GET", "stages"), ("POST", "leases"), ("GET", "leases"))])
                self.assertFalse(server.active)

    def test_terminal_result_does_not_prove_release(self):
        server = Staging(self, refuse_release=True)
        with patch("runners.pipeline.asyncio.sleep", side_effect=TimeoutError), self.assertRaises(TimeoutError):
            asyncio.run(server.run("minimax-h3-lite"))
        self.assertNotIn("flashvsr-video", server.jobs)

    def test_stage_content_must_match_released_object(self):
        data = b"offline media"
        stage_id = "d" * 64
        binding = dict(jobs="https://services.example.test/jobs", jobs_token=SECRET,
                       lifecycle="https://services.example.test/control", lifecycle_token=LIFECYCLE)

        async def copied(path, content, blob):
            def serve(req):
                self.assertEqual(req.url.path, "/jobs/v1/stages/" + stage_id + "/content")
                self.assertEqual(req.headers["Authorization"], "Bearer " + SECRET)
                return httpx.Response(200, content=content)

            async with httpx.AsyncClient(transport=httpx.MockTransport(serve)) as client:
                service = pipeline.LogicalServices(client, {"flashvsr-video": binding})
                stage = pipeline.Stage("flashvsr-video", stage_id, {"format": "mp4"}, blob)
                await service.copy_result(stage, path, time.time() + 30)

        descriptor = pipeline.Blob(stage_id + "/media", len(data), hashlib.sha256(data).hexdigest())
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "media"
            asyncio.run(copied(path, data, descriptor))
            self.assertEqual(path.read_bytes(), data)
            for i, bad in enumerate((data[:-1], data + b"!", b"x" * len(data))):
                with self.assertRaises(pipeline.PipelineFailed):
                    asyncio.run(copied(path.with_name(f"bad-{i}"), bad, descriptor))

    def test_yue2_reference_failure_and_success(self):
        class Scores:
            def __init__(self, score):
                self.score, self.calls = score, []

            async def run(self, ref, stage, payload, deadline):
                self.calls.append((ref, payload))
                if ref == "sheetsage2":
                    if isinstance(self.score, Exception):
                        raise self.score
                    return pipeline.Stage(ref, stage, {"abc_score": self.score})
                return pipeline.Stage(ref, stage, {"metadata": DISCLOSURE})

        for score in ("", None, "X:1\nK:C\n%%include file", TimeoutError(), pipeline.PipelineFailed()):
            backend = Scores(score)
            with self.assertRaises(pipeline.ReferenceProcessingFailed):
                asyncio.run(pipeline.run_pipeline("yue2", "a" * 64, {"prompt": "test", "reference_audio": REFERENCE}, backend, time.time() + 300))
            self.assertEqual([ref for ref, _ in backend.calls], ["sheetsage2"])
        backend = Scores(ABC)
        result = asyncio.run(pipeline.run_pipeline("yue2", "a" * 64, {"prompt": "test", "reference_audio": REFERENCE, "cot": "melody"},
                                                  backend, time.time() + 300))
        self.assertEqual([ref for ref, _ in backend.calls], ["sheetsage2", "yue2"])
        self.assertEqual(backend.calls[0][1], {"audio_base64": REFERENCE, "melody_only": True})
        self.assertEqual(backend.calls[1][1]["abc_score"], ABC)
        self.assertNotIn("reference_audio", backend.calls[1][1])
        self.assertTrue(result.result["metadata"]["commercial_use_allowed"])
        self.assertEqual(result.result["metadata"]["access_mode"], "public")
        self.assertEqual(pipeline.MAX_REFERENCE, 10 << 20)
        self.assertEqual(pipeline.MAX_ENVELOPE, 16 << 20)
        with self.assertRaises(ValueError):
            yue_options({"prompt": "test", "reference_audio": REFERENCE})
        # Unified policy: reference_audio_url is disabled on Portable as well as Modal.
        backend = Scores(ABC)
        for url in ("http://127.0.0.1/reference.wav", "https://audio.example.test/sample.wav"):
            with self.assertRaises(pipeline.ReferenceProcessingFailed):
                asyncio.run(pipeline.run_pipeline("yue2", "b" * 64,
                    {"prompt": "test", "reference_audio_url": url}, backend, time.time() + 300))
            self.assertEqual(backend.calls, [])
        # Verify >10 MiB inline reference_audio is rejected while 3 MiB inline succeeds.
        med_ref = base64.b64encode(b"a" * (3 << 20)).decode()
        self.assertEqual(len(base64.b64decode(pipeline.reference_audio(med_ref))), 3 << 20)
        too_big = base64.b64encode(b"a" * ((10 << 20) + 1)).decode()
        with self.assertRaises(ValueError):
            pipeline.reference_audio(too_big)
        # Verify 5-state score_status parity with Modal.
        self.assertEqual(classify_abc_score(ABC, cot="full", include_abc_score=True), ("ready", ABC))
        self.assertEqual(classify_abc_score(ABC, cot="off", include_abc_score=True), ("disabled", None))
        self.assertEqual(classify_abc_score(ABC, cot="full", include_abc_score=False), ("disabled", None))
        self.assertEqual(classify_abc_score("", cot="full", include_abc_score=True), ("missing", None))
        self.assertEqual(classify_abc_score("not valid", cot="full", include_abc_score=True), ("invalid", None))
        long_abc = "X:1\nM:4/4\nK:C\n" + ("CDEF|" * 8000)
        st, txt = classify_abc_score(long_abc, cot="full", include_abc_score=True)
        self.assertEqual(st, "truncated")
        self.assertLessEqual(len(txt.encode("utf-8")), 32000)
        # Verify decoded PCM frame duration_ms on Portable matches Modal (240000 bytes = 60000 frames @ 48kHz = 1250ms).
        fake_run = Mock(stdout=json.dumps({"streams": [{"sample_rate": "48000", "channels": 2}]}).encode())
        fake_proc = Mock()
        fake_proc.stdout.read = Mock(side_effect=[b"\x00" * 120000, b"\x00" * 120000, b""])
        fake_proc.wait = Mock(return_value=0)
        with patch("runners.ace_step.subprocess.run", return_value=fake_run), \
             patch("runners.ace_step.subprocess.Popen", return_value=fake_proc):
            probed = probe_decoded_audio(Path("dummy.mp3"), time.monotonic() + 30)
        self.assertEqual(probed, {"duration_ms": 1250, "duration_seconds": 1.25, "sample_rate": 48000, "channels": 2})

    def test_transcription_failure_is_persisted_without_gpu_dispatch(self):
        class Fail:
            async def run(self, ref, *_):
                selftest.assertEqual(ref, "sheetsage2")
                raise ValueError("bad score")

        selftest = self
        root = "https://object.example.test/private/"
        key = "b" * 64
        plan = dict(engine="yue2", model="yue2", endpoint="/v1/audio/music", artifact="build-fixture",
                    delivery_root=hashlib.sha256(root.encode()).hexdigest())
        payload = json.dumps(dict(model="yue2", prompt="test", reference_audio=REFERENCE)).encode()
        request = dict(key=key, artifact=plan["artifact"], request_id="offline-test", deadline=time.time() + 120, trial=False,
                       payload=base64.b64encode(payload).decode(), digest=hashlib.sha256(payload).hexdigest(),
                       urls={k: root + key + "/" + part + "?X-Amz-Signature=fixture" for k, part in
                             (("claim", "claim"), ("read_claim", "claim"), ("progress", "progress"), ("result", "result"), ("media", "media"))})
        request["urls"]["media"] += "&X-Amz-SignedHeaders=host%3Bif-none-match"
        saved = {}

        async def objects(req):
            part = req.url.path.rsplit("/", 1)[-1]
            self.assertNotEqual(part, "media")
            self.assertEqual(req.url.host, "object.example.test")
            saved[part] = json.loads(await req.aread())
            return httpx.Response(200)

        original = httpx.AsyncClient
        with patch.object(httpx, "AsyncClient", side_effect=lambda **kw: original(transport=httpx.MockTransport(objects), **kw)):
            asyncio.run(pipeline.execute_pipeline(plan, Fail(), request, pipeline.decode(plan, request), pipeline.scoped_media_url(request)))
        self.assertEqual((saved["result"]["status"], saved["result"]["error_code"]), ("failed", "reference_processing_failed"))

    def test_cpu_score_service_binds_credentials_and_lease(self):
        class Score:
            def transcribe(self, inputs, deadline):
                return ABC

        stage = "a" * 64
        with TestClient(score_app(Score(), SECRET, LIFECYCLE)) as client:
            url = "/v1/stages/" + stage
            body = dict(service="sheetsage2", stage_id=stage, inputs={"audio_base64": REFERENCE, "melody_only": True}, deadline=time.time() + 60)
            auth = {"Authorization": "Bearer " + SECRET}
            life = {"Authorization": "Bearer " + LIFECYCLE}
            self.assertEqual(client.put(url, json=body, headers=life).status_code, 403)
            identity = client.put(url, json=body, headers=auth).json()
            for _ in range(100):
                state = client.get(url, headers=auth).json()
                if state["state"] == "completed":
                    break
                time.sleep(.01)
            self.assertEqual(state["result"], {"abc_score": ABC})
            lease = "/v1/leases/" + identity["lease"]
            self.assertEqual(client.post(lease + "/release", json=identity, headers=auth).status_code, 403)
            self.assertEqual(client.post(lease + "/release", json=identity, headers=life).status_code, 200)
            observed = client.get(lease, headers=life).json()
            self.assertEqual((observed["state"], observed["terminal"], observed["active_gpu"], observed["allocation_absent"]),
                             ("released", True, 0, True))
        self.assertEqual(len(SCORE_SPEC["pins"]["MERT-v2-FullSong/model.safetensors"]), 64)

    def test_h3_snapshot_policy_and_tier_drift(self):
        for engine, steps in (("minimax-h3-lite", 4), ("minimax-h3-highspeed", 6), ("minimax-h3", 20)):
            spec = prepared.PORTABLE[engine]
            self.assertIn(engine, RUNNERS)
            self.assertEqual(native_options({"prompt": "fixture"}, spec["tier"])[0]["num_inference_steps"], steps)
            self.assertEqual(spec["vram"], 98304)
            for mode in ("off", "cpu", "gpu"):
                with patch.dict(prepared.FILES, {engine: {"fixture": ("b" * 64, 1)}}):
                    plan = dict(engine=engine, model=engine, endpoint="/v1/videos", pipeline=True, tier=spec["tier"],
                                weights=prepared.weights(engine), weight_bytes=8 << 30, job_timeout=spec["timeout"], memory_mib=spec["memory_mib"],
                                config=dict(snapshot_mode=mode, min_workers=0, max_workers=1, concurrency=1, idle_seconds=2))
                    encode = lambda row: base64.b64encode(json.dumps(row).encode()).decode()
                    self.assertEqual(decode_plan(encode(plan), engine), plan)
                    for drift in (dict(plan, tier="wrong"), dict(plan, config=dict(plan["config"], idle_seconds=60))):
                        with self.assertRaises(ValueError):
                            decode_plan(encode(drift), engine)
                    env = dict(RELAYMUX_APP_NAME="rm-native-h3-fixture", RM_IMAGE="ghcr.io/example/fixture@sha256:" + "b" * 64,
                               RM_ENGINE=engine, RM_MANIFEST="a" * 64, RM_IMAGE_RUNTIME="d" * 64, RM_VOLUME="fixture",
                               RM_GPU="RTX-PRO-6000", RM_PLAN=encode(plan))
                    with patch.dict(os.environ, env, clear=True):
                        module = runpy.run_path(str(ROOT.parent / "adapters" / "modal_app.py"))
                    opts, settings = module["gpu_options"], module["settings"]
                    self.assertEqual((opts["min_containers"], opts["buffer_containers"], opts["scaledown_window"]), (0, 0, 2))
                    self.assertEqual((settings["RM_H3_TIER"], settings["RM_H3_SNAPSHOT"]), (spec["tier"], mode))
                    self.assertEqual(opts["enable_memory_snapshot"], mode != "off")
                    if mode != "off":
                        self.assertEqual(settings["PYTORCH_CUDA_ALLOC_CONF"], "expandable_segments:False")


if __name__ == "__main__":
    unittest.main(verbosity=2)
