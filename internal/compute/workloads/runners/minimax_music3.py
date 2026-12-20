"""Offline, single-GPU MiniMax-Music3 with attributed audio in all output formats."""
import json
import math
import os
import secrets
import signal
import socket
import subprocess
import sys
from threading import Timer
import time

import httpx

from .ace_step import audio_duration, encode_audio, music_fields, text
from .base import require_offline, weight_path
from .flashvsr import MEDIA_BIN, MediaRunner, require_media_tools, seconds_left


DISCLOSURE = {
    "model_name": "MiniMax-Music3",
    "upstream_repo": "MiniMaxAI/MiniMax-Music3",
    "license": "MiniMax-Music3 Community License (free commercial use <= $20M annual revenue)",
    "ai_generated": True,
    "ai_generated_disclosure": "AI-generated audio created with MiniMax-Music3 (MiniMaxAI/MiniMax-Music3)",
}
MAX_WAV = 128 << 20


def hard_timeout(duration):
    return min(990, max(180, math.ceil(duration * 3 + 90)))


def music_options(body):
    normalized = dict(body)
    if "duration" not in normalized:
        for key in ("seconds", "duration_seconds"):
            if key in body:
                normalized["duration"] = body[key]
                break
    options = music_fields(normalized, max_duration=300, seed_max=2**63-1)
    description = next(filter(None, (text(body, k, 4000) for k in ("prompt", "caption", "instructions"))), "")
    lyrics = text(body, "lyrics", 8192) or text(body, "input", 8192)
    if not (description or lyrics):
        raise ValueError("music prompt or lyrics required")
    tags = [description]
    if options["instrumental"] or not lyrics:
        tags.append("Instrumental only, no vocals.")
        lyrics = "[Intro]\n(instrumental)\n[Outro]\n(instrumental)"
    elif options["voice"] != "unknown":
        tags.append("Vocal language " + options["voice"])
    if options["bpm"] is not None:
        tags.append(f"Tempo {options['bpm']} BPM")
    if options["key"]:
        tags.append("Key " + options["key"])
    return dict(options, instructions=". ".join(filter(None, tags)), lyrics=lyrics,
                max_tokens=round(options["duration"] * 25))


def verify_shards(root):
    indices = (("language_model", ()), ("qwen_7B/qwen_7B", ("model.audio_extra_embedding", "model.audio_decoder.")))
    for folder, prefixes in indices:
        directory = root / folder
        index = directory / "model.safetensors.index.json"
        if index.stat().st_size > 8 << 20:
            raise ValueError("oversized MiniMax shard index")
        mapping = json.loads(index.read_bytes())["weight_map"]
        files = {name for tensor, name in mapping.items() if not prefixes or tensor.startswith(prefixes)}
        if not files or any(not isinstance(name, str) or not weight_path(name) or "/" in name
                            or not name.endswith(".safetensors") or not (directory / name).is_file() for name in files):
            raise ValueError("missing verified MiniMax model shards")


def stop_engine(process):
    if process is None or process.poll() is not None:
        return
    try:
        if os.name == "posix":
            os.killpg(process.pid, signal.SIGKILL)
        else:
            process.kill()
    except ProcessLookupError:
        pass


class MiniMaxMusic3(MediaRunner):
    process = None

    def open_model(self, root):
        require_media_tools()
        verify_shards(root)
        self._start(root, time.monotonic() + 420)

    def _start(self, root, deadline):
        self.close()
        with socket.socket() as listener:
            listener.bind(("127.0.0.1", 0))
            port = listener.getsockname()[1]
        local = "http://127.0.0.1:" + str(port)
        entry = MEDIA_BIN / "sgl-omni"
        # Keep untrusted request data and platform credentials out of process options and logs.
        env = {k: v for k, v in os.environ.items() if k in ("PATH", "LD_LIBRARY_PATH", "HOME", "TMPDIR", "PYTHONPATH")}
        env.update(HF_HUB_OFFLINE="1", TRANSFORMERS_OFFLINE="1", HF_DATASETS_OFFLINE="1", CUDA_VISIBLE_DEVICES="0",
                   PIP_NO_INDEX="1", PYTHONUNBUFFERED="1")
        process = subprocess.Popen([sys.executable, str(entry), "serve", "--model-path", str(root),
                                    "--host", "127.0.0.1", "--port", str(port),
                                    "--minimax_music3_ar.engine.max_running_requests", "1",
                                    "--minimax_music3_ar.engine.kv_cache_bytes", str(4 << 30),
                                    "--dit_dav.process", "minimax_music3_ar", "--dit_dav.factory.dtype", "float32",
                                    "--dit_dav.factory.compile_acoustic", "true"], env=env, start_new_session=True,
                                   stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        try:
            with httpx.Client(trust_env=False, follow_redirects=False) as client:
                while process.poll() is None:
                    timeout = seconds_left(deadline, 2)
                    try:
                        if client.get(local + "/health", timeout=timeout).status_code == 200 and process.poll() is None:
                            self.process, self.local = process, local
                            return
                    except httpx.HTTPError:
                        pass
                    time.sleep(min(.25, timeout))
            raise ValueError("MiniMax engine exited")
        except BaseException:
            stop_engine(process)
            process.wait(timeout=5)
            raise

    def close(self):
        if self.process is not None:
            stop_engine(self.process)
            self.process.wait(timeout=5)
            self.process = None

    def validate_inputs(self, inputs):
        if not isinstance(inputs, dict) or inputs.keys() - self.fields:
            raise ValueError("invalid MiniMax inputs")
        music_options(inputs)

    def render(self, inputs, destination, deadline):
        require_offline()
        opts = music_options(inputs)
        cutoff = min(deadline, time.monotonic() + hard_timeout(opts["duration"]))
        if self.process is None or self.process.poll() is not None:
            self._start(self.root, cutoff)
        process = self.process
        payload = dict(model=str(self.root), input=opts["lyrics"], instructions=opts["instructions"],
                       response_format="wav", seed=opts["seed"] if opts["seed"] >= 0 else secrets.randbelow(2**31),
                       max_new_tokens=opts["max_tokens"], stream=False)
        wav = destination.with_name("generation.wav")
        timer = Timer(seconds_left(cutoff, 990), stop_engine, (process,))
        timer.daemon = True
        timer.start()
        try:
            with httpx.Client(trust_env=False, follow_redirects=False, timeout=seconds_left(cutoff, 990)) as client:
                with client.stream("POST", self.local + "/v1/audio/speech", json=payload) as response, wav.open("xb") as out:
                    response.raise_for_status()
                    total = 0
                    for block in response.iter_bytes(1 << 20):
                        seconds_left(cutoff, 990)
                        total += len(block)
                        if total > MAX_WAV:
                            raise ValueError("MiniMax audio exceeds the output limit")
                        out.write(block)
            with wav.open("rb") as stream:
                header = stream.read(12)
                if header[:4] != b"RIFF" or header[8:] != b"WAVE":
                    raise ValueError("MiniMax returned invalid audio")
            seconds_left(cutoff, 990)
        except BaseException:
            self.close()
            raise
        finally:
            timer.cancel()
            timer.join()
        encode_audio(wav, destination, opts["format"], 32000, deadline,
                     {"artist": DISCLOSURE["model_name"], "comment": DISCLOSURE["ai_generated_disclosure"],
                      "copyright": DISCLOSURE["license"]})
        return {"format": opts["format"], "duration_seconds": audio_duration(destination, deadline),
                "metadata": dict(DISCLOSURE)}
