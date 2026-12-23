"""FlashVSR+ with local checkpoints, pinned public input fetches and bounded frame chunks."""
import base64
import binascii
from collections import deque
from contextlib import contextmanager
from fractions import Fraction
import http.client
import ipaddress
import json
import math
from pathlib import Path
import re
import socket
import ssl
import subprocess
import tempfile
import time
from urllib.parse import urlsplit

from .base import Runner, choice, number, require_offline


MAX_INPUT = 100 << 20
MAX_RESULT_BYTES = 128 << 20
MAX_FRAMES = 2000
BLOCK = 1 << 20
MEDIA_BIN = Path("/opt/runtime/libraries/bin")
RESOLUTIONS = {alias: target for target, aliases in (
    ((1080, 1920), ("1080p", "1080", "fhd", "1920x1080", "1080x1920")),
    ((1440, 2560), ("2k", "1440", "1440p", "qhd", "2560x1440", "1440x2560")),
    ((720, 1280), ("720p", "720", "hd", "1280x720", "720x1280")),
) for alias in aliases}
MODES = {"turbo": "turbo", "fast": "turbo", "standard": "turbo", "default": "turbo",
         "base": "base", "quality": "base", "pro": "base", "sharp": "base"}
PUBLIC_HOST = re.compile(r"[A-Za-z0-9.-]{1,253}")
EMBEDDED_V4 = tuple(map(ipaddress.ip_network, ("64:ff9b::/96", "64:ff9b:1::/48", "2002::/16", "2001::/32")))


def https_input(value):
    if (not isinstance(value, str) or len(value) > 8192 or "\\" in value
            or any(ord(c) < 33 or ord(c) > 126 for c in value)):
        raise ValueError("invalid media URL")
    url = urlsplit(value)
    if (url.scheme != "https" or not url.hostname or not PUBLIC_HOST.fullmatch(url.hostname)
            or url.username is not None or url.fragment or url.port not in (None, 443)):
        raise ValueError("only public HTTPS media URLs are accepted")
    return url


def public_addresses(host):
    try:
        peers = socket.getaddrinfo(host, 443, type=socket.SOCK_STREAM, proto=socket.IPPROTO_TCP)
        addresses = tuple(dict.fromkeys(ipaddress.ip_address(row[4][0]) for row in peers))
    except (ValueError, OSError):
        raise ValueError("media host resolution failed") from None
    for address in addresses:
        if (not address.is_global or address.is_multicast or address.is_reserved
                or any(address.version == net.version and address in net for net in EMBEDDED_V4)
                or isinstance(address, ipaddress.IPv6Address) and address.ipv4_mapped is not None):
            raise ValueError("media host is outside the public address space")
    if not addresses:
        raise ValueError("media host has no addresses")
    return addresses


class PinnedHTTPS(http.client.HTTPSConnection):
    def __init__(self, host, address, timeout):
        super().__init__(host, timeout=timeout, context=ssl.create_default_context())
        self.address = address

    def connect(self):
        # Resolve once and use that address for TCP. TLS still verifies the original host.
        raw = socket.create_connection((str(self.address), 443), self.timeout)
        try:
            self.sock = self._context.wrap_socket(raw, server_hostname=self.host)
        except BaseException:
            raw.close()
            raise


def seconds_left(deadline, ceiling):
    remaining = min(ceiling, deadline - time.monotonic())
    if remaining <= 0:
        raise TimeoutError("model deadline reached")
    return remaining


def require_media_tools():
    import os
    if any(not (MEDIA_BIN / name).is_file() or not os.access(MEDIA_BIN / name, os.X_OK) for name in ("ffmpeg", "ffprobe")):
        raise ValueError("reviewed media binaries missing from runtime image")


