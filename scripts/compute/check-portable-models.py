"""CPU-only tests of portable plans, prepared weights and worker delivery contracts."""
import asyncio
import base64
import contextlib
import hashlib
import io
import json
import os
from pathlib import Path
import sys
import tempfile
import time
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import httpx
from fastapi import HTTPException
from fastapi.testclient import TestClient

ROOT = Path(__file__).resolve().parents[2] / "internal" / "compute" / "workloads"
sys.path.insert(0, str(ROOT))
import prepared
from relaymux_worker import Revision, create_app, decode_plan
from runners import RUNNERS
from runners import base
from runners.lokarts import ctc
from runners.ming_image import MingImage
from runners.qwen_layered import QwenLayered
from runners.seedvr2 import SeedVR2


def digest(data):
    return hashlib.sha256(data).hexdigest()


def encoded(value):
    return base64.b64encode(json.dumps(value, separators=(",", ":")).encode()).decode()


def fixture_plan(engine):
    model = prepared.PORTABLE[engine]
    return dict(engine=engine, model=model["model"], endpoint=model["endpoint"], artifact="build-fixture",
                weights=prepared.weights(engine), blueprint="bp-fixture", runtime="runtime-fixture",
                delivery_root=digest(b"https://objects.example.test/test/"))


def envelope(plan, body):
    key = "a" * 64
    return dict(artifact=plan["artifact"], key=key, request_id="task-fixture", trial=False,
                payload=encoded(body), digest=digest(base64.b64decode(encoded(body))),
                deadline=time.time() + 120, urls={
                    op: f"https://objects.example.test/test/{key}/{path}?X-Amz-Signature=fixture"
                    for op, path in (("claim", "claim"), ("read_claim", "claim"), ("result", "result"), ("progress", "progress"))
                })


class FixtureRunner(base.Runner):
    calls = 0

    def open_model(self, root):
        self.opened = root.is_dir()

    def run(self, _image, _inputs):
        self.calls += 1
        return {"image": {"b64_json": "fixture", "mime_type": "image/png"}}


