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


def load_app(entry, scratch, expected_volume="relaymux-shared-models"):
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
    assert module.APP_NAME == os.environ["RELAYMUX_APP_NAME"]
    assert module.GPU_SPEC == runtime["gpu"]
    assert module.SCALEDOWN_WINDOW == runtime["scaledown_window_sec"]
    assert module.ENABLE_GPU_SNAPSHOT == runtime["gpu_snapshot"]
    assert module.PROXY_AUTH and module.VOLUME_NAME == expected_volume, (module.VOLUME_NAME, expected_volume)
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

    # Verify Arm 2 instrumental pipeline: alias validation, duration-scaled planner tags, Vocal->Ins ABC transfer,
    # pure-Python safetensors header verification, and semantic-only LoRA orchestration.
    assert worker._RUNTIME_ENV["RELAYMUX_SHARED_VOLUME"] == worker.VOLUME_NAME
    assert client.post(route, json={"prompt": "flute", "is_instrumental": True}).status_code == 202
    assert client.post(route, json={"prompt": "flute", "instrumental": True, "is_instrumental": False}).status_code == 400
    assert worker.normalize_music_spec({"prompt": "flute", "instrumental": True, "duration": 30})["lyrics"] == "[Intro]\n\n[Chorus]\n\n[Outro]\n"
    assert worker.normalize_music_spec({"prompt": "flute", "instrumental": True, "duration": 60})["lyrics"] == "[Intro]\n\n[Verse]\n\n[Chorus]\n\n[Outro]\n"
    assert worker.normalize_music_spec({"prompt": "flute", "instrumental": True, "duration": 120})["lyrics"].count("[Chorus]") == 2

    native_two_voice = "\n".join([
        "X:1", "T:", "M:4/4", "L:1/32", "Q:1/4=96",
        'V: Vocal clef=treble name="Vocal Melody" snm="Vocal"',
        'V: Ins clef=treble name="Ins Melody" snm="Inst."',
        "K:D",
        "% intro",
        "V: Vocal", '"D"z32|"A"z32|',
        "V: Ins", "D8F8A8d8|e8c8A8E8|",
        "% verse",
        "V: Vocal", '"D"d8B8A8F8|"G"G16B16|',
        "V: Ins", "z32|D8z24|",
    ]) + "\n"
    conv_abc, conv_info = worker.convert_abc_vocal_to_ins(native_two_voice, keep_chords=True)
    assert conv_info["vocal_notes_before"] == 6 and conv_info["vocal_notes_after"] == 0, conv_info
    assert conv_info["ins_notes_before"] == 9 and conv_info["ins_notes_after"] == 14, conv_info
    assert conv_info["has_chords"] is True
    assert worker.extract_abc_lyric_tags(conv_abc) == "[Intro]\n\n[Verse]\n"
    parsed_conv = worker.parse_yue2_abc(conv_abc)
    assert len(parsed_conv.voices["Vocal"].notes) == 0 and len(parsed_conv.voices["Ins"].notes) == 14
    assert len(parsed_conv.voices["Vocal"].chords) >= 4
    # Verify pure-Python safetensors tensor counter (used on torch-free CPU downloader).
    with tempfile.TemporaryDirectory() as sf_dir:
        sf_path = Path(sf_dir) / "sample.safetensors"
        hdr = json.dumps({"__metadata__": {"k": "v"}, "a": {"dtype": "F32", "shape": [1], "data_offsets": [0, 4]},
                          "b": {"dtype": "F32", "shape": [1], "data_offsets": [4, 8]}}).encode("utf-8")
        sf_path.write_bytes(worker.struct.pack("<Q", len(hdr)) + hdr + b"\x00" * 8)
        assert worker._count_safetensors_tensors(sf_path) == 2
    # Verify _YuE2Engine.generate_to_file applies Vocal->Ins + LoRA ONLY on instrumental=True semantic stage.
    stages_seen = []
    @worker.contextlib.contextmanager
    def fake_lora(_model, _entries, _scale):
        stages_seen.append("lora_enter")
        try:
            yield
        finally:
            stages_seen.append("lora_exit")
    eng = object.__new__(worker._YuE2Engine)
    eng.gpu_name, eng.boot_rss_gib = "FakeL4", 1.0
    eng._inst_lora_entries, eng._inst_lora_scale = [("dummy",)], 2.0
    fake_pipe = Mock()
    fake_pipe._request.side_effect = lambda **kw: SimpleNamespace(**kw)
    def fake_plan(request=None, **_kw):
        if request.abc:
            return SimpleNamespace(abc=request.abc, abc_ids=[1, 2], timing={"seconds": 0.0, "output_tokens": 0}, truncated=False)
        stages_seen.append("plan")
        return SimpleNamespace(abc=native_two_voice, abc_ids=[1, 2, 3], timing={"seconds": 1.0, "output_tokens": 10}, truncated=False)
    fake_pipe.plan.side_effect = fake_plan
    fake_pipe._load_model.return_value = Mock()
    fake_pipe.generate_semantic.side_effect = lambda plan, **_kw: (stages_seen.append("semantic"), SimpleNamespace(plan=plan, tokens=[1] * 250, timing={"seconds": 1.0, "output_tokens": 250}, truncated=False))[1]
    fake_pipe.synthesize.side_effect = lambda _sem, **_kw: (stages_seen.append("nar"), "latents")[1]
    fake_pipe.decode.side_effect = lambda _lat: (stages_seen.append("vae"), [0.0])[1]
    eng.pipe = fake_pipe
    fake_torch = SimpleNamespace(cuda=SimpleNamespace(is_available=lambda: False, reset_peak_memory_stats=lambda: None, synchronize=lambda: None, max_memory_allocated=lambda: 0, max_memory_reserved=lambda: 0))
    fake_proto = SimpleNamespace(GenerationConfig=lambda **_kw: SimpleNamespace())
    with patch.dict(sys.modules, {"torch": fake_torch, "yue2": SimpleNamespace(), "yue2.protocol": fake_proto}), \
         patch.object(worker, "apply_lora_inplace", fake_lora), \
         patch.object(worker, "encode_audio_file"), \
         patch.object(worker, "probe_audio_metrics", return_value={"sample_rate": 48000, "channels": 2, "duration_seconds": 10.0, "duration_ms": 10000, "size_bytes": 1000, "true_peak_dbtp": -1.0, "integrated_lufs": -14.0}):
        inst_res = eng.generate_to_file(worker.normalize_music_spec({"prompt": "flute", "instrumental": True, "duration": 10}), Path("x.mp3"), job_label="inst")
        assert inst_res["instrumental_mode"] == "score_transfer_lora", inst_res
        assert stages_seen == ["plan", "lora_enter", "semantic", "lora_exit", "nar", "vae"], stages_seen
        stages_seen.clear()
        voc_res = eng.generate_to_file(worker.normalize_music_spec({"prompt": "pop", "lyrics": "[Verse]\nhello", "instrumental": False, "duration": 10}), Path("y.mp3"), job_label="voc")
        assert voc_res["instrumental_mode"] == "none", voc_res
        assert stages_seen == ["plan", "semantic", "nar", "vae"], stages_seen


