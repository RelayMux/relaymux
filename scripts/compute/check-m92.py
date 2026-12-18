"""Local ASGI transport tests. Never load weights, start GPU engines or contact a cloud."""
import asyncio
import base64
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


def encoded(graph):
    plan = dict(engine="comfyui", model="lake", workflow=graph,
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
        args = Namespace(model="lake", run="offline", port=18979, target="modal", blueprint="blue")
        dep = dict(driver="modal", id="dep1", lifecycle_state="published", health_status="healthy",
                   published_model_id="lake", artifact_id="art")
        inv = {"builds": {"art": {"Target": {"Mode": "serverless"}, "Blueprint": {"Weights": {}}}},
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
            response.status = 200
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

    def test_modal_cpu_registration(self):
        import modal
        stage = runpy.run_path(str(ROOT.parents[1] / "scripts/compute/prepare-m92.py"))["modal_stage"]
        args = Namespace(run="offline-1", volume="test-volume", registry="pull-private",
                         image="ghcr.io/example/worker@sha256:" + "a"*64, engine="comfyui")
        for args.archive in ("", "c"*64):
            with (patch.object(modal.Volume, "hydrate", return_value=None),
                  patch.object(modal.Secret, "hydrate", return_value=None),
                  patch.object(modal.App, "run", side_effect=RuntimeError("stop before cloud")) as run):
                with self.assertRaisesRegex(RuntimeError, "stop before cloud"):
                    stage(args)
                run.assert_called_once_with(detach=False)

    def test_modal_sdk(self):
        env = dict(RELAYMUX_APP_NAME="rm-offline", RM_PLAN=encoded(self.graph),
                   RM_IMAGE="ghcr.io/example/fixture@sha256:" + "a" * 64)
        env["RM_PULL_SECRET"] = "pull-private"
        with patch.dict(os.environ, env):
            app = runpy.run_path(str(ROOT / "adapters/modal_app.py"))
            self.assertEqual(app["app"].name, "rm-offline")
            self.assertIsNotNone(app["pull"])
            self.assertNotIn("RM_PULL_SECRET", app["settings"])
            self.assertFalse(app["mounts"])
        env.update(RM_VOLUME="verified-volume", RM_ENGINE="comfyui", RM_ARCHIVE="d"*64)
        with patch.dict(os.environ, env):
            app = runpy.run_path(str(ROOT / "adapters/modal_app.py"))
            self.assertEqual(set(app["mounts"]), {"/rm-volume"})
            # Modal imports this file again in the container with only the function settings.
            with patch.dict(os.environ, app["settings"], clear=True):
                remote = runpy.run_path(str(ROOT / "adapters/modal_app.py"))
            self.assertEqual(set(remote["mounts"]), set(app["mounts"]))
            self.assertIsNone(remote["pull"])
            self.assertEqual(remote["settings"], app["settings"])
            self.assertEqual(app["settings"]["RM_CACHE_ROOT"], "/rm-volume")

    def test_modal_platform_mount(self):
        env = dict(RELAYMUX_APP_NAME="rm-offline", RM_PLAN=encoded(self.graph),
                   RM_IMAGE="ghcr.io/example/fixture@sha256:" + "a" * 64,
                   RM_VOLUME="verified-volume", RM_ENGINE="comfyui", RM_ARCHIVE="d"*64)
        with patch.dict(os.environ, env):
            app = runpy.run_path(str(ROOT / "adapters/modal_app.py"))
        with (patch.object(Path, "resolve", return_value=Path("/__modal/volumes/vo-fixture")) as resolve,
              patch.object(os.path, "ismount", return_value=True) as mount,
              patch.object(Path, "is_dir", return_value=True)):
            self.assertEqual(app["modal_volume_root"](), resolve.return_value)
            for invalid in ("/tmp/unchecked", "/__modal/volumes/vo-fixture/child", "/__modal/volumes"):
                resolve.return_value = Path(invalid)
                with self.assertRaises(ValueError):
                    app["modal_volume_root"]()
            resolve.return_value = Path("/__modal/volumes/vo-fixture")
            mount.return_value = False
            with self.assertRaises(ValueError):
                app["modal_volume_root"]()

    def test_shared_engine(self):
        graphs = []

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
                    self.assertEqual(c.post(url, headers=infer, json=body | bad).status_code, 400)
                for _ in range(2):
                    self.assertEqual(c.post(url, headers=infer, json=body).status_code, 202)
                result = c.get(base + "/v1/image-jobs/req_123", headers=infer).json()
                self.assertEqual(result["status"], "completed")
                self.assertEqual(graphs[-1]["2"]["inputs"]["text"], "mountain")
                self.assertEqual(graphs[-1]["5"]["inputs"]["steps"], n)
                second = body | {"request_id": "req_456"}
                self.assertEqual(c.post(url, headers=infer, json=second).status_code, 202)
                self.assertEqual(c.get(base + "/v1/image-jobs/req_456", headers=infer).json()["status"], "completed")
                # SaveImage must execute again after the first downloaded file has been deleted.
                first, later = copy.deepcopy(graphs[-2:])
                self.assertNotEqual(first["7"]["inputs"].pop("filename_prefix"),
                                    later["7"]["inputs"].pop("filename_prefix"))
                self.assertEqual(first, later)
            self.assertEqual(len(graphs), 4)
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