class PortableContracts(unittest.TestCase):
    def setUp(self):
        state = patch.dict(os.environ, {"HF_HUB_OFFLINE": "1", "TRANSFORMERS_OFFLINE": "1"})
        state.start()
        self.addCleanup(state.stop)

    def test_catalog_routes_and_commits(self):
        expected = {
            "lokarts-cv-onnx": ("/v1/cv/infer", ""),
            "seedvr2-upscale": ("/v1/images/upscale", "f7362118d67db1045f4374428a0f5c814c7d0b7a"),
            "qwen-image-layered": ("/v1/images/layer-split", "e502c0c5da3d25121e17942b795197dcfdb10bad"),
            "ming-image-design-layer": ("/v1/images/layer-split", "041945f5c36d20cbf0fc6debc0a810a747e19644"),
        }
        self.assertEqual({k for k in RUNNERS if "modality" not in prepared.PORTABLE[k]}, set(expected))
        for engine, (endpoint, commit) in expected.items():
            with self.subTest(engine=engine), patch.dict(prepared.FILES, {engine: {"fixture.bin": ("1" * 64, 10)}}):
                model = prepared.PORTABLE[engine]
                self.assertEqual((model["endpoint"], model.get("commit", "")), (endpoint, commit))
                plan = fixture_plan(engine)
                self.assertEqual(decode_plan(encoded(plan), engine), plan)
                for key in ("endpoint", "model", "weights"):
                    with self.assertRaises(ValueError):
                        decode_plan(encoded(dict(plan, **{key: "tampered"})), engine)
        lokarts = prepared.PORTABLE["lokarts-cv-onnx"]
        self.assertEqual((lokarts["access"], lokarts["file_count"], len(lokarts["pins"])), ("whitelist_only", 11, 9))

    def test_shared_manifest_digest(self):
        engine = "qwen-image-layered"
        with patch.dict(prepared.FILES, {engine: {"model_index.json": ("1" * 64, 10)}}):
            self.assertEqual(prepared.manifest(engine), "c371cd99d19e60cd529ed1dec8d45a7e579116f9193b203b886abac26b569064")

    def test_cpu_and_startup_fail_closed(self):
        engine = "ming-image-design-layer"
        pin = digest(b"test")
        files = {"mllm/config.json": (pin, 4)}
        with tempfile.TemporaryDirectory() as tmp, patch.dict(prepared.FILES, {engine: files}), patch.object(prepared, "fetch") as fetch:
            root = Path(tmp).resolve()
            source = root / pin / "mllm/config.json"
            stage = root / "stage"
            stage.mkdir()
            with self.assertRaises(ValueError):
                prepared.populate(root, files, engine, verify_only=True)
            source.parent.mkdir(parents=True)
            source.write_bytes(b"evil")
            with self.assertRaises(ValueError):
                prepared.populate(root, files, engine, verify_only=True, stage=stage)
            self.assertFalse((stage / "mllm/config.json").exists())
            source.write_bytes(b"test")
            self.assertEqual(prepared.populate(root, files, engine, verify_only=True, stage=stage), 0)
            fetch.assert_not_called()
            runner = FixtureRunner(prepared.PORTABLE[engine])
            runner.load_tree(stage, prepared.weights(engine))
            self.assertTrue(runner.opened)
            with patch.dict(os.environ, {"TRANSFORMERS_OFFLINE": "0"}), self.assertRaises(ValueError):
                list(runner.infer({"image_base64": "private"}))
            (stage / "mllm/config.json").write_bytes(b"evil")
            with self.assertRaises(ValueError):
                runner.load_tree(stage, prepared.weights(engine))
            with self.assertRaises(ValueError):
                prepared.populate(root, files, engine)
            with self.assertRaises(ValueError):
                prepared.stage_cpu(root, engine, "", baked=False)
            fetch.assert_not_called()

    def test_catalog_inventory_paths(self):
        engine = "ming-image-design-layer"
        pin = {"sha256": "1" * 64, "size": 4}
        with tempfile.TemporaryDirectory() as tmp, patch.dict(prepared.FILES):
            profile = Path(tmp) / "files.json"
            for name in ("../bad", "mllm/../bad", "C:/bad", "bad\\file", "mllm", "mllm/CONFIG.json", "NUL.txt"):
                profile.write_text(json.dumps({engine: {"mllm/config.json": pin, name: pin}}), encoding="utf-8")
                with self.subTest(name=name), self.assertRaises(ValueError):
                    prepared.load_portable_files(profile)
            model = prepared.PORTABLE["lokarts-cv-onnx"]
            pins = {name: {"sha256": value, "size": 1} for name, value in model["pins"].items()}
            profile.write_text(json.dumps({"lokarts-cv-onnx": pins}), encoding="utf-8")
            with self.assertRaises(ValueError):
                prepared.load_portable_files(profile)

    def test_model_input_contracts(self):
        image = SimpleNamespace(size=(200, 300))
        self.assertEqual(SeedVR2.options(image, {"seed": 7, "output_format": "jpg"}), (400, .1, 7, "jpeg"))
        self.assertEqual(SeedVR2.options(image, {"upscale_mode": "target", "target_resolution": "4k"})[0], 2160)
        self.assertEqual(QwenLayered.options({"layers": 3, "prompt": "objects"})["layers"], 3)
        self.assertEqual(MingImage.options({"prompt": "Number of layers: 9", "steps": 9, "resolution": 512}),
                         (6, "Number of layers: 9", 512, 9, 2))
        for value in (float("nan"), True, "2", 12):
            with self.assertRaises(ValueError):
                SeedVR2.options(image, {"upscale_factor": value})
        with self.assertRaises(ValueError):
            QwenLayered.options({"layers": 11})
        with self.assertRaises(ValueError):
            MingImage.options({"steps": 51})
        for image in ("https://host/image", "volume://weights", "?", "", "a" * (3 << 20)):
            with self.assertRaises(ValueError):
                base.decode_image(image)

    def test_lokarts_dispatch_and_ctc(self):
        class Row(list):
            def argmax(self):
                return self.index(max(self))

        self.assertEqual(ctc(map(Row, [[.1, .8], [.1, .8], [.8, .1], [.1, .8]]), ["K"]), ("KK", .8))
        runner = RUNNERS["lokarts-cv-onnx"](prepared.PORTABLE["lokarts-cv-onnx"])
        image = SimpleNamespace(width=3, height=2, convert=lambda _: SimpleNamespace(width=3, height=2))
        for task in ("ben2", "sam2", "depth", "ocr"):
            with patch.object(runner, task, return_value={"value": 1}) as operation:
                self.assertEqual(runner.run(image, {"task": task}), dict(task=task, width=3, height=2, value=1))
                operation.assert_called_once()
        with self.assertRaises(ValueError):
            runner.run(image, {"task": "command"})

    def test_non_sensitive_inference_trace(self):
        runner = FixtureRunner(prepared.PORTABLE["seedvr2-upscale"])
        runner.root = ROOT
        out = io.StringIO()
        with patch.object(base, "decode_image", return_value=object()), contextlib.redirect_stdout(out):
            self.assertEqual(json.loads(b"".join(runner.infer({"image_base64": "private-sensitive-input"}))),
                             {"image": {"b64_json": "fixture", "mime_type": "image/png"}})
        self.assertEqual(set(json.loads(out.getvalue())), {"stage", "elapsed_ms"})

    def test_worker_routes_and_cas_dispatch(self):
        engine = "qwen-image-layered"
        files = {engine: {"model_index.json": ("1" * 64, 10)}}
        with patch.dict(prepared.FILES, files):
            plan = fixture_plan(engine)
            runner = FixtureRunner(prepared.PORTABLE[engine])
            runner.root = ROOT
            inputs = {"model": plan["model"], "image_base64": "fixture", "layers": 2}
            request = envelope(plan, inputs)
            stored = {}
            client_factory = httpx.AsyncClient

            def storage(req):
                self.assertEqual(req.url.host, "objects.example.test")
                key = req.url.path.rsplit("/", 1)[1]
                if req.method == "GET":
                    return httpx.Response(200, json=stored[key]) if key in stored else httpx.Response(404)
                if key in stored and req.headers.get("If-None-Match") == "*":
                    return httpx.Response(412)
                stored[key] = json.loads(req.content)
                return httpx.Response(200)

            env = {"RM_ENGINE": engine, "RM_PLAN": encoded(plan), "RM_CONTROL": ""}
            with patch.dict(os.environ, env), patch("runtime_boot.load_portable", return_value=runner), \
                    patch.object(httpx, "AsyncClient", side_effect=lambda **opts: client_factory(transport=httpx.MockTransport(storage), **opts)), \
                    patch.object(base, "decode_image", return_value=object()):
                with TestClient(create_app()) as client:
                    path = plan["endpoint"]
                    self.assertEqual(client.get("/health").json()["blueprint"], plan["blueprint"])
                    self.assertEqual(client.post(path, json=request).status_code, 202)
                    self.assertEqual(client.post(path, json=request).status_code, 202)
                    self.assertEqual(client.post(path, json=dict(request, artifact="wrong")).status_code, 400)
                    self.assertNotEqual(client.post("/v1/images/generations", json=request).status_code, 202)
                    self.assertEqual(runner.calls, 1)
                    self.assertEqual(stored["result"]["request_id"], request["request_id"])
                    self.assertEqual(stored["result"]["status"], "completed")
                with patch.dict(os.environ, {"RM_PLAN": "", "RM_CONTROL": "admin-fixture"}), TestClient(create_app()) as client:
                    name = "rm-" + "a" * 24
                    self.assertEqual(client.put("/control/"+name, headers={"Authorization": "Bearer admin-fixture"},
                                                json={"plan": encoded(plan), "secret": "inference-fixture"}).status_code, 200)
                    path = "/r/" + name + plan["endpoint"]
                    self.assertEqual(client.post(path, json=request).status_code, 403)
                    self.assertEqual(client.post(path, json=request, headers={"Authorization": "Bearer inference-fixture"}).status_code, 202)
                with self.assertRaises(HTTPException):
                    asyncio.run(Revision(plan, None, None, asyncio.Lock(), runner).submit(
                        envelope(plan, dict(inputs, url="https://untrusted.example"))))


if __name__ == "__main__":
    unittest.main(verbosity=2)
