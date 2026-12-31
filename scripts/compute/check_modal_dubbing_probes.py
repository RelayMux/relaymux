"""Offline contract probes for VoxCPM2, IndexTTS-2.5, Video Dubbing, and TBDub Lip-Sync."""
import base64
from pathlib import Path
import sys
from types import SimpleNamespace
from unittest.mock import Mock, patch

import numpy as np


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

    # Verify open debugging/tuning knobs on VoxCPM2 (pause_ms, disable_chunking, sanitize_style=False, target_lufs).
    vox_tuned = client.post(route, json={
        "input": long_zh,
        "instructions": "低沉预告片男声",
        "sanitize_style": False,
        "disable_chunking": True,
        "pause_ms": 450,
        "target_lufs": -14.0,
        "lock_chunk_timbre": False,
        "normalize_text": True,
    })
    assert vox_tuned.status_code == 202, vox_tuned.text
    tuned_spec = submit.call_args.args[1]
    assert tuned_spec["pause_ms"] == 450 and tuned_spec["target_lufs"] == -14.0 and len(tuned_spec["chunks"]) == 1 and "预告片" in tuned_spec["sanitized_style"]

    # Verify Chunk-1 timbre anchor locking in multi-chunk pure VoiceDesign!
    gen_calls = []
    fake_model = Mock()
    def fake_generate(**kw):
        gen_calls.append(kw)
        return [0.0, 0.1, -0.1, 0.0]
    fake_model.generate.side_effect = fake_generate
    fake_sf = SimpleNamespace(write=lambda p, data, sr, subtype=None: Path(p).write_bytes(b"RIFF\x00\x00\x00\x00WAVE"))
    fake_torch = SimpleNamespace(manual_seed=lambda s: None, cuda=SimpleNamespace(is_available=lambda: False, manual_seed_all=lambda s: None))
    concat_calls = []
    with patch.dict(sys.modules, {"soundfile": fake_sf, "torch": fake_torch}), \
         patch.object(worker, "concat_audio_chunks", side_effect=lambda arrs, sample_rate=48000, pause_ms=320: (concat_calls.append(pause_ms), arrs)[1]):
        worker.synthesize_voxcpm2_chunks(
            fake_model,
            {"chunks": ["第一段播报。", "第二段播报。", "第三段播报。"], "sanitized_style": "沉稳男声，安静录音棚无背景音纯净干声", "cfg_value": 2.0, "inference_timesteps": 10, "pause_ms": 420, "seed": 7},
            None,
            scratch,
            {"name": "init"},
            sample_rate=48000,
        )
    assert concat_calls == [420], concat_calls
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

    # Closed-loop duration factor calculator bounds & tolerance (natural 0.80 default, caller-overridable).
    assert worker.SLOT_LOCK_MIN_FACTOR == 0.80
    assert worker.compute_closed_loop_duration_factor(3100, 3000) is None
    assert worker.compute_closed_loop_duration_factor(4000, 3000) == 0.80
    assert worker.compute_closed_loop_duration_factor(4000, 3000, min_factor=0.65) == 0.75
    assert worker.compute_closed_loop_duration_factor(8000, 2000) == worker.SLOT_LOCK_MIN_FACTOR

    # Valid submit with reference_audio + direct emo_audio + target_duration_ms + open sampling knobs -> 202 + cancel.
    submit = worker.IndexTTS25Worker.return_value.synthesize_speech_job.spawn
    ok = client.post(route, json={
        "input": "Stop right there!",
        "language": "EN",
        "reference_audio": valid_wav,
        "emo_audio": emo_wav,
        "emo_alpha": 0.9,
        "target_duration_ms": 3000,
        "slot_lock_min_factor": 0.65,
        "temperature": 0.7,
        "top_p": 0.85,
        "top_k": 40,
        "repetition_penalty": 8.0,
        "pause_ms": 350,
        "target_lufs": -14.5,
        "response_format": "wav",
    })
    assert ok.status_code == 202, ok.text
    job_id = ok.json()["id"]
    idx_spec = submit.call_args.args[1]
    assert idx_spec["temperature"] == 0.7 and idx_spec["top_k"] == 40 and idx_spec["slot_lock_min_factor"] == 0.65 and idx_spec["pause_ms"] == 350
    assert submit.call_args.args[2].startswith(b"RIFF") and submit.call_args.args[4].startswith(b"RIFF")
    assert client.get(f"{route}/{job_id}").json()["status"] == "queued"
    assert client.post(f"{route}/{job_id}/cancel").json()["status"] == "cancelled"

    # Closed-loop 2-pass verification in synthesize_indextts25_chunks (honoring open slot_lock_min_factor & sampling kwargs).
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
            {
                "chunks": ["Stop right there!"], "language": "EN", "duration_factor": 1.0,
                "target_duration_ms": 3000, "slot_lock_min_factor": 0.65, "emo_alpha": 0.9,
                "temperature": 0.7, "top_p": 0.85, "seed": 7,
            },
            spk_p, emo_p, scratch, {"name": "init"},
            probe_ms_fn=lambda _p: 4000,
        )
    assert len(infer_calls) == 2
    assert infer_calls[0]["duration_factor"] == 1.0 and infer_calls[1]["duration_factor"] == 0.75
    assert infer_calls[0]["temperature"] == 0.7 and infer_calls[0]["top_p"] == 0.85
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

    # Invalid dubbing requests rejected with 400.
    for bad in (
        {"action": "lipsync"},
        {"action": "prep"},
        {"action": "prep", "source_video_uri": "volume://other-dir/a.mp4"},
        {"action": "mix", "dubbed_segments": [{"start_s": 0.0, "end_s": 1.0, "audio_b64": "QQ=="}]},
        {"action": "mix", "prep_job_id": "dubp_1", "dubbed_segments": []},
        {"action": "mix", "prep_job_id": "dubp_1", "dubbed_segments": [{"start_s": 0.0, "end_s": 1.0, "audio_b64": "QQ=="}], "ducking_db": 5.0},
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


def verify_video_lipsync_tbdub(worker, client, scratch):
    route = "/v1/videos/dubbing"
    assert worker.DEFAULT_ACCESS_MODE == "public" and worker.COMMERCIAL_USE_ALLOWED is True
    assert worker.MODEL_LICENSE == "Apache-2.0"
    assert worker.ENABLE_GPU_SNAPSHOT is True and worker.SCALEDOWN_WINDOW == 15
    assert worker._GPU_ENV["HF_HUB_OFFLINE"] == "1" and worker._GPU_ENV["TRANSFORMERS_OFFLINE"] == "1"
    assert worker._GPU_ENV["PYTORCH_CUDA_ALLOC_CONF"] == "expandable_segments:False"
    assert worker._RUNTIME_ENV["RELAYMUX_SHARED_VOLUME"] == worker.VOLUME_NAME

    health = client.get("/health").json()
    tunable = health["features"]["tunable_parameters"]
    for k in ("inference_mode", "num_steps", "sigma_shift", "ref_cfg_scale", "audio_cfg_scale",
              "face_gate_enabled", "min_face_ratio", "max_yaw_deg", "audio_preserve_mix", "seed"):
        assert k in tunable, (k, tunable)

    models_resp = client.get("/v1/models")
    assert models_resp.status_code == 200 and models_resp.json()["data"][0]["id"] == "video-lipsync-tbdub"

    # Streaming upload -> volume://video-lipsync-inputs/uploads/...
    inputs = scratch / "video-lipsync-inputs"
    volume = Mock()
    with patch.multiple(worker, WEIGHTS_ROOT=scratch, INPUTS_DIR=inputs, weights_vol=volume):
        up = client.post("/v1/inputs", content=b"fake-mp4-bytes", headers={"Content-Type": "video/mp4", "X-Filename": "clip.mp4"})
    assert up.status_code == 201, up.text
    uri = up.json()["uri"]
    assert uri.startswith("volume://video-lipsync-inputs/uploads/"), up.text
    volume.commit.assert_called_once()

    # Reject invalid requests
    for bad in (
        {"action": "unknown"},
        {"action": "lipsync"},
        {"action": "lipsync", "source_video_uri": "volume://secret/leak.mp4"},
        {"action": "lipsync", "source_video_b64": "https://evil.test/v.mp4"},
        {"action": "lipsync", "source_video_uri": uri, "inference_mode": "invalid"},
        {"action": "lipsync", "source_video_uri": uri, "num_steps": 99},
        {"action": "lipsync", "source_video_uri": uri, "min_face_ratio": 0.9},
        {"action": "lipsync", "source_video_uri": uri, "face_gate_enabled": "yes"},
    ):
        resp = client.post(route, json=bad)
        assert resp.status_code == 400, (bad, resp.status_code, resp.text)

    # Verify shot-level MediaPipe face gating window planner (merges short blink gaps, drops tiny flashes, saves GPU!)
    fps = 25.0
    # 0..3s eligible (with 0.2s blink gap at 1.5s), 3..6s B-roll (False), 6..6.3s tiny flash (dropped), 6.3..10s B-roll
    elig = [True] * 38 + [False] * 5 + [True] * 32 + [False] * 75 + [True] * 7 + [False] * 93
    plan = worker.plan_lipsync_windows(elig, fps, min_window_sec=0.8, merge_gap_sec=0.4)
    assert plan["gated_in_count"] == 1 and plan["passthrough_count"] == 1, plan
    assert plan["gated_frames"] == 75 and plan["gpu_frames_saved_pct"] == 70.0, plan

    # Valid submit with full open tuning knobs -> 202 -> queued -> cancel
    submit = worker.TBDubLipSyncWorker.return_value.lipsync_video_job.spawn
    ok = client.post(route, json={
        "action": "lipsync",
        "source_video_uri": "volume://video-dub-outputs/dubm_01.mp4",
        "inference_mode": "teacher",
        "num_steps": 24,
        "sigma_shift": 4.5,
        "ref_cfg_scale": 2.5,
        "audio_cfg_scale": 7.5,
        "min_face_ratio": 0.12,
        "max_yaw_deg": 35.0,
        "audio_preserve_mix": True,
        "seed": 99,
    })
    assert ok.status_code == 202, ok.text
    job_id = ok.json()["id"]
    submit.assert_called_once()
    spec = submit.call_args.args[1]
    assert spec["inference_mode"] == "teacher" and spec["num_steps"] == 24 and spec["ref_cfg_scale"] == 2.5 and spec["min_face_ratio"] == 0.12
    cli = worker.build_tbdub_cli_args(Path("/tmp/v.mp4"), Path("/tmp/a.wav"), Path("/tmp/o"), "s1", spec)
    assert "--inference-mode" in cli and "teacher" in cli and "--ref-cfg-scale" in cli and "2.5" in cli
    assert client.get(f"{route}/{job_id}").json()["status"] == "queued"
    assert client.post(f"{route}/{job_id}/cancel").json()["status"] == "cancelled"
