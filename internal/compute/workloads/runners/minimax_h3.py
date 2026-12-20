"""Native H3 video generation. Each invocation uses only the local H3 engine."""
import importlib.metadata
import json
import os
import re
import socket
import subprocess
import sys
import time

import httpx

from .ace_step import text
from .base import choice, flag, number, require_offline
from .flashvsr import MEDIA_BIN, MAX_INPUT, MediaRunner, fetch_media, probe_video, require_media_tools
from .minimax_music3 import stop_engine


TIERS = {
    "lite": (4, 4, 12, .70, 1, "minimax_h3_fl2v_turbo_4step_v1.3_768p_bf16.safetensors", 8),
    "highspeed": (6, 4, 12, .50, 2, "minimax_h3_turbo_v4_step600_ema.safetensors", None),
    "pro": (20, 16, 30, .50, 4, None, None),
}
ENCODER = "text_encoders/qwen3vl_32b_minimax_h3_nvfp4_awq.safetensors"
REPLY_ID = re.compile(r"[a-zA-Z0-9_-]{1,128}")
CACHE = dict(Fn_compute_blocks=1, Bn_compute_blocks=0, max_warmup_steps=4, residual_diff_threshold=.14,
             max_continuous_cached_steps=2, enable_taylorseer=True, taylorseer_order=1)
ASPECTS = ("16:9", "9:16", "1:1", "4:3", "3:4", "21:9")


def native_options(body, tier):
    defaults = TIERS[tier]
    target = body.get("target") or {}
    if not isinstance(target, dict) or target.keys() - {"short_edge", "aspect_ratio", "duration_seconds"}:
        raise ValueError("invalid video target")
    res = body.get("resolution") or target.get("short_edge") or 768
    res = str(res).lower().removesuffix("p")
    if res not in ("480", "768"):
        raise ValueError("H3 only renders native 480p or 768p")
    seconds = number({"seconds": body.get("seconds", body.get("duration", target.get("duration_seconds", 5)))},
                     "seconds", 5, 4, 15, integer=True)
    steps = number(body, "num_inference_steps", defaults[0], 1, 50, integer=True)
    if not defaults[1] <= steps <= defaults[2]:
        steps = defaults[0]
    conditions = body.get("conditions", body.get("reference_conditions", []))
    if not isinstance(conditions, list) or len(conditions) > 8:
        raise ValueError("invalid video conditions")
    conditions = list(conditions)
    for key, kind, role in (("first_frame_url", "image", "first_frame"), ("last_frame_url", "image", "last_frame"),
                            ("end_image_url", "image", "last_frame"), ("image_url", "image", "first_frame"),
                            ("reference_image_urls", "image", "reference"), ("reference_audio_urls", "audio", "reference"),
                            ("reference_video_urls", "video", "reference")):
        if key not in body:
            continue
        items = body[key] if key.endswith("_urls") else [body[key]]
        if not isinstance(items, list) or len(items) + len(conditions) > 8:
            raise ValueError("invalid video conditions")
        for item in items:
            value = item.get("url", item.get("uri")) if isinstance(item, dict) else item
            conditions.append(dict(type=kind, role=role, uri=value))
    prompt = text(body, "prompt", 4000)
    if not prompt:
        raise ValueError("video prompt required")
    task = choice(body, "task", "fl2va" if any(c.get("role") in ("first_frame", "last_frame") for c in conditions if isinstance(c, dict))
                  else "ref2va" if conditions else "t2va", ("t2va", "fl2va", "ref2va"))
    if body.get("prompt_expansion_mode") not in (None, "off", "none"):
        raise ValueError("external prompt expansion is unavailable")
    aspect = choice({"aspect": body.get("aspect_ratio", target.get("aspect_ratio", "16:9"))}, "aspect", "16:9", ASPECTS)
    payload = dict(prompt=prompt, task=task, seconds=seconds, num_inference_steps=steps,
                   target=dict(short_edge=int(res), aspect_ratio=aspect, duration_seconds=seconds),
                   flow_shift=number(body, "flow_shift", 12, 0, 40),
                   audio_flow_shift=number(body, "audio_flow_shift", 3, 0, 40), num_outputs_per_prompt=1)
    if "seed" in body:
        payload["seed"] = number(body, "seed", 0, 0, 2**32-1, integer=True)
    if tier == "pro":
        payload.update(enable_cache_dit=True, cache_dit_params=dict(CACHE))
    if conditions:
        payload["reference_resize_mode"] = choice(body, "reference_resize_mode", "match", ("match", "native"))
    return payload, conditions, flag(body, "generate_audio", True)