def fetch_media(value, target, *, deadline, maximum, allowed_inline, max_inline=2 << 20):
    if isinstance(value, str) and value.startswith("data:"):
        label, separator, encoded = value.partition(",")
        cap = min(maximum, max_inline)
        if not separator or label not in allowed_inline or len(encoded) > 4 * (cap // 3 + 2):
            raise ValueError("invalid inline media")
        try:
            data = base64.b64decode(encoded, validate=True)
        except binascii.Error:
            raise ValueError("invalid inline media") from None
        if not 0 < len(data) <= cap:
            raise ValueError("invalid inline media length")
        with target.open("xb") as dest:
            dest.write(data)
        return
    url = https_input(value)
    address = public_addresses(url.hostname)[0]
    client = PinnedHTTPS(url.hostname, address, seconds_left(deadline, 15))
    try:
        client.request("GET", (url.path or "/") + (("?" + url.query) if url.query else ""),
                       headers={"Accept-Encoding": "identity"})
        response = client.getresponse()
        declared = response.getheader("Content-Length")
        if (response.status != 200 or response.getheader("Content-Encoding", "identity").lower() != "identity"
                or declared is not None and not 0 < int(declared) <= maximum):
            raise ValueError("media fetch refused")
        total = 0
        with target.open("xb") as dest:
            while True:
                seconds_left(deadline, 15)
                block = response.read1(min(BLOCK, maximum - total + 1))
                if not block:
                    break
                total += len(block)
                if total > maximum:
                    raise ValueError("media exceeds size limit")
                dest.write(block)
        if not total or declared is not None and total != int(declared):
            raise ValueError("incomplete media")
    except (OSError, http.client.HTTPException, ValueError):
        raise ValueError("media fetch failed") from None
    finally:
        client.close()


def video_options(body):
    video = body.get("video_url") or body.get("source_video")
    if not video:
        references = body.get("reference_video_urls") or body.get("reference_videos")
        if not isinstance(references, list) or len(references) != 1:
            raise ValueError("one video input is required")
        video = references[0]
        if isinstance(video, dict):
            if set(video) not in ({"url"}, {"uri"}):
                raise ValueError("invalid video reference")
            video = video.get("url") or video.get("uri")
    if not isinstance(video, str) or not video.startswith("data:video/mp4;base64,"):
        https_input(video)
    mode = choice({"mode": body.get("variant") or body.get("quality") or "turbo"}, "mode", "turbo", MODES)
    resolution = choice({"res": body.get("target_resolution") or body.get("resolution") or body.get("size") or "2k"},
                        "res", "2k", RESOLUTIONS)
    color = choice(body, "color_correction", "wavelet", ("wavelet", "none"))
    window = number(body, "decode_every", 16, 8, 32, integer=True)
    return video, MODES[mode], RESOLUTIONS[resolution], color, window // 4 * 4, number(body, "seed", 1, 0, 2**31-1, integer=True)


def output_size(width, height, target):
    scale = min(target[0] / min(width, height), target[1] / max(width, height))
    return max(2, 2 * round(width * scale / 2)), max(2, 2 * round(height * scale / 2))


def probe_video(path, deadline):
    info = subprocess.run([str(MEDIA_BIN / "ffprobe"), "-v", "error", "-protocol_whitelist", "file,pipe", "-f", "mov",
                           "-select_streams", "v:0", "-show_entries", "stream=width,height,r_frame_rate,nb_frames:format=duration",
                           "-of", "json", str(path)], check=True, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                          timeout=seconds_left(deadline, 30))
    meta = json.loads(info.stdout)
    video = meta["streams"][0]
    width, height = video["width"], video["height"]
    duration, fps = float(meta["format"]["duration"]), Fraction(video["r_frame_rate"])
    if not 2 <= min(width, height) <= max(width, height) <= 4096 or not 0 < duration <= 65 or not 0 < fps <= 60:
        raise ValueError("video exceeds input limits")
    frames = video.get("nb_frames")
    if not 0 < (int(frames) if frames and frames != "N/A" else math.ceil(duration * fps)) <= MAX_FRAMES:
        raise ValueError("video frame limit exceeded")
    return width, height, fps, duration


@contextmanager
def ffmpeg_pipe(args, deadline, *, reading):
    from threading import Timer

    timeout = seconds_left(deadline, 900)
    pipe = subprocess.Popen([str(MEDIA_BIN / "ffmpeg"), "-nostdin", "-v", "error", *args], stderr=subprocess.DEVNULL,
                            stdout=subprocess.PIPE if reading else subprocess.DEVNULL,
                            stdin=subprocess.DEVNULL if reading else subprocess.PIPE)
    alarm = Timer(timeout, pipe.kill)
    alarm.daemon = True
    alarm.start()
    try:
        stream = pipe.stdout if reading else pipe.stdin
        with stream:
            yield stream
        if pipe.wait(timeout=seconds_left(deadline, 30)):
            raise ValueError("video codec failed")
    finally:
        alarm.cancel()
        if pipe.poll() is None:
            pipe.kill()
            pipe.wait(timeout=5)


def frame_chunks(stream, width, height, pad, window, references):
    import numpy as np
    import torch
    from torch.nn import functional as F

    stride, decoded, count = width * height * 3, 0, window + 1
    while data := stream.read(stride * count):
        if len(data) % stride or decoded + len(data) // stride > MAX_FRAMES:
            raise ValueError("invalid raw video stream")
        frames = np.frombuffer(data, dtype=np.uint8).copy().reshape(-1, height, width, 3)
        tensor = torch.from_numpy(frames).permute(0, 3, 1, 2).to(dtype=torch.bfloat16)
        tensor = F.pad(tensor / 127.5 - 1, (0, pad[0], 0, pad[1]), mode="replicate")
        if references is not None:
            if len(references) + len(tensor) > 512:
                raise ValueError("video segment exceeds streaming buffer")
            references.extend(tensor)
        yield tensor.permute(1, 0, 2, 3).unsqueeze(0).contiguous()
        decoded += len(tensor)
        count = window


class SegmentWriter:
    def __init__(self, destination, width, height, references):
        self.destination, self.width, self.height, self.references = destination, width, height, references
        self.frames = 0

    def append(self, segment):
        import torch
        from torch.nn import functional as F

        count = segment.shape[2]
        if self.frames + count > MAX_FRAMES:
            raise ValueError("too many output frames")
        for begin in range(0, count, 8):
            work = segment[0, :, begin:begin+8].permute(1, 0, 2, 3).float()
            if self.references is not None:
                reference = torch.stack([self.references.popleft() for _ in work]).to(work)
                correction = reference - work
                axis = work.new_tensor([.25, .5, .25])
                kernel = (axis[:, None] * axis[None, :]).expand(3, 1, 3, 3).contiguous()
                for i in range(5):
                    dilation = 1 << i
                    padded = F.pad(correction, (dilation,) * 4, mode="replicate")
                    correction = F.conv2d(padded, kernel, dilation=dilation, groups=3)
                work = work + correction
            rgb = ((work[:, :, :self.height, :self.width].clamp(-1, 1) + 1) * 127.5).round().byte()
            self.destination.write(rgb.permute(0, 2, 3, 1).contiguous().cpu().numpy().tobytes())
        self.frames += count


class MediaRunner(Runner):
    """Produce verified, bounded execution-store output from an isolated working directory."""

    def render_job(self, inputs, destination, limit):
        require_offline()
        if self.root is None:
            raise ValueError("model not loaded")
        self.validate_inputs(inputs)
        started = time.monotonic()
        try:
            deadline = started + min(limit, self.spec["timeout"])
            seconds_left(deadline, 900)
            summary = self.render(inputs, destination, deadline)
            seconds_left(deadline, 900)
            if not destination.is_file() or destination.is_symlink() or not 0 < destination.stat().st_size <= MAX_RESULT_BYTES:
                raise ValueError("invalid media output size")
        except Exception:
            raise ValueError("portable media inference failed") from None
        print(json.dumps({"stage": "portable_inference", "elapsed_ms": round((time.monotonic() - started) * 1000)}), flush=True)
        return summary

    def infer(self, inputs):
        with tempfile.TemporaryDirectory(prefix="portable-media-") as directory:
            artifact = Path(directory) / "result"
            self.render_job(inputs, artifact, self.spec["timeout"])
            with artifact.open("rb") as stream:
                while block := stream.read(BLOCK):
                    yield block


class FlashVSR(MediaRunner):
    def open_model(self, root):
        require_media_tools()
        self.pipeline = None
        self.mode = None
        self._configure(root, "turbo", 1, 16)

    def _configure(self, root, mode, seed, window):
        import torch
        from inference import build_inference_pipeline
        from inference.hardware import detect_hardware
        from inference.loading import ModelPaths
        from inference.presets import stream_config_for_mode
        from operators import flashvsr_attn

        if self.mode == mode:
            self.pipeline.config.seed = seed
            self.pipeline.config.decoder.decode_every = window
            return
        self.pipeline = None
        self.mode = None
        torch.cuda.empty_cache()
        hardware = detect_hardware("cuda:0")
        if not (getattr(flashvsr_attn, "__file__", None) or getattr(flashvsr_attn, "__path__", None)):
            raise ValueError("native FlashVSR attention operator required")
        if hardware.triton_block_sparse:
            attention = "triton_block_sparse"
        elif hardware.block_sparse:
            attention = "block_sparse"
        else:
            raise ValueError("GPU does not support FlashVSR sparse attention")
        config = stream_config_for_mode(mode, device="cuda:0", seed=seed, decode_every=window,
                                        tiny_decoder_mode="auto", tiny_decoder_channels_last=True,
                                        attn_kernel=attention, color_correction=False)
        models = ModelPaths(dit=str(root / mode / "dit.safetensors"),
                            lq_projection=str(root / mode / "lq_proj_in.safetensors"),
                            context=str(root / "prompt_tensor/posi_prompt.pth"),
                            tiny_decoder=str(root / "TCDecoder.ckpt"))
        self.pipeline = build_inference_pipeline(config, models)
        self.mode = mode

    def validate_inputs(self, inputs):
        if not isinstance(inputs, dict) or inputs.keys() - self.fields:
            raise ValueError("invalid video inputs")
        video_options(inputs)

    def render(self, inputs, destination, deadline):
        video, mode, size, color, window, seed = video_options(inputs)
        source = destination.with_name("source.mp4")
        fetch_media(video, source, deadline=deadline, maximum=MAX_INPUT, allowed_inline={"data:video/mp4;base64"})
        return self.upscale_file(source, destination, mode=mode, target=size, color=color,
                                 window=window, seed=seed, deadline=deadline)

    def upscale_file(self, source: Path, destination: Path, *, mode, target, color, window, seed, deadline):
        """Internal handoff for a trusted local video. The caller owns both file paths."""
        import torch
        from inference.preprocessing import TemporalVideoStream
        from inference.randomness import set_inference_seed

        require_offline()
        if (self.root is None or source.is_symlink() or not source.is_file() or source == destination
                or not 0 < source.stat().st_size <= MAX_INPUT or destination.exists() or destination.is_symlink()
                or mode not in ("turbo", "base") or target not in RESOLUTIONS.values()
                or color not in ("wavelet", "none") or window not in range(8, 33, 4)):
            raise ValueError("invalid local video handoff")
        width, height, fps, duration = probe_video(source, deadline)
        width, height = output_size(width, height, target)
        pad = (-width % 128, -height % 128)
        self._configure(self.root, mode, seed, window)
        set_inference_seed(seed)
        files = ["-protocol_whitelist", "file,pipe", "-f", "mov", "-enable_drefs", "0", "-i", str(source)]
        decode = [*files, "-map", "0:v:0", "-vf", f"scale={width}:{height}:flags=bicubic",
                  "-vsync", "0", "-pix_fmt", "rgb24", "-f", "rawvideo", "pipe:1"]
        encode = ["-f", "rawvideo", "-pix_fmt", "rgb24", "-s", f"{width}x{height}", "-r", str(fps),
                  "-i", "pipe:0", *files, "-map", "0:v:0", "-map", "1:a:0?", "-c:v", "libx264", "-preset", "fast",
                  "-pix_fmt", "yuv420p", "-c:a", "aac", "-movflags", "+faststart", "-f", "mp4", "-n", str(destination)]
        refs = deque() if color == "wavelet" else None
        with ffmpeg_pipe(decode, deadline, reading=True) as incoming, ffmpeg_pipe(encode, deadline, reading=False) as outgoing:
            chunks = frame_chunks(incoming, width, height, pad, window * 4, refs)
            stream = TemporalVideoStream(chunks, compression=4, model_compression=4)
            writer = SegmentWriter(outgoing, width, height, refs)
            try:
                with torch.inference_mode():
                    self.pipeline.runner.run(stream, None, segment_writer=writer)
            finally:
                stream.close()
        if writer.frames == 0:
            raise ValueError("empty video output")
        return {"format": "mp4", "duration_seconds": round(duration, 3), "width": width, "height": height,
                "mode": mode, "billing_seconds": max(duration, writer.frames / 24)}