def verify_music_transcription(worker, client, scratch):
    route = "/v1/audio/music/transcriptions"
    inputs_dir = scratch / "ss2-inputs"
    outputs_dir = scratch / "ss2-outputs"
    worker.INPUTS_DIR = str(inputs_dir)
    worker.OUTPUTS_DIR = str(outputs_dir)
    worker.weights_vol = Mock()
    assert worker.DEFAULT_ACCESS_MODE == "public" and worker.COMMERCIAL_USE_ALLOWED is True
    assert worker.ENABLE_GPU_SNAPSHOT is True and worker.INFERENCE_HARD_TIMEOUT_SEC == 240
    assert worker.WORKER_TIMEOUT == 360 and worker.SCALEDOWN_WINDOW == 15
    assert worker._GPU_ENV["HF_HUB_OFFLINE"] == "1" and worker._GPU_ENV["TRANSFORMERS_OFFLINE"] == "1"

    models_resp = client.get("/v1/models")
    assert models_resp.status_code == 200
    assert models_resp.json()["data"][0]["capabilities"]["music_transcription"]["max_upload_bytes"] == 134217728

    # Reject non-audio bytes (415) and unsupported output_formats (400).
    bad_fmt = client.post(route, data={"output_formats": '["beats","unknown"]'}, files={"file": ("a.wav", b"RIFF\x24\x00\x00\x00WAVEfmt ", "audio/wav")})
    assert bad_fmt.status_code == 400, bad_fmt.text
    bad_magic = client.post(route, files={"file": ("fake.wav", b"\x89PNG\r\n\x1a\nnot-audio-payload", "audio/wav")})
    assert bad_magic.status_code == 415, bad_magic.text

    # Valid WAV upload spawns GPU worker and supports cancel + cleanup.
    submit = worker.SheetSage2Worker.return_value.transcribe_job.spawn
    ok_resp = client.post(route, data={"model": "sheetsage2", "output_formats": '["beats","melody","abc","midi","events"]'},
                          files={"file": ("song.wav", b"RIFF\x24\x00\x00\x00WAVEfmt-probe", "audio/wav")})
    assert ok_resp.status_code == 202, ok_resp.text
    job_id = ok_resp.json()["id"]
    submit.assert_called_once()
    assert client.get(f"{route}/{job_id}").json()["status"] == "queued"
    assert client.post(f"{route}/{job_id}/cancel").json()["status"] == "cancelled"
    assert not any(inputs_dir.iterdir()), "queued cancel must remove staged input"

    # Verify decoded PCM duration_ms probe ignores wrong container headers.
    with tempfile.NamedTemporaryFile(suffix=".mp3") as f:
        f.write(b"fake")
        f.flush()
        ffprobe_out = SimpleNamespace(returncode=0, stdout=json.dumps({"streams": [{"sample_rate": "48000", "channels": 2}]}), stderr="")
        fake_proc = Mock()
        fake_proc.stdout.read = Mock(side_effect=[b"\x00" * 192000, b""])  # 48000 stereo s16le frames = 1000ms
        fake_proc.stderr.read = Mock(return_value=b"")
        fake_proc.wait = Mock(return_value=0)
        with patch.object(worker.subprocess, "run", return_value=ffprobe_out), \
             patch.object(worker.subprocess, "Popen", return_value=fake_proc):
            assert worker.probe_decoded_duration_ms(Path(f.name)) == 1000

    # Verify 8-format parser mapping: leading silence, pickup beat, meter change, overlapping tracks,
    # empty melody, isolated ABC failure -> partial=True, and all-failed error.
    sc = scratch / "parse-case"
    sc.mkdir(parents=True, exist_ok=True)
    # Leading 2.5s silence, pickup beat at 2.5s before first downbeat at 3.0s, meter change 4/4 -> 3/4 at 5.0s.
    (sc / "beat.lab").write_text("2.500\n3.000\n3.500\n4.000\n4.500\n5.000\n5.500\n6.000\n99.000\n", encoding="utf-8")
    (sc / "downbeat.lab").write_text("3.000 4/4\n5.000 3/4\n", encoding="utf-8")
    (sc / "melody_full.lab").write_text("2.500 3.200 60 0\n2.500 3.500 64 1\n4.000 4.500 67 9\n", encoding="utf-8")
    (sc / "chord.lab").write_text("3.000 5.000 C:maj\n5.000 7.000 G:maj\n", encoding="utf-8")
    (sc / "key.lab").write_text("0.000 10.000 C major\n", encoding="utf-8")
    (sc / "structure.lab").write_text("0.000 3.000 intro\n3.000 10.000 verse\n", encoding="utf-8")
    (sc / "score.abc").write_text(SCORE + "\n", encoding="utf-8")
    (sc / "transcription.mid").write_bytes(b"MThd\x00\x00\x00\x06\x00\x01\x00\x01\x00\x60")
    (sc / "events.json").write_text(json.dumps({"events": [{"type": "beat", "time_ms": 3000}]}), encoding="utf-8")

    full_out = scratch / "out-full"
    built = worker.build_transcription_outputs(
        task_id="tsk_1", model_id="sheetsage2", duration_ms=10000,
        output_formats=list(worker.KNOWN_OUTPUT_FORMATS),
        scratch_dir=sc, transcribe_result={}, out_dir=full_out,
    )
    assert built["metadata"]["partial"] is False
    assert [o["type"] for o in built["outputs"]] == ["analysis", "abc", "midi", "events"]
    analysis = json.loads((full_out / "analysis.json").read_text(encoding="utf-8"))
    assert analysis["schema_version"] == "1.0" and analysis["duration_ms"] == 10000
    beats = analysis["beats"]
    assert beats[0]["time_ms"] == 2500 and beats[0]["beat_in_bar"] is None  # leading silence + pickup beat
    assert beats[1]["time_ms"] == 3000 and beats[1]["beat_in_bar"] == 1 and beats[1]["meter"] == [4, 4]
    assert beats[5]["time_ms"] == 5000 and beats[5]["beat_in_bar"] == 1 and beats[5]["meter"] == [3, 4]
    assert [b["time_ms"] for b in beats if b["beat_in_bar"] == 1] == analysis["downbeats_ms"] == [3000, 5000]
    assert all(0 <= b["time_ms"] < 10000 for b in beats)
    assert [n["track"] for n in analysis["melody"]] == ["vocal", "instrumental", "unknown"]

    # Also verify native 4-column SheetSage2 beat.lab format: time_sec, beat_in_bar, meter_num, meter_den.
    sc4 = scratch / "parse-native4"
    sc4.mkdir(parents=True, exist_ok=True)
    (sc4 / "beat.lab").write_text("2.500\t4\t4\t4\n3.000\t1\t4\t4\n3.500\t2\t4\t4\n5.000\t1\t3\t4\n", encoding="utf-8")
    (sc4 / "downbeat.lab").write_text("3.000\n5.000\n", encoding="utf-8")
    b4, db4 = worker.parse_beats_and_downbeats(sc4 / "beat.lab", sc4 / "downbeat.lab", 10000)
    assert b4[0] == {"time_ms": 2500, "beat_in_bar": 4, "meter": [4, 4]}
    assert b4[1] == {"time_ms": 3000, "beat_in_bar": 1, "meter": [4, 4]}
    assert b4[3] == {"time_ms": 5000, "beat_in_bar": 1, "meter": [3, 4]}
    assert db4 == [3000, 5000]

    # Empty melody -> format_status["melody"] == "empty" & melody == [] & partial == False.
    (sc / "melody_full.lab").write_text("", encoding="utf-8")
    empty_mel = worker.build_transcription_outputs(
        task_id="tsk_2", model_id="sheetsage2", duration_ms=10000,
        output_formats=["melody"], scratch_dir=sc, transcribe_result={}, out_dir=scratch / "out-empty-mel",
    )
    assert empty_mel["metadata"]["format_status"]["melody"] == "empty" and empty_mel["metadata"]["partial"] is False
    assert json.loads((scratch / "out-empty-mel/analysis.json").read_text(encoding="utf-8"))["melody"] == []

    # Isolated ABC export failure -> partial=True, other outputs survive.
    partial_out = worker.build_transcription_outputs(
        task_id="tsk_3", model_id="sheetsage2", duration_ms=10000,
        output_formats=["beats", "abc", "midi"], scratch_dir=sc,
        transcribe_result={"abc_error": "quantization failed"}, out_dir=scratch / "out-partial",
    )
    assert partial_out["metadata"]["partial"] is True
    assert partial_out["metadata"]["format_status"] == {"beats": "ready", "abc": "failed", "midi": "ready"}
    assert partial_out["metadata"]["format_errors"]["abc"]["code"] == "abc_export_failed"
    assert [o["type"] for o in partial_out["outputs"]] == ["analysis", "midi"]

    # All-failed single-format request raises RuntimeError with abc_export_failed.
    try:
        worker.build_transcription_outputs(
            task_id="tsk_4", model_id="sheetsage2", duration_ms=10000,
            output_formats=["abc"], scratch_dir=sc,
            transcribe_result={"abc_error": "quantization failed"}, out_dir=scratch / "out-allfail",
        )
    except RuntimeError as exc:
        assert "abc_export_failed" in str(exc)
    else:
        raise AssertionError("expected RuntimeError when all formats fail")