def materialize_conditions(items, directory, deadline):
    types = {"image": ("jpg", "jpeg", "png", "webp"), "audio": ("mpeg", "wav", "flac", "mp4"), "video": ("mp4",)}
    for i, item in enumerate(items):
        if not isinstance(item, dict) or item.keys() - {"type", "uri", "url", "src", "role", "frame_index"}:
            raise ValueError("invalid H3 condition")
        kind = choice(item, "type", "image", types)
        role = choice(item, "role", "reference", ("reference", "first_frame", "last_frame"))
        if role != "reference" and kind != "image":
            raise ValueError("frame conditions must be images")
        uri = item.get("uri") or item.get("url") or item.get("src")
        path = directory / f"condition-{i}.{ {'image':'png', 'audio':'wav', 'video':'mp4'}[kind]}"
        fetch_media(uri, path, deadline=deadline, maximum=16 << 20,
                    allowed_inline={f"data:{kind}/{fmt};base64" for fmt in types[kind]})
        condition = dict(type=kind, role=role, uri=path.as_uri())
        if "frame_index" in item:
            condition["frame_index"] = number(item, "frame_index", 0, 0, 360, integer=True)
        yield condition


class MiniMaxH3(MediaRunner):
    process = None

    def open_model(self, root):
        require_media_tools()
        if importlib.metadata.version("sglang").partition("+")[0] != "0.5.23":
            raise ValueError("unexpected H3 engine version")
        self.tier = self.spec["tier"]
        if self.tier not in TIERS or os.environ.get("RM_H3_TIER", self.tier) != self.tier:
            raise ValueError("H3 tier mismatch")
        self._start(root)

    def _start(self, root):
        self.close()
        require_offline()
        _, _, _, sparsity, skip, adapter, alpha = TIERS[self.tier]
        with socket.socket() as listener:
            listener.bind(("127.0.0.1", 0))
            port = listener.getsockname()[1]
        self.local = f"http://127.0.0.1:{port}"
        self.model = str(root / "MiniMax-H3")
        args = ["serve", "--host", "127.0.0.1", "--port", str(port), "--model-path", self.model,
                "--model-variant", "hybrid", "--component-weights-paths.transformer", str(root / "MiniMax-H3-Hybrid-b25-49"),
                "--component-weights-paths.text_encoder", str(root / ENCODER), "--quantization", "mxfp8", "--num-gpus", "1",
                "--tp-size", "1", "--layerwise-offload-components", "text_encoder,vae", "--layerwise-resident-layers", "video_vae=36",
                "--component-precisions.video_vae", "bf16", "--enable-breakable-cuda-graph", "false",
                "--attention-backend", "subblock_sparse_attn", "--component-attention-backends", "text_encoder=torch_sdpa",
                "--attention-backend-config", json.dumps(dict(compute_mode="sage_fp8", sparsity=sparsity, skip_first_steps=skip, min_seq_len=4096)),
                "--batching-max-size", "1", "--strict-ports", "true", "--enable-torch-compile", "false", "--warmup-mode", "off"]
        if adapter:
            args += ["--lora-path", str(root / "loras"), "--lora-weight-name", adapter,
                     "--lora-nickname", self.tier, "--lora-scale", "1.0", "--lora-merge-mode", "auto"]
            if alpha is not None:
                args += ["--lora-alpha", str(alpha)]
        env = {k: os.environ[k] for k in ("PATH", "LD_LIBRARY_PATH", "PYTHONPATH", "TMPDIR", "HOME") if k in os.environ}
        env.update(HF_HUB_OFFLINE="1", TRANSFORMERS_OFFLINE="1", HF_DATASETS_OFFLINE="1", PIP_NO_INDEX="1", CUDA_VISIBLE_DEVICES="0")
        if os.environ.get("RM_H3_SNAPSHOT") in ("cpu", "gpu"):
            env.update(PYTORCH_CUDA_ALLOC_CONF="expandable_segments:False", PYTORCH_ALLOC_CONF="expandable_segments:False")
        self.process = subprocess.Popen([sys.executable, str(MEDIA_BIN / "sglang"), *args], env=env,
                                        start_new_session=True, stdin=subprocess.DEVNULL,
                                        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        try:
            until = time.monotonic() + 420
            with httpx.Client(timeout=2, trust_env=False, follow_redirects=False) as client:
                while time.monotonic() < until and self.process.poll() is None:
                    if self._ready(client):
                        return
                    time.sleep(1)
            raise ValueError("H3 engine startup failed")
        except BaseException:
            self.close()
            raise

    def _ready(self, client):
        if self.process is None or self.process.poll() is not None:
            return False
        try:
            reply = client.get(self.local + "/v1/models").raise_for_status().json()
            models = reply["data"]
            if len(models) == 1 and isinstance(models[0]["id"], str) and models[0]["id"]:
                self.model = models[0]["id"]
                return self.process.poll() is None
        except (httpx.HTTPError, ValueError, KeyError, TypeError):
            pass
        return False

    def revalidate(self):
        with httpx.Client(timeout=2, trust_env=False, follow_redirects=False) as client:
            if not self._ready(client):
                self._start(self.root)

    def close(self):
        if self.process is not None:
            stop_engine(self.process)
            self.process.wait(timeout=5)
            self.process = None

    def validate_inputs(self, inputs):
        if not isinstance(inputs, dict) or inputs.keys() - self.fields:
            raise ValueError("invalid H3 inputs")
        native_options(inputs, self.tier)

    def render(self, inputs, destination, deadline):
        try:
            return self._render(inputs, destination, deadline)
        except Exception:
            self.close()
            raise

    def _render(self, inputs, destination, deadline):
        from .flashvsr import seconds_left

        opts, refs, audio = native_options(inputs, self.tier)
        if refs:
            opts["conditions"] = list(materialize_conditions(refs, destination.parent, deadline))
        opts["model"] = self.model
        native = destination if audio else destination.with_name("before-mute.mp4")
        with httpx.Client(trust_env=False, follow_redirects=False) as client:
            if not self._ready(client):
                raise ValueError("H3 engine unavailable")
            response = client.post(self.local + "/v1/videos", json=opts, timeout=seconds_left(deadline, 30))
            job = response.raise_for_status().json().get("id")
            if type(job) is not str or not REPLY_ID.fullmatch(job):
                raise ValueError("invalid H3 job identity")
            url = self.local + "/v1/videos/" + job
            while True:
                state = client.get(url, timeout=seconds_left(deadline, 15)).raise_for_status().json()["status"]
                if state == "completed":
                    break
                if state not in ("queued", "pending", "running", "in_progress", "processing"):
                    raise ValueError("H3 generation failed")
                time.sleep(min(1, seconds_left(deadline, 1)))
            with client.stream("GET", url + "/content", timeout=seconds_left(deadline, 30)) as response, native.open("xb") as stream:
                response.raise_for_status()
                count = 0
                for data in response.iter_bytes(1 << 20):
                    seconds_left(deadline, 30)
                    count += len(data)
                    if count > MAX_INPUT:
                        raise ValueError("H3 output exceeds limit")
                    stream.write(data)
        if not audio:
            subprocess.run([str(MEDIA_BIN / "ffmpeg"), "-nostdin", "-v", "error", "-protocol_whitelist", "file,pipe",
                            "-f", "mov", "-enable_drefs", "0", "-i", str(native), "-map", "0:v:0", "-an", "-c:v", "copy",
                            "-f", "mp4", "-n", str(destination)], check=True, stderr=subprocess.DEVNULL,
                           stdout=subprocess.DEVNULL, timeout=seconds_left(deadline, 20))
        width, height, _, duration = probe_video(destination, deadline)
        return dict(format="mp4", duration_seconds=round(duration, 3), width=width, height=height, mode=self.tier)
