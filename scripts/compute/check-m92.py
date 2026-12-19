"""Local ASGI transport tests. Never load weights, start GPU engines or contact a cloud."""
import asyncio
import base64
import hashlib
import time
import copy
import io
from argparse import Namespace
from contextlib import redirect_stdout
import json
import os
from contextlib import asynccontextmanager
from pathlib import Path
import runpy
import sys
import struct
import zlib
import unittest
from unittest.mock import patch

import httpx
from fastapi.testclient import TestClient

ROOT = Path(__file__).resolve().parents[2] / "internal/compute"
sys.path.insert(0, str(ROOT / "workloads"))
import relaymux_worker as worker
import runtime_boot as boot
import delivery


ROOT_URL = "https://bucket.invalid/compute/executions/"


def envelope(body, rev):
    raw = json.dumps(body).encode()
    key = hashlib.sha256((rev+body["request_id"]).encode()).hexdigest()
    urls = {part: ROOT_URL + key + "/" + part.removeprefix("read_") + "?X-Amz-Signature=test"
            for part in ("claim", "read_claim", "result", "progress")}
    return dict(payload=base64.b64encode(raw).decode(), digest=hashlib.sha256(raw).hexdigest(),
                deadline=int(time.time())+1499, request_id=body["request_id"], key=key,
                artifact="art", trial=True, urls=urls)


def encoded(graph):
    plan = dict(config=dict(snapshot_mode="off", min_workers=0, max_workers=1, concurrency=1, idle_seconds=180), artifact="art", delivery_root=hashlib.sha256(ROOT_URL.encode()).hexdigest(), engine="comfyui", model="lake", workflow=graph,
                blueprint="blue", runtime="env", weights=boot.CHECKSUMS["comfyui"])
    return base64.b64encode(json.dumps(plan).encode()).decode()


