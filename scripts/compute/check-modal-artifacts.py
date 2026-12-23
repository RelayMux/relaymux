"""Offline Modal SDK + ASGI checks. No remote methods, uploads or GPU work."""
import base64
import importlib.util
import json
import os
from pathlib import Path
import socket
import sys
import tempfile
from types import SimpleNamespace
from unittest.mock import Mock, AsyncMock, patch
import warnings

from fastapi.testclient import TestClient


ROOT = Path(__file__).resolve().parents[2] / "internal/compute/artifacts/modal"
CATALOG = json.loads((ROOT / "catalog.json").read_text(encoding="utf-8"))
SCORE = "X:1\nM:4/4\nL:1/4\nK:C\nCDEF|GABc|"
REF = "data:audio/wav;base64," + base64.b64encode(b"probe").decode()


def load_app(entry, scratch):
    runtime = entry["runtime"]
    file = scratch / runtime["artifact_file"]
    sections = sorted((ROOT / file.stem).glob("*.py"))
    if entry["modality"] == "image":
        sections.append(ROOT / "shared/image_tasks.py")
    file.write_text("\n\n".join(p.read_text(encoding="utf-8") for p in sections), encoding="utf-8")
    spec = importlib.util.spec_from_file_location(file.stem, file)
    module = importlib.util.module_from_spec(spec)
    sys.modules[file.stem] = module
    spec.loader.exec_module(module)
    assert module.APP_NAME == "rm-" + entry["slug"]
    assert module.GPU_SPEC == runtime["gpu"]
    assert module.SCALEDOWN_WINDOW == runtime["scaledown_window_sec"]
    assert module.ENABLE_GPU_SNAPSHOT == runtime["gpu_snapshot"]
    assert module.PROXY_AUTH and module.VOLUME_NAME == "relaymux-shared-models"
    assert callable(module.download_weights.remote)
    if "minimax-h3" in entry["slug"]:
        assert module.PUBLIC_MODEL_ID == runtime["model_id"]
        assert module.H3_TIER == runtime["deploy_env"]["RELAYMUX_H3_TIER"]
    return module


def verify_music_reference(worker, client):
    route = "/v1/audio/music"
    submit = worker.YuE2MusicWorker.return_value.generate_music_job.spawn
    plain = {"prompt": "piano", "duration": 30, "instrumental": True}
    for score in (None, SCORE):
        resp = client.post(route, json={**plain, "abc": score})
        assert resp.status_code == 202, resp.text
        assert submit.call_args.args[1]["abc"] == score
    submit.reset_mock()
    worker.SheetSage2Worker = Mock()
    transcribe = worker.SheetSage2Worker.return_value.transcribe_reference.remote
    transcribe.return_value = SCORE
    chain = worker.transcribe_then_generate.local
    worker.transcribe_then_generate = Mock()
    dispatch = worker.transcribe_then_generate.spawn
    for extra in ({"abc": SCORE}, {"cot": "off"}, {"reference_audio": "bad!"}, {"reference_audio_url": "https://invalid.test"}):
        resp = client.post(route, json={**plain, "reference_audio": REF, **extra})
        assert resp.status_code == 400, resp.text
    oversized = base64.b64encode(b"\x00" * (10 * 1024 * 1024 + 1)).decode()
    resp_big = client.post(route, json={**plain, "reference_audio": oversized})
    assert resp_big.status_code == 400, resp_big.text
    dispatch.assert_not_called()
    submit.assert_not_called()
    assert worker.DEFAULT_ACCESS_MODE == "public" and worker.COMMERCIAL_USE_ALLOWED is True
    assert worker.MAX_AUDIO_BYTES == 10 * 1024 * 1024
    # Verify all 5 score_status states & custom abc backfill / overlong truncation.
    assert worker.classify_abc_score(SCORE, cot="full", include_abc_score=True) == ("ready", SCORE)
    assert worker.classify_abc_score(SCORE, cot="off", include_abc_score=True) == ("disabled", None)
    assert worker.classify_abc_score(SCORE, cot="full", include_abc_score=False) == ("disabled", None)
    assert worker.classify_abc_score(None, cot="full", include_abc_score=True) == ("missing", None)
    assert worker.classify_abc_score("not a score", cot="full", include_abc_score=True) == ("invalid", None)
    st_trunc, txt_trunc = worker.classify_abc_score(SCORE, cot="full", include_abc_score=True, plan_truncated=True)
    assert st_trunc == "truncated" and txt_trunc == SCORE
    long_abc = "X:1\nM:4/4\nK:C\n" + ("CDEF|" * 8000)
    st_long, txt_long = worker.classify_abc_score(long_abc, cot="full", include_abc_score=True)
    assert st_long == "truncated" and txt_long and len(txt_long.encode("utf-8")) <= 32000
    # Verify custom abc backfill (when plan.abc is None) and decoded-frame duration_ms (ignores inaccurate container header).
    assert worker.classify_abc_score(None or SCORE, cot="full", include_abc_score=True) == ("ready", SCORE)
    with tempfile.NamedTemporaryFile(suffix=".mp3") as f:
        f.write(b"fake")
        f.flush()
        ffprobe_out = SimpleNamespace(returncode=0, stdout=json.dumps({
            "streams": [{"codec_name": "mp3", "sample_rate": "48000", "channels": 2}],
            "format": {"duration": "99.999", "bit_rate": "320000", "size": "4"},
        }), stderr="")
        ebur_out = SimpleNamespace(returncode=0, stdout="", stderr="I: -14.0 LUFS\nPeak: -1.0 dBFS\n")
        pcm_chunks = [b"\x00" * 65536, b"\x00" * 65536, b"\x00" * 65536, b"\x00" * 43392, b""]  # 240000 bytes = 60000 stereo s16le frames = 1250ms
        fake_proc = Mock()
        fake_proc.stdout.read = Mock(side_effect=pcm_chunks)
        fake_proc.stderr.read = Mock(return_value=b"")
        fake_proc.wait = Mock(return_value=0)
        with patch.object(worker.subprocess, "run", side_effect=[ffprobe_out, ebur_out]), \
             patch.object(worker.subprocess, "Popen", return_value=fake_proc):
            metrics = worker.probe_audio_metrics(Path(f.name))
        assert metrics["duration_ms"] == 1250 and metrics["duration_seconds"] == 1.25 and metrics["decoded_frames"] == 60000, metrics
    for mode in ("melody", "full"):
        resp = client.post(route, json={**plain, "reference_audio": REF, "cot": mode})
        assert resp.status_code == 202, resp.text
        chain(*dispatch.call_args.args)
        transcribe.assert_called_with(b"probe", mode == "melody")
        assert submit.call_args.args[1]["abc"] == SCORE
    submit.reset_mock()
    transcribe.return_value = ""
    failed = client.post(route, json={**plain, "reference_audio": REF})
    try:
        chain(*dispatch.call_args.args)
    except ValueError as exc:
        assert "Invalid transcribed score" in str(exc)
    else:
        raise AssertionError("an empty transcription must stop generation")
    submit.assert_not_called()
    check = client.get(route + "/" + failed.json()["id"]).json()
    assert check["status"] == "failed" and check["error"]["code"] == "reference_processing_failed"