def verify_voxcpm2_speech(worker, client, scratch):
    route = "/v1/audio/speech"
    assert worker.DEFAULT_ACCESS_MODE == "public" and worker.COMMERCIAL_USE_ALLOWED is True
    assert worker.ENABLE_GPU_SNAPSHOT is True and worker.SCALEDOWN_WINDOW == 15
    assert worker._GPU_ENV["HF_HUB_OFFLINE"] == "1" and worker._GPU_ENV["TRANSFORMERS_OFFLINE"] == "1"
    assert worker._GPU_ENV["PYTORCH_CUDA_ALLOC_CONF"] == "expandable_segments:False"
    assert worker._RUNTIME_ENV["RELAYMUX_SHARED_VOLUME"] == worker.VOLUME_NAME

    models_resp = client.get("/v1/models")
    assert models_resp.status_code == 200, models_resp.text
    caps = models_resp.json()["data"][0]["capabilities"]["speech"]
    assert caps["sample_rate"] == 48000 and caps["supports_voice_cloning"] is True

    # Reject empty input, invalid format, conflicting format aliases, URL reference, private URI, non-audio magic.
    bad_wav = base64.b64encode(b"\x89PNG\r\n\x1a\nnot-audio-payload").decode()
    for bad in (
        {"input": "   "},
        {"input": "hello", "response_format": "ogg"},
        {"input": "hello", "response_format": "mp3", "audio_format": "wav"},
        {"input": "hello", "speed": 3.5},
        {"input": "hello", "prompt_text": "needs ref"},
        {"input": "hello", "reference_audio_url": "https://example.test/ref.wav"},
        {"input": "hello", "reference_audio": "volume://secret/ref.wav"},
        {"input": "hello", "reference_audio": bad_wav},
    ):
        resp = client.post(route, json=bad)
        assert resp.status_code == 400, (bad, resp.status_code, resp.text)

    # Anti-BGM promo prompt hygiene & decimal-safe long-text chunking.
    sanitized_promo = worker.sanitize_style_prompt("低沉浑厚电影预告片配乐(史诗)商业宣传片男声", has_reference=False)
    for forbidden in ("预告片", "宣传片", "配乐", "(", ")"):
        assert forbidden not in sanitized_promo, sanitized_promo
    assert "干声" in sanitized_promo, sanitized_promo

    long_zh = (
        "2026年第四季度，开源语音模型推理成本下降了68.5%。"
        "以Modal平台为例，单张L4显卡每小时只需0.8美元，就能跑出录音棚级质感。"
        "现在进入第二段长文播报，测试多段智能分句与首段音色锚定是否稳定一致。"
    )
    chunks = worker.chunk_speech_text(long_zh, max_cjk_chars=45)
    assert len(chunks) >= 2, chunks
    assert any("68.5%" in c for c in chunks) and any("0.8美元" in c for c in chunks), chunks

    # Valid VoiceDesign submit & Controllable Clone submit (valid WAV magic) + cancel.
    submit = worker.VoxCPM2Worker.return_value.synthesize_speech_job.spawn
    ok_design = client.post(route, json={"input": long_zh, "voice": "zh_promo_male", "response_format": "mp3"})
    assert ok_design.status_code == 202, ok_design.text
    job_id = ok_design.json()["id"]
    assert client.get(f"{route}/{job_id}").json()["status"] == "queued"
    assert client.post(f"{route}/{job_id}/cancel").json()["status"] == "cancelled"

    valid_wav = "data:audio/wav;base64," + base64.b64encode(b"RIFF\x24\x00\x00\x00WAVEfmt-probe").decode()
    ok_clone = client.post(route, json={"input": "Hello world!", "instructions": "excited angry drama", "reference_audio": valid_wav})
    assert ok_clone.status_code == 202, ok_clone.text
    clone_spec = submit.call_args.args[1]
    assert clone_spec["mode"] == "controllable_clone" and submit.call_args.args[2].startswith(b"RIFF")

    # Verify Chunk-1 timbre anchor locking in multi-chunk pure VoiceDesign!
    gen_calls = []
    fake_model = Mock()
    def fake_generate(**kw):
        gen_calls.append(kw)
        return [0.0, 0.1, -0.1, 0.0]
    fake_model.generate.side_effect = fake_generate
    fake_sf = SimpleNamespace(write=lambda p, data, sr, subtype=None: Path(p).write_bytes(b"RIFF\x00\x00\x00\x00WAVE"))
    fake_torch = SimpleNamespace(manual_seed=lambda s: None, cuda=SimpleNamespace(is_available=lambda: False, manual_seed_all=lambda s: None))
    with patch.dict(sys.modules, {"soundfile": fake_sf, "torch": fake_torch}), \
         patch.object(worker, "concat_audio_chunks", side_effect=lambda arrs, sample_rate=48000: arrs):
        worker.synthesize_voxcpm2_chunks(
            fake_model,
            {"chunks": ["第一段播报。", "第二段播报。", "第三段播报。"], "sanitized_style": "沉稳男声，安静录音棚无背景音纯净干声", "cfg_value": 2.0, "inference_timesteps": 10, "seed": 7},
            None,
            scratch,
            {"name": "init"},
            sample_rate=48000,
        )
    assert len(gen_calls) == 3
    assert "reference_wav_path" not in gen_calls[0]
    assert str(gen_calls[1].get("reference_wav_path", "")).endswith("voice_design_anchor_chunk0.wav")
    assert str(gen_calls[2].get("reference_wav_path", "")).endswith("voice_design_anchor_chunk0.wav")


