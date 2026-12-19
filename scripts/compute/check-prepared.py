"""No SDK credentials, cloud resources or network needed."""
from pathlib import Path
from hashlib import sha256
from tempfile import TemporaryDirectory
import sys
import os
import argparse
import base64
import json
import runpy
import tarfile
import io
import urllib.request
from contextlib import redirect_stdout
import unittest
from unittest.mock import MagicMock, patch

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "internal/compute/workloads"))
import prepared as cache
cli = runpy.run_path(str(ROOT / "scripts/compute/prepare-m92.py"))
execute = cli["execute"]
scope = execute.__globals__


class Prepared(unittest.TestCase):
    def test_modal_cpu_registration(self):
        import modal
        stage = cli["modal_stage"]
        args = argparse.Namespace(run="offline-1", volume="test-volume", registry="pull-private",
                         image="ghcr.io/example/worker@sha256:" + "a"*64, engine="comfyui")
        for args.archive in ("", "c"*64):
            with (patch.object(modal.Volume, "hydrate", return_value=None),
                  patch.object(modal.Secret, "hydrate", return_value=None),
                  patch.object(modal.App, "run", side_effect=RuntimeError("stop before cloud")) as run):
                with self.assertRaisesRegex(RuntimeError, "stop before cloud"):
                    stage(args)
                run.assert_called_once_with(detach=False)

    def test_modal_platform_mount(self):
        config = dict(snapshot_mode="gpu", min_workers=0, max_workers=1, concurrency=1, idle_seconds=10)
        plan = json.dumps(dict(config=config, engine="comfyui")).encode()
        env = dict(RELAYMUX_APP_NAME="rm-offline", RM_PLAN=base64.b64encode(plan).decode(),
                   RM_IMAGE="ghcr.io/example/fixture@sha256:" + "a" * 64,
                   RM_VOLUME="verified-volume", RM_ENGINE="comfyui", RM_ARCHIVE="d"*64, RM_MANIFEST="a"*64)
        with patch.dict(os.environ, env):
            app = runpy.run_path(str(ROOT / "internal/compute/adapters/modal_app.py"))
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
            # Same-device bind mounts are invisible to POSIX ismount().
            entry = b"35 21 0:5 /sub /__modal/volumes/vo-fixture ro,nosuid shared:1 - fuse fs rw\n"
            with patch.object(Path, "read_bytes", return_value=entry) as table:
                self.assertEqual(app["modal_volume_root"](), resolve.return_value)
                for invalid in (entry.replace(b" ro,", b" rw,"), entry.replace(b"fixture", b"fixture/child"),
                                entry + entry, entry.split(b" - ")[0], b""):
                    table.return_value = invalid
                    with self.assertRaisesRegex(ValueError, "mount point"):
                        app["modal_volume_root"]()
                table.side_effect = PermissionError
                with self.assertRaisesRegex(ValueError, "mount table"):
                    app["modal_volume_root"]()
                resolve.return_value = Path("/tmp/unchecked")
                with self.assertRaisesRegex(ValueError, "mount path"):
                    app["modal_volume_root"]()

    def test_reuse_and_corruption(self):
        with TemporaryDirectory() as root:
            d = Path(root)
            data = b"weights"
            checksum = sha256(data).hexdigest()
            files = {"model.safetensors": (checksum, len(data))}
            with patch.object(cache, "fetch", side_effect=lambda name, url, f, n: f.write(data)) as fetch:
                for _ in range(2):
                    cache.populate(d, files, "comfyui")
                self.assertEqual(fetch.call_count, 1)
                asset = d / checksum / "model.safetensors"
                asset.write_bytes(b"damaged")
                with self.assertRaises(ValueError):
                    cache.populate(d, files, "comfyui")
                self.assertEqual(fetch.call_count, 1)


    def test_archive_reuse_no_network(self):
        with TemporaryDirectory() as temp:
            directory = Path(temp)
            runtime = directory / "fixture.tar"
            with tarfile.open(runtime, "w") as tar:
                entry = tarfile.TarInfo("libraries/module.py")
                entry.size = 2
                tar.addfile(entry, io.BytesIO(b"ok"))
            files = {"model.safetensors": (sha256(b"123").hexdigest(), 3)}
            with (patch.dict(cache.FILES, comfyui=files), patch.object(cache, "build_runtime", return_value=runtime) as build,
                  patch.object(cache, "fetch", side_effect=lambda name, url, out, n: out.write(b"123")) as fetch):
                first = cache.stage_cpu(directory, "comfyui", "")
                self.assertEqual(first["downloaded"], 3)
                digest = first["archive"]
                verified = cache.stage_cpu(directory, "comfyui", digest)
                self.assertEqual(verified["downloaded"], 0)
                self.assertEqual((build.call_count, fetch.call_count), (1, 1))
                dest = directory / "test"
                cache.unpack(directory, digest, dest)
                self.assertEqual((dest / "libraries/module.py").read_bytes(), b"ok")
                cache.archive_file(directory, digest).write_bytes(b"changed")
                with self.assertRaises(ValueError):
                    cache.stage_cpu(directory, "comfyui", digest)
                with self.assertRaises(ValueError):
                    cache.unpack(directory, digest, dest)
                with self.assertRaises(ValueError):
                    cache.archive_file(directory, "../escape")
                with self.assertRaises(ValueError):
                    cache.stage_cpu(directory, "vllm", digest)
                self.assertEqual(fetch.call_count, 1)

    def test_hub_sources_and_redirects(self):
        with TemporaryDirectory() as temp:
            files = {"model.safetensors": (sha256(b"x").hexdigest(), 1)}
            with patch.object(cache, "fetch", side_effect=lambda name, url, out, n: out.write(b"x")) as f:
                cache.populate(Path(temp), files, "vllm")
                repo, rev = cache.SOURCES["vllm"]
                self.assertEqual(f.call_args.args[1], f"https://huggingface.co/{repo}/resolve/{rev}/model.safetensors")
        request = urllib.request.Request("https://huggingface.co/file")
        for url in ("http://huggingface.co", "https://fakehf.co", "https://127.0.0.1", "https://hf.co@evil.invalid"):
            with self.assertRaises(ValueError):
                cache.HubRedirect().redirect_request(request, None, 302, "", {}, url)
        redirect = cache.HubRedirect().redirect_request(request, None, 302, "", {}, "https://cdn-lfs.hf.co/file")
        self.assertEqual(redirect.host, "cdn-lfs.hf.co")

    def args(self, d):
        return argparse.Namespace(run="isolated-1", volume="gsb_sample", engine="comfyui", connection="conn1",
                                  registry="reg1", archive="", approved_isolated_test=True, direct=True,
                                  flavor="cpu5c", directory=d, platform="runpod", region="US-IL-1",
                                  image="ghcr.io/example/worker@sha256:" + "a"*64)

    def test_modal_python_matches_prepared_image_before_claim(self):
        dockerfile = (ROOT / "internal/compute/workloads/Dockerfile").read_text(encoding="utf8")
        self.assertTrue(dockerfile.startswith("FROM python:3.11-"))
        with (TemporaryDirectory() as tmp,
              patch.dict(os.environ, RELAYMUX_M92_LIVE="1", RELAYMUX_PREPARE_EGRESS="direct"),
              patch.dict(scope, modal_stage=lambda _: self.fail("unexpected cloud call"))):
            a = self.args(Path(tmp))
            a.platform, a.region, a.flavor = "modal", None, None
            with patch.object(sys, "version_info", (3, 13, 18)):
                with self.assertRaisesRegex(ValueError, "Python 3[.]11"):
                    execute(a)
                self.assertFalse(list(a.directory.iterdir()))
                cli["validate"](self.args(a.directory))
            with patch.object(sys, "version_info", (3, 11, 15)):
                cli["validate"](a)

    def test_modal_image_receipt(self):
        with (TemporaryDirectory() as tmp, redirect_stdout(io.StringIO()),
              patch.dict(os.environ, RELAYMUX_M92_LIVE="1", RELAYMUX_PREPARE_EGRESS="direct", MODAL_TOKEN_ID="test")):
            a = self.args(Path(tmp))
            a.platform, a.region, a.flavor = "modal", None, None
            a.baked, a.image_runtime = True, ""
            receipt = a.directory / "conn1-comfyui.json"
            ok = dict(manifest=cache.manifest(a.engine), image_runtime="b"*64, engine=a.engine, downloaded=0,
                      weight_bytes=6938081905, weights={k: v[0] for k, v in cache.FILES[a.engine].items()})
            with patch.dict(scope, modal_stage=lambda args: ok):
                execute(a)
                self.assertFalse(receipt.exists())
                a.run, a.image_runtime = "isolated-2", "c"*64
                with self.assertRaises(ValueError):
                    execute(a)
                a.image_runtime = ok["image_runtime"]
                execute(a)
                data = json.loads(receipt.read_bytes())
                self.assertEqual(data["image_runtime"], a.image_runtime)
                self.assertNotIn("archive", data)
                a.archive = "a"*64
                with self.assertRaises(ValueError):
                    cli["validate"](a)
                a.baked = False
                with self.assertRaises(ValueError):
                    cli["validate"](a)

    def test_modal_image_stage_read_only_recheck(self):
        import modal
        a = self.args(Path.cwd())
        a.platform, a.region, a.flavor, a.baked = "modal", None, None, True
        for a.image_runtime in ("", "d"*64):
            app, volume = MagicMock(), MagicMock()
            app.function.side_effect = lambda **kwargs: lambda f: argparse.Namespace(remote=f)
            with (patch.object(modal, "App", return_value=app),
                  patch.object(modal.Volume, "from_name", return_value=volume),
                  patch.object(modal.Secret, "from_name"), patch.object(modal.Image, "from_registry"),
                  patch.object(cache, "stage_cpu", return_value={"image_runtime": "d"*64}) as stage):
                result = cli["modal_stage"](a)
                self.assertEqual(result, {"image_runtime": "d"*64})
                stage.assert_called_once_with(Path("/rm-volume"), "comfyui", a.image_runtime, baked=True)
                mount = app.function.call_args.kwargs["volumes"]["/rm-volume"]
                if a.image_runtime:
                    self.assertIs(mount, volume.read_only.return_value)
                    volume.commit.assert_not_called()
                else:
                    self.assertIs(mount, volume)
                    volume.commit.assert_called_once_with()

    def test_comfy_image_gpu_rejects_equal_size_tamper(self):
        from activation import activate_runtime
        with TemporaryDirectory() as tmp, patch.dict(os.environ, {}, clear=True):
            root = Path(tmp)
            runtime = root / "image"
            (runtime / "ComfyUI").mkdir(parents=True)
            (runtime / "libraries").mkdir()
            main = runtime / "ComfyUI/main.py"
            main.write_bytes(b"ok")
            name, checksum = "model.safetensors", sha256(b"x").hexdigest()
            (root / checksum).mkdir()
            model = root / checksum / name
            model.write_bytes(b"x")
            with (patch.object(cache, "BAKED", runtime), patch.dict(cache.FILES, comfyui={name: (checksum, 1)}),
                  patch.object(cache, "fetch", side_effect=AssertionError("GPU download")) as fetch):
                os.environ.update(RM_ENGINE="comfyui", RM_MANIFEST=cache.manifest("comfyui"),
                                  RM_IMAGE_RUNTIME=cache.image_digest("comfyui", runtime))
                main.write_bytes(b"no")
                with self.assertRaisesRegex(ValueError, "untrusted runtime"):
                    activate_runtime(root)
                main.write_bytes(b"ok")
                model.write_bytes(b"y")
                with self.assertRaisesRegex(ValueError, "missing or corrupt"):
                    activate_runtime(root)
                model.unlink()
                with self.assertRaisesRegex(ValueError, "missing or corrupt"):
                    activate_runtime(root)
                fetch.assert_not_called()

    def test_guard_and_receipt(self):
        with TemporaryDirectory() as tmp, patch.dict(os.environ, RELAYMUX_M92_LIVE="0", RELAYMUX_PREPARE_EGRESS="direct", RUNPOD_API_KEY="fixture"):
            d = Path(tmp)
            a = self.args(d)
            path = d / "conn1-comfyui.json"
            with self.assertRaises(ValueError):
                execute(a)
            self.assertFalse(list(d.iterdir()))
            os.environ["RELAYMUX_M92_LIVE"] = "1"
            with patch.dict(os.environ, RELAYMUX_PREPARE_EGRESS="proxy_required"), self.assertRaises(ValueError):
                execute(a)
            files = cache.FILES[a.engine]
            ok = dict(manifest=cache.manifest(a.engine), archive="b"*64, engine=a.engine, downloaded=0, weight_bytes=6938081905,
                      weights={k: v[0] for k, v in files.items()})
            with patch.dict(scope, pod_stage=lambda args: ok), redirect_stdout(io.StringIO()):
                execute(a)
                self.assertFalse(path.exists())
                with self.assertRaises(FileExistsError):
                    execute(a)
                a.run, a.archive = "isolated-2", "d"*64
                with self.assertRaises(ValueError):
                    execute(a)
                a.archive = ok["archive"]
                execute(a)
                self.assertEqual(json.loads(path.read_text())["volume"], a.volume)
                a.run, ok["downloaded"] = "isolated-3", 1
                with self.assertRaises(ValueError):
                    execute(a)
                self.assertFalse(path.exists())
                self.assertTrue((d / "conn1-comfyui.running").exists())
                a.run = "isolated-4"
                with self.assertRaises(FileExistsError):
                    execute(a)

    def test_cpu_pod_limits_and_cleanup(self):
        a = self.args(Path.cwd())
        pod = {}
        methods = []
        rate = 0.04

        def fixture(host, path, token, method="GET", body=None, **kw):
            if host == "cpu123-8000.proxy.runpod.net":
                self.assertNotEqual(token, "offline-control")
                return {"state": "failed"}
            self.assertEqual((host, token), ("api.runpod.io", "offline-control"))
            if path.endswith("/" + a.registry):
                return {"id": a.registry}
            if path.endswith("/" + a.volume):
                return {"id": a.volume}
            if path == "/v2/pods" and method == "GET":
                return {"pods": [], "pagination": {"hasNextPage": False}}
            if "catalog/cpus" in path:
                return {"cpus": [dict(id=a.flavor, price={"securePerVcpu": rate}, maxContainerDiskGbPerVcpu=25,
                                      vcpu={"min": 2, "max": 8}, dataCenters=[dict(id=a.region, availability="HIGH")])]}
            methods.append(method)
            if method == "POST":
                self.assertNotIn("gpu", body)
                self.assertIn("stopAt", body)
                self.assertNotIn(token, str(body))
                self.assertEqual(body["restarts"]["policy"], "NEVER")
                pod.update(body, id="cpu123", status="RUNNING", dataCenterId=a.region, cost=0.16)
            elif method == "DELETE":
                self.assertEqual(path, "/v2/pods/cpu123")
                pod.clear()
            return pod or None

        with patch.dict(scope, request=fixture), patch.dict(os.environ, RUNPOD_API_KEY="offline-control"):
            with self.assertRaises(ValueError):
                scope["pod_stage"](a)
            self.assertEqual(methods, ["POST", "GET", "GET", "DELETE", "GET"])
            methods.clear()
            rate = 0.12
            with self.assertRaises(ValueError):
                scope["pod_stage"](a)
            self.assertFalse(methods)

    def test_baked_runtime_no_archive_or_refill(self):
        with TemporaryDirectory() as tmp:
            base = Path(tmp)
            baked = base / "image"
            (baked / "libraries").mkdir(parents=True)
            file = baked / "libraries" / "module.py"
            file.write_bytes(b"version1")
            name = "model.safetensors"
            digest = sha256(b"x").hexdigest()
            (base / digest).mkdir()
            model = base / digest / name
            model.write_bytes(b"x")
            with (patch.object(cache, "BAKED", baked), patch.dict(cache.FILES, vllm={name: (digest, 1)}),
                  patch.object(cache, "fetch") as fetch):
                first = cache.stage_cpu(base, "vllm", "", baked=True)
                self.assertNotIn("archive", first)
                pin = first["image_runtime"]
                self.assertEqual(cache.stage_cpu(base, "vllm", pin, baked=True), first)
                file.write_bytes(b"version2")
                with self.assertRaisesRegex(ValueError, "runtime image changed"):
                    cache.stage_cpu(base, "vllm", pin, baked=True)
                model.unlink()
                with self.assertRaisesRegex(ValueError, "missing or corrupt"):
                    cache.stage_cpu(base, "vllm", pin, baked=True)
                fetch.assert_not_called()

    def test_offline_activation_fails_closed(self):
        from activation import activate_runtime
        with (TemporaryDirectory() as tmp, patch.object(cache, "fetch") as fetch,
              patch.dict(os.environ, RM_ENGINE="vllm", RM_MANIFEST=cache.manifest("vllm"))):
            with self.assertRaisesRegex(ValueError, "missing or corrupt"):
                activate_runtime(Path(tmp))
            os.environ["RM_MANIFEST"] = "f" * 64
            with self.assertRaisesRegex(ValueError, "unverified"):
                activate_runtime(Path(tmp))
            self.assertEqual(os.environ["HF_HUB_OFFLINE"], "1")
            fetch.assert_not_called()

    def test_recipe_closed(self):
        for engine in cache.FILES:
            for line in (cache.HERE / (engine + ".lock")).read_text().splitlines():
                self.assertRegex(line, r"^[A-Za-z0-9._-]+==[a-zA-Z0-9.+-]+( --hash=sha256:[a-f0-9]{64})+$")
            for name, (digest, size) in cache.FILES[engine].items():
                self.assertTrue(cache.HEX.fullmatch(digest) and size > 0)
                self.assertNotIn("/", name)


if __name__ == "__main__":
    unittest.main()
