"""Offline media runner, closed input boundaries and persisted output contracts."""
import asyncio
import base64
import hashlib
import json
import os
from pathlib import Path
import runpy
import socket
import sys
import tempfile
import time
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import httpx
from fastapi import HTTPException

ROOT = Path(__file__).resolve().parents[2] / "internal" / "compute" / "workloads"
sys.path.insert(0, str(ROOT))
import prepared
from relaymux_worker import Revision, decode_plan
from runners import RUNNERS
from runners.ace_step import AceStep, ace_options, configure_allocator, encode_audio
from runners.flashvsr import FlashVSR, MediaRunner, fetch_media, output_size, public_addresses, video_options
from runners.minimax_music3 import DISCLOSURE, MiniMaxMusic3, hard_timeout, music_options


class PortableBatch2(unittest.TestCase):
    def setUp(self):
        offline = patch.dict(os.environ, {"HF_HUB_OFFLINE": "1", "TRANSFORMERS_OFFLINE": "1"})
        offline.start()
        self.addCleanup(offline.stop)

    def test_catalog_protocols_and_memory(self):
        expected = {
            "ace-step-1-5": (AceStep, "ace-step-music", "/v1/audio/music", 24576, "ca1e85fe9430179831e6bc6be790c332190a3866"),
            "minimax-music-3": (MiniMaxMusic3, "managed-music", "/v1/audio/music", 49152, "b287191d2310753e8774aa9a9f9a177bc7bb7aef"),
            "flashvsr-video": (FlashVSR, "managed-video", "/v1/videos", 49152, "b515ffc6dba57fdc9ad84c66cadd87d05f27590a"),
        }
        self.assertEqual({k for k in RUNNERS if issubclass(RUNNERS[k], MediaRunner) and not prepared.PORTABLE[k].get("pipeline")}, expected.keys())
        for engine, (cls, plugin, endpoint, vram, commit) in expected.items():
            spec = prepared.PORTABLE[engine]
            self.assertIs(RUNNERS[engine], cls)
            self.assertEqual((spec["plugin"], spec["endpoint"], spec["vram"], spec["commit"]), (plugin, endpoint, vram, commit))
            with patch.dict(prepared.FILES, {engine: {"fixture": ("a" * 64, 4)}}):
                plan = {"engine": engine, "weights": prepared.weights(engine), "endpoint": endpoint, "model": spec["model"],
                        "memory_mib": spec["memory_mib"], "job_timeout": spec["timeout"], "config": {"snapshot_mode": "off"}}
                encode = lambda value: base64.b64encode(json.dumps(value).encode())
                self.assertEqual(decode_plan(encode(plan), engine), plan)
                with self.assertRaises(ValueError):
                    decode_plan(encode(dict(plan, job_timeout=90)), engine)
                if engine == "minimax-music-3":
                    with self.assertRaises(ValueError):
                        decode_plan(encode(dict(plan, config={"snapshot_mode": "gpu"})), engine)

    def test_ace_step_inputs_and_snapshot_allocator(self):
        for fmt in ("wav", "mp3", "flac"):
            options = ace_options({"prompt": "test", "audio_format": fmt, "duration": 120, "bpm": 103})
            self.assertEqual((options["format"], options["duration"], options["bpm"]), (fmt, 120, 103))
        options = ace_options({"prompt": "cover test", "reference_audio_url": "https://music.example.test/song.wav",
                               "reference_mode": "cover_nofsq", "audio_cover_strength": .4, "key_scale": "Am"})
        self.assertEqual((options["mode"], options["strength"], options["key"]), ("cover", .4, "A minor"))
        for entry in ({"duration": float("inf")}, {"duration": 481}, {"bpm": 301}, {"audio_format": "ogg"},
                      {"reference_mode": "cover"}, {"reference_audio": "file:///tmp/test"},
                      {"reference_audio": "https://music.example.test/ref.wav", "cover_strength": .5}):
            with self.subTest(entry=entry), self.assertRaises(ValueError):
                ace_options(dict(entry, prompt="test"))
        with patch.dict(os.environ, {"PYTORCH_CUDA_ALLOC_CONF": "expandable_segments:True", "PYTORCH_ALLOC_CONF": "backend:cudaMallocAsync"}):
            configure_allocator()
            self.assertEqual(os.environ["PYTORCH_CUDA_ALLOC_CONF"], "expandable_segments:False")
            self.assertEqual(os.environ["PYTORCH_ALLOC_CONF"], "expandable_segments:False")

    def test_modal_sdk_media_startup_policy(self):
        for engine, gpu, mode in (("ace-step-1-5", "L4", "gpu"), ("minimax-music-3", "L40S", "off"),
                                  ("flashvsr-video", "L40S", "off")):
            model = prepared.PORTABLE[engine]
            plan = dict(engine=engine, endpoint=model["endpoint"], memory_mib=model["memory_mib"],
                        job_timeout=model["timeout"], weight_bytes=8 << 30,
                        config=dict(snapshot_mode=mode, min_workers=0, max_workers=1, concurrency=1, idle_seconds=15))
            env = dict(RELAYMUX_APP_NAME="rm-test-batch2", RM_IMAGE="ghcr.io/example/worker@sha256:" + "b" * 64,
                       RM_ENGINE=engine, RM_MANIFEST="a" * 64, RM_IMAGE_RUNTIME="d" * 64, RM_VOLUME="test-volume",
                       RM_GPU=gpu, RM_PLAN=base64.b64encode(json.dumps(plan).encode()).decode())
            with patch.dict(os.environ, env, clear=True):
                adapter = runpy.run_path(str(ROOT.parent / "adapters" / "modal_app.py"))
            config = adapter["gpu_options"]
            self.assertEqual((config["gpu"], config["memory"], config["timeout"]),
                             (gpu, model["memory_mib"], max(750, model["timeout"] + 30)))
            self.assertEqual(config["enable_memory_snapshot"], mode == "gpu")
            if mode == "gpu":
                self.assertEqual(adapter["settings"]["PYTORCH_CUDA_ALLOC_CONF"], "expandable_segments:False")

    def test_minimax_deadline_and_encoder_disclosure(self):
        self.assertEqual([hard_timeout(v) for v in (10, 30, 60, 300)], [180, 180, 270, 990])
        spec = music_options({"input": "a lyric", "duration_seconds": 45, "seed": 2**40})
        self.assertEqual((spec["max_tokens"], spec["seed"]), (1125, 2**40))
        with self.assertRaises(ValueError):
            music_options({"prompt": "test", "duration": 301})
        tags = {"artist": DISCLOSURE["model_name"], "comment": DISCLOSURE["ai_generated_disclosure"], "copyright": DISCLOSURE["license"]}
        for fmt in ("wav", "mp3", "flac"):
            with patch("runners.ace_step.subprocess.run") as execute:
                encode_audio(Path("fixture.wav"), Path("out"), fmt, 32000, time.monotonic() + 30, tags)
                cmd = execute.call_args.args[0]
                self.assertTrue(all(f"{key}={value}" in cmd for key, value in tags.items()))
                self.assertIn("file,pipe", cmd)
                self.assertEqual(cmd[-3:], [fmt, "-n", "out"])

    def test_flashvsr_input_and_ssrf(self):
        for res, dimensions in (("1080p", (1920, 1080)), ("2k", (2560, 1440))):
            _, mode, size, color, chunk, seed = video_options({"video_url": "https://video.example.test/a.mp4", "resolution": res, "variant": "base"})
            self.assertEqual((mode, color, chunk, seed), ("base", "wavelet", 16, 1))
            self.assertEqual(output_size(1280, 720, size), dimensions)
        for url in ("http://public.example/x", "file:///tmp/x", "https://user@public.example/x",
                    "https://public.example:1234/x", "https://public.example/x#a", "https://public.example\\evil/x"):
            with self.subTest(url=url), self.assertRaises(ValueError):
                video_options({"video_url": url})
        def entry(ip):
            return (socket.AF_INET6 if ":" in ip else socket.AF_INET, socket.SOCK_STREAM, socket.IPPROTO_TCP, "", (ip, 443))
        for private in ("127.0.0.1", "169.254.169.254", "10.0.0.1", "100.64.0.1", "224.0.0.1", "::1", "::ffff:8.8.8.8", "64:ff9b::a00:1"):
            with self.subTest(private=private), patch.object(socket, "getaddrinfo", return_value=[entry("8.8.8.8"), entry(private)]):
                with self.assertRaises(ValueError):
                    public_addresses("mixed.example.test")
        with tempfile.TemporaryDirectory() as folder, patch("runners.flashvsr.public_addresses", return_value=["8.8.8.8"]), \
                patch("runners.flashvsr.PinnedHTTPS") as connect:
            connect.return_value.getresponse.return_value = SimpleNamespace(status=302, getheader=lambda k, *default: None)
            with self.assertRaises(ValueError):
                fetch_media("https://video.example.test/x", Path(folder) / "inside", deadline=time.monotonic() + 10,
                            maximum=1024, allowed_inline=set())
            connect.assert_called_once()
            self.assertEqual(connect.call_args.args[:2], ("video.example.test", "8.8.8.8"))

    def test_cpu_prepared_only_and_equal_length_tampering(self):
        fixture = b"good"
        sha = hashlib.sha256(fixture).hexdigest()
        with tempfile.TemporaryDirectory() as temp, patch.dict(prepared.FILES), patch.object(prepared, "fetch") as fetch:
            root = Path(temp)
            for engine in ("ace-step-1-5", "minimax-music-3", "flashvsr-video"):
                spec = prepared.PORTABLE[engine]
                profile = root / "files.json"
                profile.write_text(json.dumps({engine: {k: {"sha256": sha, "size": len(fixture)} for k in spec["required"]}}), encoding="utf-8")
                prepared.load_portable_files(profile)
                for name in spec["required"]:
                    asset = root / sha / name
                    asset.parent.mkdir(parents=True, exist_ok=True)
                    asset.write_bytes(fixture)
                self.assertEqual(prepared.populate(root, prepared.FILES[engine], engine, verify_only=True), 0)
                asset.write_bytes(b"evil")
                with self.assertRaises(ValueError):
                    prepared.populate(root, prepared.FILES[engine], engine, verify_only=True)
                asset.unlink()
                with self.assertRaises(ValueError):
                    prepared.populate(root, prepared.FILES[engine], engine, verify_only=True)
            fetch.assert_not_called()

    def test_binary_result_cas_and_scoped_upload(self):
        class FakeMusic(MediaRunner):
            def validate_inputs(self, inputs):
                if set(inputs) != {"prompt"}:
                    raise ValueError

            def render(self, inputs, file, deadline):
                self.calls += 1
                file.write_bytes(b"fixture" * (1 << 18))
                return dict(format="flac", duration_seconds=30, metadata=DISCLOSURE)

        runner = FakeMusic(prepared.PORTABLE["minimax-music-3"])
        runner.calls, runner.root = 0, ROOT
        root = "https://s3.example.test/test/"
        key = "a" * 64
        model = "minimax-music-3"
        plan = {"engine": model, "model": model, "artifact": "build-media", "delivery_root": hashlib.sha256(root.encode()).hexdigest()}
        body = json.dumps({"model": model, "prompt": "fixture"}).encode()
        request = {"key": key, "deadline": time.time() + 180, "trial": False, "request_id": "native-job", "artifact": "build-media",
                   "payload": base64.b64encode(body).decode(), "digest": hashlib.sha256(body).hexdigest(),
                   "urls": {k: root + key + "/" + p + "?X-Amz-Signature=fixture" for k, p in
                            (("claim", "claim"), ("read_claim", "claim"), ("progress", "progress"), ("result", "result"), ("media", "media"))}}
        request["urls"]["media"] += "&X-Amz-SignedHeaders=host%3Bif-none-match"
        records = {}
        order = []
        async def storage(req):
            self.assertEqual(req.url.host, "s3.example.test")
            key = req.url.path.rsplit("/", 1)[-1]
            if req.method == "GET":
                return httpx.Response(200, json=records[key])
            if req.headers.get("If-None-Match") == "*" and key in records:
                return httpx.Response(412)
            raw = await req.aread()
            if key == "media":
                self.assertEqual(int(req.headers["Content-Length"]), len(raw))
                self.assertEqual(req.headers["If-None-Match"], "*")
            records[key] = raw if key == "media" else json.loads(raw)
            order.append(key)
            return httpx.Response(200)

        original = httpx.AsyncClient
        async def run():
            handler = Revision(plan, None, None, asyncio.Lock(), runner)
            with patch.object(httpx, "AsyncClient", side_effect=lambda **kw: original(transport=httpx.MockTransport(storage), **kw)):
                invalid = dict(request, urls=dict(request["urls"], media=request["urls"]["media"].replace("s3.example.test", "other.example.test")))
                with self.assertRaises(HTTPException):
                    await handler.submit(invalid)
                self.assertEqual((await handler.submit(request)).status_code, 202)
                self.assertEqual((await handler.submit(request)).status_code, 202)
        asyncio.run(run())
        self.assertEqual(runner.calls, 1)
        self.assertLess(order.index("media"), order.index("result"))
        result = records["result"]["result"]
        self.assertEqual(result["sha256"], hashlib.sha256(records["media"]).hexdigest())
        self.assertEqual(result["metadata"], DISCLOSURE)
        self.assertNotIn("media_b64", result)


if __name__ == "__main__":
    unittest.main(verbosity=2)