def verify_indextts25_speech(worker, client, scratch):
    route = "/v1/audio/speech"
    assert worker.DEFAULT_ACCESS_MODE == "public" and worker.COMMERCIAL_USE_ALLOWED is True
    assert worker.ENABLE_GPU_SNAPSHOT is True and worker.SCALEDOWN_WINDOW == 15
    assert worker.NATIVE_SAMPLE_RATE == 22050
    assert worker._GPU_ENV["HF_HUB_OFFLINE"] == "1" and worker._GPU_ENV["TRANSFORMERS_OFFLINE"] == "1"
    assert worker._GPU_ENV["PYTORCH_CUDA_ALLOC_CONF"] == "expandable_segments:False"
    assert worker._RUNTIME_ENV["RELAYMUX_SHARED_VOLUME"] == worker.VOLUME_NAME

    models_resp = client.get("/v1/models")
    assert models_resp.status_code == 200, models_resp.text
    caps = models_resp.json()["data"][0]["capabilities"]["speech"]
    assert caps["supports_emo_audio"] is True and caps["supports_duration_factor"] is True and caps["supports_target_duration_ms"] is True

    valid_wav = "data:audio/wav;base64," + base64.b64encode(b"RIFF\x24\x00\x00\x00WAVEfmt-spk").decode()
    emo_wav = "data:audio/wav;base64," + base64.b64encode(b"RIFF\x24\x00\x00\x00WAVEfmt-emo").decode()
    bad_png = base64.b64encode(b"\x89PNG\r\n\x1a\nnot-audio").decode()

    for bad in (
        {"input": "missing ref"},
        {"input": "   ", "reference_audio": valid_wav},
        {"input": "hi", "reference_audio": valid_wav, "emo_audio_url": "https://example.test/e.wav"},
        {"input": "hi", "reference_audio": "volume://secret/a.wav"},
        {"input": "hi", "reference_audio": bad_png},
        {"input": "hi", "reference_audio": valid_wav, "emo_audio": bad_png},
        {"input": "hi", "reference_audio": valid_wav, "duration_factor": 3.0},
        {"input": "hi", "reference_audio": valid_wav, "target_duration_ms": 100},
        {"input": "hi", "reference_audio": valid_wav, "emo_vector": [0.5, 0.5]},
    ):
        resp = client.post(route, json=bad)
        assert resp.status_code == 400, (bad, resp.status_code, resp.text)

    # Pinyin-safe chunking must keep <行|HANG2> and decimals (68.5%) intact.
    pinyin_text = "这家银<行|HANG2>在2026年的利润增长了68.5%。现在测试超长分句是否保持多音字标签完整性。"
    chunks = worker.chunk_speech_text(pinyin_text, max_cjk_chars=30)
    assert any("<行|HANG2>" in c and "68.5%" in c for c in chunks), chunks

    # Closed-loop duration factor calculator bounds & tolerance.
    assert worker.compute_closed_loop_duration_factor(3100, 3000) is None
    assert worker.compute_closed_loop_duration_factor(4000, 3000) == 0.75
    assert worker.compute_closed_loop_duration_factor(8000, 2000) == worker.SLOT_LOCK_MIN_FACTOR

    # Valid submit with reference_audio + direct emo_audio + target_duration_ms -> 202 + cancel.
    submit = worker.IndexTTS25Worker.return_value.synthesize_speech_job.spawn
    ok = client.post(route, json={
        "input": "Stop right there!",
        "language": "EN",
        "reference_audio": valid_wav,
        "emo_audio": emo_wav,
        "emo_alpha": 0.9,
        "target_duration_ms": 3000,
        "response_format": "wav",
    })
    assert ok.status_code == 202, ok.text
    job_id = ok.json()["id"]
    assert submit.call_args.args[2].startswith(b"RIFF") and submit.call_args.args[4].startswith(b"RIFF")
    assert client.get(f"{route}/{job_id}").json()["status"] == "queued"
    assert client.post(f"{route}/{job_id}/cancel").json()["status"] == "cancelled"

    # Closed-loop 2-pass verification in synthesize_indextts25_chunks.
    infer_calls = []
    fake_tts = Mock()
    fake_tts.infer.side_effect = lambda **kw: (infer_calls.append(dict(kw)), Path(kw["output_path"]).write_bytes(b"RIFF\x24\x00\x00\x00WAVE"))
    fake_torch = SimpleNamespace(manual_seed=lambda s: None, cuda=SimpleNamespace(is_available=lambda: False, manual_seed_all=lambda s: None))
    spk_p = scratch / "idx_spk.wav"
    emo_p = scratch / "idx_emo.wav"
    spk_p.write_bytes(b"RIFF\x24\x00\x00\x00WAVE")
    emo_p.write_bytes(b"RIFF\x24\x00\x00\x00WAVE")
    with patch.dict(sys.modules, {"torch": fake_torch}):
        _, tuning = worker.synthesize_indextts25_chunks(
            fake_tts,
            {"chunks": ["Stop right there!"], "language": "EN", "duration_factor": 1.0, "target_duration_ms": 3000, "emo_alpha": 0.9, "seed": 7},
            spk_p, emo_p, scratch, {"name": "init"},
            probe_ms_fn=lambda _p: 4000,
        )
    assert len(infer_calls) == 2
    assert infer_calls[0]["duration_factor"] == 1.0 and infer_calls[1]["duration_factor"] == 0.75
    assert infer_calls[0]["emo_audio_prompt"] == str(emo_p)
    assert tuning["slot_locked"] is True and tuning["duration_factor_used"] == 0.75