class Checks(unittest.TestCase):
    def setUp(self):
        self.graph = json.loads((ROOT / "workloads/sdxl.json").read_text(encoding="utf8"))

    def test_acceptance_probe(self):
        path = str(Path(__file__).with_name("probe-m92.py"))
        with (patch.dict(os.environ, {"RELAYMUX_M92_LIVE": "0"}), patch("http.client.HTTPConnection") as conn,
              self.assertRaisesRegex(SystemExit, "disabled")):
            runpy.run_path(path, run_name="__main__")
        conn.assert_not_called()

        probe = runpy.run_path(path)["probe"]
        args = Namespace(zero_record=None, model="lake", run="offline", port=18979, target="modal", blueprint="blue")
        dep = dict(revision=1, driver="modal", id="dep1", lifecycle_state="published", health_status="healthy",
                   published_model_id="lake", artifact_id="art")
        inv = {"builds": {"art": {"Target": {"Mode": "serverless", "Region": "auto", "GPU": "L4"}, "Blueprint": {"Weights": {}}}},
               "digests": {"art": {"blueprint": "blue"}}}
        task = {"status": "completed", "result": {"image": {"url": "/v1/media/image"}}}
        def chunk(tag, data):
            return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", zlib.crc32(tag + data))

        png = (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", 512, 512, 8, 2, 0, 0, 0))
               + chunk(b"IDAT", zlib.compress(bytes(512 * (1 + 512 * 3)))) + chunk(b"IEND", b""))
        verify = runpy.run_path(path)["check_png"]
        for bad in (png[:-1], png + b"x", png[:50] + b"bad" + png[53:]):
            with self.assertRaises(ValueError):
                verify(bad, 512)
        with self.assertRaises(ValueError):
            verify(png, 768)
        outputs = [{"data": [dep]}, inv, {"id": "task1"}, task, png, {"data": [dep]}]
        out = io.StringIO()
        with (patch("http.client.HTTPConnection") as connection, patch("time.sleep"),
              patch.dict(os.environ, {"RELAYMUX_A_KEY": "offline-key", "RELAYMUX_A_SESSION": "offline-cookie"}),
              redirect_stdout(out)):
            client = connection.return_value
            response = client.getresponse.return_value
            def status(method, url, *args):
                response.status = 202 if method == "POST" else 200
            client.request.side_effect = status
            response.read.side_effect = [v if isinstance(v, bytes) else json.dumps(v).encode() for v in outputs]
            probe(args)
            self.assertEqual(json.loads(out.getvalue())["deployment"], "dep1")
            self.assertEqual(client.request.call_args_list[4].args[3], {})
            self.assertNotIn("offline-key", out.getvalue())
            self.assertNotIn("offline-cookie", out.getvalue())
            args.target = "lb"
            response.read.side_effect = [json.dumps(v).encode() for v in outputs[:2]]
            with self.assertRaisesRegex(ValueError, "wrong target"):
                probe(args)

    def test_recovery_attribution(self):
        classify = runpy.run_path(str(Path(__file__).with_name("probe-m92.py")))["classify"]
        ids = dict(run="offline", deployment="d", revision=1, artifact="a")
        sample = dict(ids, success=True, zero="operator_verified", zero_at=150, issued_at=155, target="modal", delivered_ms=1000, png_sha256="a"*64)
        platform = dict(ids, gpu="L4", trace_container="c", container="c", mode="gpu", engine="engine_retained",
                        event="restored")
        self.assertEqual(classify(sample, platform), "unknown")
        sample.update(request="request", handle="handle")
        platform.update(snapshot="RESTORE", new_container=True, handle="handle", png_sha256=sample["png_sha256"],
                        request_hash=hashlib.sha256(b"request").hexdigest(), checkpoint_cached=True, sampled=True, decoded=True,
                        stages={"revalidated": 2, "engine_probe": 1, "engine_retained": 1, "generation": 10})
        self.assertEqual(classify(sample, platform), "direct_restore")
        trial = sample | dict(trial=True, trial_ms=1200, width=512, height=512)
        del trial["delivered_ms"]
        self.assertEqual(classify(trial, platform), "direct_restore")
        self.assertEqual(classify(trial | dict(width=256), platform), "unknown")
        for field in ("new_container", "checkpoint_cached", "sampled", "decoded"):
            for bad in (False, "unknown", None):
                self.assertNotEqual(classify(sample, platform | {field: bad}), "direct_restore")
        for bad in (dict(snapshot="SNAPSHOT"), dict(stages={"engine_start": 1, **platform["stages"]}),
                    dict(request_hash="other"), dict(png_sha256="other"), dict(handle="other")):
            self.assertEqual(classify(sample, platform | bad), "unknown")
        self.assertEqual(classify(sample, platform | {"engine": "engine_restart"}), "restore_restart")
        for change in (dict(event="unknown"), dict(container="wrong"), dict(mode="cpu"),
                       dict(gpu="unknown"), dict(container="unknown", trace_container="unknown")):
            self.assertEqual(classify(sample, platform | change), "unknown")
        for change in (dict(zero="unknown"), dict(success=False), dict(delivered_ms=None), dict(target="text"),
                       dict(zero_at=5), dict(png_sha256="corrupt")):
            self.assertEqual(classify(sample | change, platform), "unknown")
        with self.assertRaises(ValueError):
            classify(sample, platform | dict(revision=2))
        lb = sample | dict(target="lb")
        self.assertEqual(classify(lb, platform | dict(flashboot="FLASHBOOT")), "unknown")
        self.assertEqual(classify(lb, platform | dict(flashboot="FLASHBOOT", event="flashboot_hit")), "flashboot_hit")

    def test_modal_sdk(self):
        env = dict(RELAYMUX_APP_NAME="rm-offline", RM_PLAN=encoded(self.graph),
                   RM_IMAGE="ghcr.io/example/fixture@sha256:" + "a" * 64)
        env["RM_PULL_SECRET"] = "pull-private"
        with patch.dict(os.environ, env), self.assertRaises(KeyError):
            runpy.run_path(str(ROOT / "adapters/modal_app.py"))
        env.update(RM_VOLUME="verified-volume", RM_ENGINE="comfyui", RM_ARCHIVE="d"*64, RM_MANIFEST="a"*64)
        with patch.dict(os.environ, env):
            app = runpy.run_path(str(ROOT / "adapters/modal_app.py"))
            self.assertIsNotNone(app["pull"])
            self.assertNotIn("RM_PULL_SECRET", app["settings"])
            self.assertEqual(set(app["mounts"]), {"/rm-volume"})
            # Modal imports this file again in the container with only the function settings.
            with patch.dict(os.environ, app["settings"], clear=True):
                remote = runpy.run_path(str(ROOT / "adapters/modal_app.py"))
            self.assertEqual(set(remote["mounts"]), set(app["mounts"]))
            self.assertIsNone(remote["pull"])
            self.assertEqual(remote["settings"], app["settings"])
            self.assertEqual(app["settings"]["RM_CACHE_ROOT"], "/rm-volume")
        with patch.dict(os.environ, env | {"RM_IMAGE_RUNTIME": "b"*64}, clear=True):
            with self.assertRaises(ValueError):
                runpy.run_path(str(ROOT / "adapters/modal_app.py"))
            del os.environ["RM_ARCHIVE"]
            app = runpy.run_path(str(ROOT / "adapters/modal_app.py"))
            with patch.dict(os.environ, app["settings"], clear=True):
                remote = runpy.run_path(str(ROOT / "adapters/modal_app.py"))
                self.assertEqual(remote["settings"]["RM_IMAGE_RUNTIME"], "b"*64)
                self.assertFalse(remote["settings"].get("RM_ARCHIVE"))
                self.assertEqual(remote["trace_options"](), {"trace": remote["trace"]})
                with patch("prepared.EXECUTION_TRACE_VERSION", 0), self.assertRaises(ValueError):
                    remote["trace_options"]()
            for bad in ("", "bad-digest"):
                os.environ["RM_IMAGE_RUNTIME"] = bad
                with self.assertRaises(ValueError):
                    runpy.run_path(str(ROOT / "adapters/modal_app.py"))

    def test_modal_legacy_archive(self):
        import prepared
        from unittest.mock import Mock
        env = dict(RELAYMUX_APP_NAME="rm-offline", RM_PLAN=encoded(self.graph),
                   RM_IMAGE="ghcr.io/example/fixture@sha256:" + "a"*64, RM_VOLUME="verified-volume",
                   RM_ENGINE="comfyui", RM_ARCHIVE="d"*64, RM_MANIFEST="a"*64)
        calls = []
        async def initialize(engine, proc):
            calls.append(engine)
            return proc, "engine_retained"
        async def submit(self, envelope):
            calls.append(envelope)
        with patch.dict(os.environ, env, clear=True):
            app = runpy.run_path(str(ROOT / "adapters/modal_app.py"))
            cls = app["Worker"]._get_user_cls()
            instance = cls()
            scope = app["activate"].__globals__
            mount = Path("/__modal/volumes/vo-fixture")
            activate = Mock()
            out = io.StringIO()
            with (patch.dict(scope, activate_runtime=activate, modal_volume_root=lambda: mount),
                  patch.object(prepared, "EXECUTION_TRACE_VERSION", 0, create=True),
                  patch.object(boot, "prepare"), patch.object(boot, "initialize", initialize),
                  patch.object(httpx, "AsyncClient"), patch.object(worker.Revision, "submit", submit),
                  redirect_stdout(out)):
                app["activate"]()
                activate.assert_called_once_with(mount)
                asyncio.run(instance.load())
                asyncio.run(cls.run_job._get_raw_f()(instance, "job"))
            self.assertEqual(calls, ["comfyui", "job"])
            self.assertEqual(json.loads(out.getvalue())["stage"], "engine_unknown")

    def test_snapshot_modes(self):
        plan = json.loads(base64.b64decode(encoded(self.graph)))
        for mode in ("gpu", "cpu", "off", "invalid"):
            plan["config"]["snapshot_mode"] = mode
            env = dict(RELAYMUX_APP_NAME="rm-offline", RM_PLAN=base64.b64encode(json.dumps(plan).encode()).decode(),
                       RM_IMAGE="ghcr.io/example/worker@sha256:" + "a"*64, RM_VOLUME="verified-volume",
                       RM_ENGINE="comfyui", RM_ARCHIVE="d"*64, RM_MANIFEST="a"*64)
            path = str(ROOT / "adapters/modal_app.py")
            with patch.dict(os.environ, env):
                if mode == "invalid":
                    with self.assertRaises(ValueError):
                        runpy.run_path(path)
                    continue
                mod = runpy.run_path(path)
                opts = mod["gpu_options"]
                self.assertEqual(opts["enable_memory_snapshot"], mode != "off")
                self.assertEqual(bool(opts.get("experimental_options", {}).get("enable_gpu_snapshot")), mode == "gpu")
                self.assertEqual((opts["min_containers"], opts["buffer_containers"], opts["max_containers"]), (0, 0, 1))
                cls = mod["Worker"]._get_user_cls()
                self.assertEqual(hasattr(cls, "cold"), mode == "off")
                self.assertEqual(hasattr(cls, "resume"), mode != "off")
                with patch.dict(os.environ, mod["settings"], clear=True):
                    self.assertEqual(runpy.run_path(path)["mode"], mode)

    def test_snapshot_hook_order_and_cpu_endpoint(self):
        from unittest.mock import AsyncMock, Mock
        for mode in ("off", "cpu", "gpu"):
            plan = json.loads(base64.b64decode(encoded(self.graph)))
            plan["config"]["snapshot_mode"] = mode
            env = dict(RELAYMUX_APP_NAME="rm-offline", RM_PLAN=base64.b64encode(json.dumps(plan).encode()).decode(),
                       RM_IMAGE="ghcr.io/example/worker@sha256:" + "a"*64, RM_VOLUME="verified-volume",
                       RM_ENGINE="comfyui", RM_ARCHIVE="d"*64, RM_MANIFEST="a"*64)
            with patch.dict(os.environ, env, RM_CACHE_ROOT="/rm-volume"), redirect_stdout(io.StringIO()):
                mod = runpy.run_path(str(ROOT / "adapters/modal_app.py"))
                cls = mod["Worker"]._get_user_cls()
                instance = cls()
                instance.load = AsyncMock()
                scope = mod["activate"].__globals__
                mount = Path("/__modal/volumes/fixture")
                with (patch.dict(scope, activate=Mock(return_value=mount), modal_volume_root=lambda: mount),
                      patch.object(boot, "prepare"), patch("prepared.populate") as verify):
                    if mode == "off":
                        asyncio.run(cls.cold._get_raw_f()(instance))
                        instance.load.assert_awaited_once()
                    else:
                        asyncio.run(cls.capture._get_raw_f()(instance))
                        self.assertEqual(instance.load.await_count, int(mode == "gpu"))
                        asyncio.run(cls.resume._get_raw_f()(instance))
                        self.assertEqual(instance.load.await_count, 1 + int(mode == "gpu"))
                        self.assertTrue(verify.call_args.kwargs["verify_only"])
                        instance.artifact = "stale"
                        with self.assertRaisesRegex(ValueError, "stale snapshot.*artifact"):
                            asyncio.run(cls.resume._get_raw_f()(instance))
                gpu = Mock()
                gpu.return_value.run_job.spawn.aio = AsyncMock(return_value=Namespace(object_id="fc-123"))
                with patch.dict(scope, Worker=gpu), TestClient(mod["web"].local()) as client:
                    self.assertEqual(client.get("/health").json()["artifact"], "art")
                    self.assertEqual(client.get("/v1/image-jobs/key").status_code, 404)
                    self.assertEqual(client.post("/v1/images/generations", json={}).status_code, 400)
                    gpu.assert_not_called()
                    job = envelope(dict(model="lake", prompt="test", request_id="key"), "r1")
                    ack = client.post("/v1/images/generations", json=job)
                    self.assertEqual((ack.status_code, ack.json()["handle"]), (202, "fc-123"))
                    gpu.return_value.run_job.spawn.aio.assert_awaited_once()

    def test_comfy_service_identity(self):
        from unittest.mock import Mock, AsyncMock
        proc = Mock(args=["python", "main.py", "--temp-directory", "/tmp/one"])
        proc.poll.return_value = None
        system = dict(comfyui_version="0.3.65", argv=proc.args[1:])
        good = dict(system=system, devices=[dict(type="cuda", vram_total=1024)])
        client = Mock()
        client.get = AsyncMock(return_value=httpx.Response(200, json=good))
        self.assertTrue(asyncio.run(boot.responsive("comfyui", client, proc)))
        for body in ({}, good | dict(devices=[dict(type="cpu")]), good | dict(system=system | dict(argv=["other"]))):
            client.get.return_value = httpx.Response(200, json=body)
            with self.assertRaises(ValueError):
                asyncio.run(boot.responsive("comfyui", client, proc))

    def test_history_requires_a_fresh_sampling_chain(self):
        graph = self.graph["graph"]
        events = [[event, {"prompt_id": "p"}] for event in ("execution_start", "execution_cached", "execution_success")]
        events[1][1]["nodes"] = ["1", "3"]
        row = dict(prompt=[0, "p", graph, {}, ["7"]], status=dict(status_str="success", completed=True, messages=events))
        def evidence():
            return worker.execution_evidence(row, "p", graph, "7")
        self.assertEqual(evidence(), dict(checkpoint_cached=True, sampled=True, decoded=True))
        for cached, expected in [([], (False, True, True)), (["1", "5"], (True, False, True)),
                                 (["1", "6"], (True, False, False)), (["1", "7"], (True, False, False))]:
            events[1][1]["nodes"] = cached
            self.assertEqual(tuple(evidence()[k] for k in ("checkpoint_cached", "sampled", "decoded")), expected)
        for bad in (["1", "99"], None, "1", ["1", "1"]):
            events[1][1]["nodes"] = bad
            self.assertEqual(set(evidence().values()), {"unknown"})
        events[1][1]["nodes"] = ["1"]
        events[1][1]["prompt_id"] = "other"
        self.assertEqual(set(evidence().values()), {"unknown"})
        events[1][1]["prompt_id"] = "p"
        for bad in ([], events[::-1], events + events, events[1:]):
            row["status"]["messages"] = bad
            self.assertEqual(set(evidence().values()), {"unknown"})
        row["status"]["messages"] = events
        row["prompt"][2] = {}
        self.assertEqual(set(evidence().values()), {"unknown"})

    def test_engine_recovery(self):
        from unittest.mock import MagicMock, AsyncMock
        old, new, verify = MagicMock(), MagicMock(), MagicMock()
        old.poll.return_value = None
        with (patch.object(boot, "start", return_value=new) as start, patch.object(boot, "stop") as stop,
              patch.object(boot, "responsive", new=AsyncMock(side_effect=[False, True])),
              patch.object(boot, "ready", new=AsyncMock()), patch.object(worker, "warmup", new=AsyncMock()) as warm):
            self.assertEqual(asyncio.run(boot.initialize("comfyui", old, before_start=verify)), (old, "engine_retained"))
            verify.assert_not_called()
            start.assert_not_called()
            warm.assert_not_called()
            old.poll.return_value = 1
            self.assertEqual(asyncio.run(boot.initialize("comfyui", old, before_start=verify)), (new, "engine_restart"))
            verify.assert_called_once_with()
            stop.assert_called_once_with(old)
            warm.assert_awaited_once()
            verify.side_effect = ValueError("corrupt")
            with self.assertRaisesRegex(ValueError, "corrupt"):
                asyncio.run(boot.initialize("comfyui", before_start=verify))
            start.assert_called_once_with("comfyui")

    def test_generation_observed_before_cleanup(self):
        graph = self.graph["graph"]
        graph["2"]["inputs"]["text"] = "private prompt"
        png = b"\x89PNG\r\n\x1a\nfixture"
        order = []
        def observe(stage, started, **data):
            order.append(stage)
            self.assertTrue(data["checkpoint_cached"] and data["sampled"] and data["decoded"])
            self.assertNotIn("private", json.dumps(data))
            self.assertEqual(data["request_hash"], hashlib.sha256(b"private request").hexdigest())
            self.assertEqual(data["png_sha256"], hashlib.sha256(png).hexdigest())
        async def handler(req):
            if req.url.path == "/prompt":
                return httpx.Response(200, json={"prompt_id": "private"})
            if req.url.path == "/history/private":
                filename = graph["7"]["inputs"]["filename_prefix"] + "_00001_.png"
                messages = [[name, dict(prompt_id="private")] for name in
                            ("execution_start", "execution_cached", "execution_success")]
                messages[1][1]["nodes"] = ["1"]
                row = dict(prompt=[1, "private", graph, {}, ["7"]],
                           status=dict(completed=True, status_str="success", messages=messages),
                           outputs={"7": {"images": [dict(filename=filename, type="output")]}})
                return httpx.Response(200, json={"private": row})
            if req.url.path == "/view":
                return httpx.Response(200, content=png)
            self.assertEqual(req.url.path, "/history")
            order.append("delete")
            return httpx.Response(200)
        async def persist(result):
            self.assertEqual(set(result), {"image"})
            order.append("persist")
        async def run():
            async with httpx.AsyncClient(transport=httpx.MockTransport(handler), base_url=worker.LOCAL) as client:
                await worker.generate(client, graph, "7", persist, trace=observe, request_id="private request")
        with patch.object(Path, "unlink"):
            asyncio.run(run())
        self.assertEqual(order, ["generation", "persist", "delete"])

    def test_conditional_claim_race_and_lost_ack(self):
        async def race():
            job = envelope(dict(model="lake", prompt="first", request_id="key"), "r1")
            job["trial"] = False
            records = {}
            async def store(request):
                path = request.url.path
                if request.method == "GET":
                    return httpx.Response(200, json=records[path])
                self.assertEqual(request.headers["If-None-Match"], "*")
                if path in records:
                    return httpx.Response(412)
                records[path] = json.loads(request.content)
                return httpx.Response(200)
            async with httpx.AsyncClient(transport=httpx.MockTransport(store)) as client:
                # Every replay uses a new adapter instance, sharing only the durable objects.
                claims = await asyncio.gather(*(delivery.Jobs(job, client).claim(False) for _ in range(10)))
                self.assertEqual(sum(claims), 1)
                with self.assertRaises(worker.HTTPException):
                    await delivery.Jobs(job | {"digest": "different"}, client).claim(False)
                await delivery.Jobs(job, client).finish({"text": "original"})
                with self.assertRaises(worker.HTTPException):
                    await delivery.Jobs(job, client).finish({"text": "overwritten"})
                self.assertFalse(await delivery.Jobs(job, client).claim(False))
                self.assertEqual(records[next(k for k in records if k.endswith("/result"))]["result"]["text"], "original")
        asyncio.run(race())

    def test_platform_ping(self):
        import threading
        import http.client
        import http.server
        import readiness
        with http.server.ThreadingHTTPServer(("127.0.0.1", 0), readiness.Handler) as server:
            thread = threading.Thread(target=server.serve_forever, daemon=True)
            thread.start()
            try:
                for state, code in [(False, 204), (True, 200), (False, 204)]:
                    (readiness.ready.set if state else readiness.ready.clear)()
                    client = http.client.HTTPConnection("127.0.0.1", server.server_port, timeout=2)
                    client.request("GET", "/ping")
                    self.assertEqual(client.getresponse().status, code)
                    client.close()
            finally:
                server.shutdown()
                thread.join(2)

    def test_deadlines_and_storage_scope(self):
        from unittest.mock import AsyncMock, MagicMock
        with patch.dict(os.environ, {}, clear=True):
            with self.assertRaisesRegex(ValueError, "offline activation"):
                boot.prepare("comfyui")
        body = dict(model="lake", prompt="fixture", request_id="key")
        plan = json.loads(base64.b64decode(encoded(self.graph)))
        for change in (dict(deadline=1), dict(digest="0"*64), dict(artifact="old")):
            with self.assertRaises(worker.HTTPException):
                delivery.decode(plan, envelope(body, "a") | change)
        req = envelope(body, "a")
        req["urls"]["result"] = req["urls"]["result"].replace("bucket.invalid", "other.invalid")
        with self.assertRaises(worker.HTTPException):
            delivery.decode(plan, req)

        async def slow(elapsed, interrupt=False):
            started = time.monotonic()
            client = MagicMock()
            client.post = AsyncMock(return_value=MagicMock())
            client.post.return_value.raise_for_status.return_value.json.return_value = {"prompt_id": "p"}
            history = {"p": {"outputs": {"7": {"images": [{"type": "output", "filename": "test.png"}]}}}}
            client.get = AsyncMock(side_effect=[
                httpx.Response(200, json={}, request=httpx.Request("GET", worker.LOCAL)),
                httpx.Response(200, json=history, request=httpx.Request("GET", worker.LOCAL)),
                httpx.Response(200, content=b"\x89PNG\r\n\x1a\n", request=httpx.Request("GET", worker.LOCAL))])
            loop = asyncio.get_running_loop()
            async def advance(_):
                clock.return_value = started + elapsed
                # Give asyncio's due deadline callback a turn before returning history.
                await real_sleep(0)
                await real_sleep(0)
            real_sleep = asyncio.sleep
            with (patch.object(loop, "time", return_value=started) as clock,
                  patch.object(asyncio, "sleep", advance), patch.object(Path, "unlink") as unlink):
                saved = []

                async def persist(result):
                    unlink.assert_not_called()
                    if interrupt:
                        raise OSError("simulated interruption")
                    saved.append(result)

                call = worker.generate(client, self.graph["graph"], "7", persist)
                if interrupt or elapsed > 660:
                    with self.assertRaises(OSError if interrupt else TimeoutError):
                        await call
                    unlink.assert_not_called()
                    self.assertEqual(client.post.await_count, 1)
                    self.assertFalse(saved)
                else:
                    output = await call
                    self.assertEqual(saved, [output])
                    unlink.assert_called_once()
                    self.assertEqual(client.post.await_count, 2)

        for elapsed in (26, 31, 116, 481, 536.39, 661):
            with self.subTest(elapsed=elapsed):
                asyncio.run(slow(elapsed))
        asyncio.run(slow(536.39, interrupt=True))

    def test_shared_engine(self):
        graphs, objects = [], {}

        async def put(client, url, json, headers):
            if headers and url in objects:
                return httpx.Response(412)
            objects[url] = json
            return httpx.Response(200)

        original_get = httpx.AsyncClient.get

        async def get(client, url, **kw):
            if url.startswith(ROOT_URL):
                return httpx.Response(200, json=objects[url])
            return await original_get(client, url, **kw)

        @asynccontextmanager
        async def launch(engine, client):
            async def backend(req):
                if req.url.path == "/prompt":
                    graphs.append(json.loads(req.content)["prompt"])
                    return httpx.Response(200, json={"prompt_id": "one"})
                if req.url.path == "/history/one":
                    image = {"filename": "mock.png", "type": "output"}
                    return httpx.Response(200, json={"one": {"outputs": {"7": {"images": [image]}}}})
                if req.url.path == "/view":
                    return httpx.Response(200, content=b"\x89PNG\r\n\x1a\nfixture")
                return httpx.Response(200, json={})
            with patch.object(client, "_transport", httpx.MockTransport(backend)):
                yield boot.CHECKSUMS[engine]

        env = {"RM_ENGINE": "comfyui", "RM_CONTROL": "control", "RM_PLAN": ""}
        auth = {"authorization": "Bearer control"}
        infer = {"authorization": "Bearer infer"}
        with (patch.dict(os.environ, env), patch.object(boot, "launch", launch),
              patch.object(httpx.AsyncClient, "put", put), patch.object(httpx.AsyncClient, "get", get),
              patch.object(Path, "unlink"), TestClient(worker.create_app()) as c):
            for n in (1, 2):
                g = copy.deepcopy(self.graph)
                g["graph"]["5"]["inputs"]["steps"] = n
                fields = g["fields"]
                fields["caption"] = fields.pop("prompt")
                rev = "rm-" + str(n) * 24
                path = "/control/" + rev
                data = {"secret": "infer", "plan": encoded(g)}
                self.assertEqual(c.put(path, json=data, headers=infer).status_code, 403)
                self.assertEqual(c.put(path, json=data, headers=auth).status_code, 200)
                base = "/r/" + rev
                self.assertEqual(c.get(base + "/health", headers=infer).json()["blueprint"], "blue")
                body = dict(model="lake", caption="mountain", request_id="req_123")
                url = base + "/v1/images/generations"
                for bad in ({"graph": {}}, {"width": 2000}, {"cmd": "x"}, {"seed": False}):
                    self.assertEqual(c.post(url, headers=infer, json=envelope(body | bad, rev)).status_code, 400)
                for _ in range(2):
                    self.assertEqual(c.post(url, headers=infer, json=envelope(body, rev)).status_code, 202)
                result = objects[envelope(body, rev)["urls"]["result"]]
                conflict = envelope(body | {"caption": "other"}, rev)
                self.assertEqual(c.post(url, headers=infer, json=conflict).status_code, 409)
                self.assertEqual(result["status"], "completed")
                self.assertEqual(graphs[-1]["2"]["inputs"]["text"], "mountain")
                self.assertEqual(graphs[-1]["5"]["inputs"]["steps"], n)
                second = body | {"request_id": "req_456"}
                self.assertEqual(c.post(url, headers=infer, json=envelope(second, rev)).status_code, 202)
                self.assertEqual(objects[envelope(second, rev)["urls"]["result"]]["status"], "completed")
                # SaveImage must execute again after the first downloaded file has been deleted.
                first, later = copy.deepcopy(graphs[-2:])
                self.assertNotEqual(first["7"]["inputs"].pop("filename_prefix"),
                                    later["7"]["inputs"].pop("filename_prefix"))
                self.assertEqual(first, later)
            self.assertEqual(len(graphs), 5)  # one isolated preheat, four jobs
            self.assertEqual(c.delete(path, headers=auth).json()["state"], "absent")

    def test_unbuffered_stream(self):
        asyncio.run(self.stream())

    async def stream(self):
        # The upstream cannot complete until the ASGI client sees a nonempty delta.
        ack, ended = asyncio.Event(), asyncio.Event()

        async def handler(reader, writer):
            header = await reader.readuntil(b"\r\n\r\n")
            length = int(header.lower().split(b"content-length: ")[1].split(b"\r")[0])
            body = json.loads(await reader.readexactly(length))
            writer.write(b"HTTP/1.1 200 OK\r\nConnection: close\r\nContent-Type: text/event-stream\r\n\r\n")
            if body.get("stream"):
                writer.write(b'data: {"choices":[{"delta":{"content":"early"}}]}\n\n')
                await writer.drain()
                await ack.wait()
                writer.write(b"data: [DONE]\n\n")
                ended.set()
            else:
                writer.write(b'{"choices":[{"message":{"content":"text"}}]}')
            await writer.drain()
            writer.close()

        async def send(message):
            data = message.get("body", b"")
            if b"early" in data:
                self.assertFalse(ended.is_set())
                ack.set()

        srv = await asyncio.start_server(handler, "127.0.0.1", 0)
        url = "http://127.0.0.1:" + str(srv.sockets[0].getsockname()[1])
        async with srv, httpx.AsyncClient(base_url=url, trust_env=False) as c:
            body = {"messages": [{"role": "user", "content": "test"}]}
            res = await worker.chat(c, body, "text")
            self.assertIn(b"text", res.body)
            async with asyncio.timeout(4):
                res = await worker.chat(c, dict(body, stream=True), "text")
                await res.stream_response(send)
            self.assertTrue(ack.is_set() and ended.is_set())


if __name__ == "__main__":
    unittest.main(verbosity=2)