def probe(entry, worker):
    runtime = entry["runtime"]
    endpoint = runtime["endpoint_protocol"]
    worker.jobs_dict = {}
    for name in list(vars(worker)):
        if name.endswith("Worker"):
            setattr(worker, name, Mock())
    worker.orchestrate_h3_upscale = Mock()
    worker.image_calls = Mock()
    worker.image_calls.put.aio = AsyncMock()
    api = worker.web_app.local()
    assert endpoint in {r.path for r in api.routes}
    with TestClient(api) as client:
        health = client.get("/health")
        assert health.status_code == 200, health.text
        assert health.json().get("gpu_awakened") is False, health.text
        slug = entry["slug"]
        body = {"prompt": "piano"}
        if slug == "yue2":
            verify_music_reference(worker, client)
            return
        if entry["modality"] == "image":
            for name in vars(worker):
                if name.endswith("Worker"):
                    for method in ("run_ocr", "upscale", "run_workflow", "split_layers"):
                        getattr(getattr(worker, name).return_value, method).spawn.aio = AsyncMock(
                            return_value=SimpleNamespace(object_id="fc-check"))
            body.update(task="ocr", image_base64="aW1hZ2U=")
        elif entry["modality"] == "audio":
            body.update(duration=30, instrumental=True)
        elif entry["modality"] == "llm":
            worker.VllmWorker.return_value.chat.remote.aio = AsyncMock(return_value={
                "id": "chatcmpl-probe", "model": runtime["model_id"], "created": 1,
                "choices": [{"message": {"role": "assistant", "content": "ok"}, "finish_reason": "stop"}],
                "usage": {"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
            })
            request = {"messages": [{"role": "user", "content": "hi"}]}
            assert client.post(endpoint, json=request).json()["usage"]["total_tokens"] == 2
            stream = client.post(endpoint, json={**request, "stream": True})
            assert "chat.completion.chunk" in stream.text and stream.text.endswith("data: [DONE]\n\n")
            return
        elif slug == "flashvsr-video":
            body.update(video_url="data:video/mp4;base64,dmlkZW8=")
        else:
            body.update(seconds=5, resolution="768p")
        result = client.post(endpoint, json=body)
        assert result.status_code == 202, (slug, result.status_code, result.text[:300])
        job = result.json()["id"]
        if entry["modality"] == "image":
            worker.image_calls.put.aio.assert_awaited_once()
            worker.image_calls.get.aio = AsyncMock(return_value=("fc-check", None))
            with patch.object(worker.modal.FunctionCall, "from_id") as lookup:
                call = lookup.return_value
                call.get.aio = AsyncMock(side_effect=[TimeoutError(), {"width": 1}])
                call.cancel.aio = AsyncMock()
                path = "/v1/image-jobs/" + job
                assert client.get(path).json()["status"] == "in_progress"
                assert client.get(path).json()["status"] == "completed"
                assert client.post(path + "/cancel").json()["status"] == "cancelled"
        else:
            path = endpoint + "/" + job
            assert client.get(path).json()["status"] == "queued"
            assert client.post(path + "/cancel").json()["status"] == "cancelled"


def main():
    warnings.filterwarnings("ignore", message="The .*function is executing locally.*")
    with tempfile.TemporaryDirectory() as tmp, patch.object(socket, "getaddrinfo", side_effect=AssertionError("offline")):
        for entry in CATALOG:
            env = {"RELAYMUX_APP_NAME": "rm-" + entry["slug"], "RELAYMUX_AUTH_SECRET_NAME": "rm-test",
                   "RELAYMUX_PROXY_AUTH": "true", **entry["runtime"].get("deploy_env", {})}
            with patch.dict(os.environ, env):
                probe(entry, load_app(entry, Path(tmp)))
                print("ok", entry["slug"])


if __name__ == "__main__":
    main()