def verify_video_dub_media(worker, client, scratch):
    route = "/v1/videos/dubbing"
    assert worker.DEFAULT_ACCESS_MODE == "public" and worker.COMMERCIAL_USE_ALLOWED is True
    assert worker.ENABLE_GPU_SNAPSHOT is True and worker.SCALEDOWN_WINDOW == 15
    assert worker._GPU_ENV["HF_HUB_OFFLINE"] == "1" and worker._GPU_ENV["TRANSFORMERS_OFFLINE"] == "1"
    assert worker._GPU_ENV["PYTORCH_CUDA_ALLOC_CONF"] == "expandable_segments:False"
    assert worker._RUNTIME_ENV["RELAYMUX_SHARED_VOLUME"] == worker.VOLUME_NAME

    # One-way upload via POST /v1/inputs.
    dub_inputs = scratch / "video-dub-inputs"
    volume = Mock()
    with patch.multiple(worker, WEIGHTS_ROOT=str(scratch), INPUTS_DIR=str(dub_inputs), weights_vol=volume):
        up = client.post("/v1/inputs", content=b"ftypmp4probe", headers={"Content-Type": "video/mp4", "X-Filename": "ep1.mp4"})
    assert up.status_code == 201, up.text
    uri = up.json()["uri"]
    assert uri.startswith("volume://video-dub-inputs/uploads/") and up.json()["size_bytes"] == 12
    volume.commit.assert_called_once()

    # Invalid dubbing requests rejected with 400 (including banned non-commercial lip-sync engines).
    health_feat = client.get("/health").json()["features"]
    assert health_feat["lip_sync_ready"] is True and health_feat["lip_sync_face_detector"] == "mediapipe_facemesh_apache2"
    for bad in (
        {"action": "unknown_action"},
        {"action": "prep"},
        {"action": "prep", "source_video_uri": "volume://other-dir/a.mp4"},
        {"action": "mix", "dubbed_segments": [{"start_s": 0.0, "end_s": 1.0, "audio_b64": "QQ=="}]},
        {"action": "mix", "prep_job_id": "dubp_1", "dubbed_segments": []},
        {"action": "mix", "prep_job_id": "dubp_1", "dubbed_segments": [{"start_s": 0.0, "end_s": 1.0, "audio_b64": "QQ=="}], "ducking_db": 5.0},
        {"action": "lipsync", "mix_job_id": "dubm_1", "lip_sync_mode": "wav2lip"},
        {"action": "lipsync", "mix_job_id": "dubm_1", "lip_sync_mode": "insightface"},
        {"action": "lipsync", "lip_sync_mode": "fast"},
        {"action": "lipsync", "mix_job_id": "dubm_1", "lip_sync_mode": "fast", "max_yaw_deg": 90.0},
    ):
        resp = client.post(route, json=bad)
        assert resp.status_code == 400, (bad, resp.status_code, resp.text)

    # Valid prep submit -> 202 + cancel.
    prep_spawn = worker.DubPrepWorker.return_value.prep_video_job.spawn
    prep_ok = client.post(route, json={"action": "prep", "source_video_uri": uri, "source_language": "zh", "max_speakers": 4})
    assert prep_ok.status_code == 202, prep_ok.text
    prep_id = prep_ok.json()["id"]
    prep_spawn.assert_called_once()
    assert client.get(f"{route}/{prep_id}").json()["status"] == "queued"
    assert client.post(f"{route}/{prep_id}/cancel").json()["status"] == "cancelled"

    # Valid pure-CPU mix submit -> 202 + cancel.
    worker.mix_dubbed_video_job = Mock()
    mix_ok = client.post(route, json={
        "action": "mix",
        "prep_job_id": "dubp_001",
        "dubbed_segments": [{"idx": 0, "start_s": 0.5, "end_s": 3.0, "text": "Freeze!", "audio_b64": "UklGRiQAAABXQVZF"}],
        "ducking_db": -3.5,
    })
    assert mix_ok.status_code == 202, mix_ok.text
    mix_id = mix_ok.json()["id"]
    worker.mix_dubbed_video_job.spawn.assert_called_once()
    assert client.post(f"{route}/{mix_id}/cancel").json()["status"] == "cancelled"

    # Valid Phase 3 LipSync submit -> 202 + cancel.
    ls_spawn = worker.LipSyncWorker.return_value.lipsync_video_job.spawn
    ls_ok = client.post(route, json={"action": "lipsync", "mix_job_id": "dubm_001", "lip_sync_mode": "fast", "max_yaw_deg": 35.0})
    assert ls_ok.status_code == 202, ls_ok.text
    ls_id = ls_ok.json()["id"]
    assert ls_id.startswith("dubl_")
    ls_spawn.assert_called_once()
    assert client.post(f"{route}/{ls_id}/cancel").json()["status"] == "cancelled"

    # KB-007 4-Condition Hard Shot Gate + Window Planner + Feathered Color-Matched Paste-Back.
    good_shot = {"start_s": 0.0, "end_s": 2.0, "frame_count": 50, "has_face": True, "face_width_px": 220, "face_width_ratio": 0.20, "yaw_deg": 12.0, "mouth_visibility": 0.92, "active_speaker_score": 0.85}
    small_shot = {**good_shot, "start_s": 2.0, "end_s": 4.0, "face_width_px": 60, "face_width_ratio": 0.03}
    narration_shot = {**good_shot, "start_s": 4.0, "end_s": 6.0, "active_speaker_score": 0.10}
    side_shot = {**good_shot, "start_s": 6.0, "end_s": 8.0, "yaw_deg": 55.0}
    occluded_shot = {**good_shot, "start_s": 8.0, "end_s": 10.0, "mouth_visibility": 0.30}
    assert worker.evaluate_shot_lipsync_gate(good_shot) == (True, [])
    assert "face_too_small_or_absent" in worker.evaluate_shot_lipsync_gate(small_shot)[1]
    assert "inactive_speaker_or_narration" in worker.evaluate_shot_lipsync_gate(narration_shot)[1]
    assert "extreme_side_profile" in worker.evaluate_shot_lipsync_gate(side_shot)[1]
    assert "mouth_occluded" in worker.evaluate_shot_lipsync_gate(occluded_shot)[1]
    assert worker.evaluate_shot_lipsync_gate(side_shot, force_all_frames=True)[0] is True

    plan = worker.plan_lipsync_windows([good_shot, small_shot, narration_shot, side_shot, occluded_shot])
    assert plan["gated_in_count"] == 1 and plan["passthrough_count"] == 4 and plan["gpu_frames_saved_pct"] == 80.0, plan

    # Multi-speaker cosine clustering, clean ref selection, SRT builder & sidechain ducking envelope.
    labels = worker.cluster_speaker_embeddings([[1.0, 0.0, 0.0], [0.0, 1.0, 0.0], [0.98, 0.1, 0.0], [0.05, 0.99, 0.0]], max_speakers=4)
    assert labels == ["SPK_00", "SPK_01", "SPK_00", "SPK_01"], labels
    refs = worker.select_best_speaker_refs([
        {"speaker_id": "SPK_00", "start_s": 0.0, "end_s": 1.2, "text": "short"},
        {"speaker_id": "SPK_00", "start_s": 2.0, "end_s": 8.0, "text": "sweet-spot"},
        {"speaker_id": "SPK_01", "start_s": 9.0, "end_s": 13.5, "text": "spk1"},
    ])
    assert refs["SPK_00"]["text"] == "sweet-spot" and refs["SPK_01"]["text"] == "spk1"
    srt = worker.build_srt_subtitles([{"start_s": 0.5, "end_s": 3.0, "text": "Freeze right there!"}])
    assert "00:00:00,500 --> 00:00:03,000" in srt and "Freeze right there!" in srt

    import numpy as np
    sr = 16000
    voice = np.zeros(sr * 2, dtype=np.float32)
    voice[sr : int(sr * 1.6)] = 0.25  # Active speech between 1.0s and 1.6s
    gain = worker.compute_sidechain_gain_envelope(voice, sr, ducking_db=-3.5)
    assert float(gain[100]) > 0.99 and float(gain[int(sr * 1.3)]) < 0.72, (float(gain[100]), float(gain[int(sr * 1.3)]))

    # Feathered paste-back keeps outer border untouched while updating center mouth ROI cleanly.
    orig = np.full((120, 120, 3), 100, dtype=np.uint8)
    synth = np.full((60, 60, 3), 180, dtype=np.uint8)
    blended = worker.blend_mouth_region_feathered(orig, synth, (30, 30, 90, 90), feather_px=12, color_match=False)
    assert int(blended[10, 10, 0]) == 100 and int(blended[30, 30, 0]) == 100 and int(blended[60, 60, 0]) == 180

    # Gated frame loop: ONLY frames inside gated-in windows get synthesized; outside frames remain byte-identical!
    f_seq = [orig.copy() for _ in range(10)]
    rendered, n_syn, n_raw = worker.render_gated_video_frames(
        f_seq,
        [{"start_s": 0.2, "end_s": 0.5}],
        fps=10.0,
        detect_bbox_fn=lambda _f: (30, 30, 90, 90),
        synthesize_patch_fn=lambda _i, _f, _b: synth,
        color_match=False,
    )
    assert n_syn == 4 and n_raw == 6, (n_syn, n_raw)
    assert rendered[0] is f_seq[0] and int(rendered[3][60, 60, 0]) == 180 and rendered[8] is f_seq[8]


def verify_lokarts_upload(worker, client, scratch):
    inputs = scratch / "lokarts-cv-inputs"
    volume = Mock()
    data = b"image"
    with patch.multiple(worker, WEIGHTS_ROOT=scratch, INPUTS_DIR=inputs, weights_vol=volume,
                        sweep_expired_uploaded_inputs=Mock()):
        upload = client.post("/v1/inputs", content=data, headers={"Content-Type": "image/png"})
    assert upload.status_code == 201, upload.text
    uploaded = upload.json()
    uri = uploaded["uri"]
    assert uri.startswith("volume://lokarts-cv-inputs/uploads/"), upload.text
    assert uploaded["size_bytes"] == len(data) and uploaded["mime_type"] == "image/png", upload.text
    assert (inputs / "uploads" / Path(uri).name).read_bytes() == data
    volume.commit.assert_called_once()


def probe(entry, worker, scratch):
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
    registered_paths = {r.path for r in api.routes}
    assert endpoint in registered_paths
    with TestClient(api) as client:
        health = client.get("/health")
        assert health.status_code == 200, health.text
        health_body = health.json()
        assert health_body.get("gpu_awakened") is False, health.text
        slug = entry["slug"]
        endpoints = health_body.get("endpoints")
        if isinstance(endpoints, list):
            unregistered = set(endpoints) - registered_paths
            assert not unregistered, (slug, sorted(unregistered))
        if slug == "lokarts-cv-onnx":
            assert endpoints == ["/v1/cv/infer", "/v1/inputs"], health.text
            alias = client.post("/v1/cv/ben2", json={"image_base64": "aW1hZ2U="})
            assert alias.status_code == 404, alias.text
            verify_lokarts_upload(worker, client, scratch)
        body = {"prompt": "piano"}
        if slug == "yue2":
            verify_music_reference(worker, client)
            return
        if slug == "sheetsage2":
            verify_music_transcription(worker, client, scratch)
            return
        if slug == "voxcpm2":
            verify_voxcpm2_speech(worker, client, scratch)
            return
        if slug == "indextts25":
            verify_indextts25_speech(worker, client, scratch)
            return
        if slug == "video-dub-media":
            verify_video_dub_media(worker, client, scratch)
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
            is_v2 = str(entry.get("artifact_id", "")).endswith("-v2")
            uses_iso_vol = is_v2 or entry["slug"] in ("sheetsage2", "voxcpm2", "indextts25", "video-dub-media")
            env = {"RELAYMUX_APP_NAME": ("m16iso-" if uses_iso_vol else "rm-") + entry["slug"], "RELAYMUX_AUTH_SECRET_NAME": "m16iso-auth",
                   "RELAYMUX_PROXY_AUTH": "true", **entry["runtime"].get("deploy_env", {})}
            expected_vol = "relaymux-shared-models"
            if uses_iso_vol:
                expected_vol = "m16iso-models"
                env["RELAYMUX_SHARED_VOLUME"] = expected_vol
            with patch.dict(os.environ, env):
                probe(entry, load_app(entry, Path(tmp), expected_vol), Path(tmp))
                print("ok", entry.get("artifact_id") or entry["slug"])


if __name__ == "__main__":
    main()
