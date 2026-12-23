"""ACE-Step XL-Turbo with offline checkpoints and private style/cover inputs."""
import json
import math
import os
from pathlib import Path
import re
import subprocess

from .base import choice, flag, number, require_offline
from .flashvsr import MEDIA_BIN, MediaRunner, fetch_media, https_input, require_media_tools, seconds_left


CODECS = {"mp3": "libmp3lame", "wav": "pcm_s16le", "flac": "flac"}
MIME = {"mp3": "audio/mpeg", "wav": "audio/wav", "flac": "audio/flac"}
LM = "acestep-5Hz-lm-1.7B"
DIT = "acestep-v15-xl-turbo"
REFERENCE_TYPES = {f"data:audio/{mime};base64" for mime in ("mpeg", "mp3", "wav", "flac", "ogg", "mp4")}
VOICE = re.compile(r"[a-z]{2,3}(?:-[A-Z]{2})?|unknown")
KEY = re.compile(r"([A-Ga-g])([#b♯♭]?)\s*(m|min|minor|maj|major)?", re.I)


def text(body, key, maximum, default=""):
    value = body.get(key, default)
    if not isinstance(value, str) or len(value) > maximum or "\x00" in value:
        raise ValueError("invalid music text")
    return value.strip()


def music_fields(body, *, max_duration, seed_max=2**31-1):
    fmt = text(body, "audio_format", 8, text(body, "response_format", 8, "mp3")).lower()
    voice = text(body, "vocal_language", 16, "unknown") or "unknown"
    voice = {"english": "en", "chinese": "zh", "japanese": "ja", "korean": "ko", "cantonese": "yue"}.get(voice.lower(), voice)
    key = text(body, "key_scale", 16)
    if key.lower() in ("auto", "none", "n/a"):
        key = ""
    match = KEY.fullmatch(key)
    if not VOICE.fullmatch(voice) or key and match is None:
        raise ValueError("invalid music language or key")
    if match:
        mode = "minor" if (match[3] or "").lower() in ("m", "min", "minor") else "major"
        key = f"{match[1].upper()}{match[2]} {mode}"
    return {
        "format": choice({"format": fmt}, "format", "mp3", CODECS),
        "duration": number(body, "duration", 60, 10, max_duration),
        "bpm": round(number(body, "bpm", 0, 30, 300)) if "bpm" in body else None,
        "seed": number(body, "seed", -1, -1, seed_max, integer=True),
        "instrumental": flag(body, "instrumental", False), "key": key, "voice": voice,
    }


def ace_options(body):
    opts = music_fields(body, max_duration=480)
    opts.update(prompt=text(body, "prompt", 2000), lyrics=text(body, "lyrics", 4096))
    reference = body.get("reference_audio") or body.get("reference_audio_url")
    if not (opts["prompt"] or opts["lyrics"]):
        raise ValueError("music input required")
    cover_keys = {"cover_strength", "audio_cover_strength", "cover_noise_strength"}
    expansion = {"expand_prompt", "use_cot_caption"} & body.keys()
    if len(expansion) == 2 and body["expand_prompt"] != body["use_cot_caption"]:
        raise ValueError("conflicting caption options")
    opts["expand"] = flag(body, "expand_prompt" if "expand_prompt" in body else "use_cot_caption", len(opts["prompt"]) < 40)
    if reference is None:
        if (cover_keys | {"reference_mode"}) & body.keys():
            raise ValueError("reference audio required")
        return opts
    if not isinstance(reference, str) or reference.partition(",")[0] not in REFERENCE_TYPES:
        https_input(reference)
    if expansion:
        raise ValueError("caption expansion is unavailable with reference audio")
    mode = choice(body, "reference_mode", "style", ("style", "cover", "cover-nofsq", "cover_nofsq"))
    mode = "style" if mode == "style" else "cover"
    if mode == "style" and cover_keys & body.keys():
        raise ValueError("cover strength requires cover mode")
    strength = number(body, "cover_strength", .45, 0, 1)
    alias = number(body, "audio_cover_strength", strength, 0, 1)
    if "cover_strength" in body and alias != strength:
        raise ValueError("conflicting cover strength")
    opts.update(reference=reference, mode=mode, strength=.2 if mode == "style" else alias,
                noise=number(body, "cover_noise_strength", 0, 0, 1))
    return opts


def audio_duration(destination, deadline):
    probe = subprocess.run([str(MEDIA_BIN / "ffprobe"), "-v", "error", "-protocol_whitelist", "file,pipe",
                            "-show_entries", "format=duration", "-of", "json", str(destination)],
                           check=True, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=seconds_left(deadline, 20))
    duration = float(json.loads(probe.stdout)["format"]["duration"])
    if not math.isfinite(duration) or not 0 < duration <= 500:
        raise ValueError("invalid audio duration")
    return round(duration, 3)


def probe_decoded_audio(destination, deadline):
    probe = subprocess.run([str(MEDIA_BIN / "ffprobe"), "-v", "error", "-protocol_whitelist", "file,pipe",
                            "-select_streams", "a:0", "-show_entries", "stream=sample_rate,channels",
                            "-of", "json", str(destination)],
                           check=True, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=seconds_left(deadline, 20))
    streams = json.loads(probe.stdout).get("streams") or []
    stream = streams[0] if streams else {}
    sample_rate = int(stream.get("sample_rate") or 48000)
    channels = int(stream.get("channels") or 2)
    if not 8000 <= sample_rate <= 192000 or not 1 <= channels <= 8:
        raise ValueError("invalid audio stream metadata")
    proc = subprocess.Popen([str(MEDIA_BIN / "ffmpeg"), "-nostdin", "-v", "error", "-protocol_whitelist", "file,pipe",
                             "-i", str(destination), "-vn", "-map", "0:a:0", "-ar", str(sample_rate),
                             "-ac", str(channels), "-f", "s16le", "pipe:1"],
                            stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
    total_bytes = 0
    try:
        while chunk := proc.stdout.read(65536):
            total_bytes += len(chunk)
    finally:
        proc.stdout.close()
    if proc.wait(timeout=seconds_left(deadline, 30)) != 0 or total_bytes <= 0:
        raise ValueError("failed to decode final audio stream")
    frames = total_bytes // (channels * 2)
    duration_ms = int(round((frames * 1000.0) / float(sample_rate)))
    if not 0 < duration_ms <= 500_000:
        raise ValueError("invalid decoded audio duration")
    return {
        "duration_ms": duration_ms,
        "duration_seconds": round(duration_ms / 1000.0, 3),
        "sample_rate": sample_rate,
        "channels": channels,
    }


def encode_audio(source, destination, fmt, rate, deadline, tags=None):
    metadata = [arg for k, v in (tags or {}).items() for arg in ("-metadata", f"{k}={v}")]
    command = [str(MEDIA_BIN / "ffmpeg"), "-nostdin", "-v", "error", "-protocol_whitelist", "file,pipe", "-f", "wav", "-i", str(source),
               "-map_metadata", "-1", "-vn", "-c:a", CODECS[fmt], "-ar", str(rate), "-ac", "2"]
    if fmt == "mp3":
        command += ["-b:a", "320k"]
    subprocess.run([*command, *metadata, "-f", fmt, "-n", str(destination)], check=True,
                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=seconds_left(deadline, 50))


def prepare_reference(value, destination, deadline, *, max_inline=2 << 20):
    source = destination.with_name("reference.input")
    fetch_media(value, source, deadline=deadline, maximum=50 << 20, allowed_inline=REFERENCE_TYPES, max_inline=max_inline)
    with source.open("rb") as stream:
        header = stream.read(16)
    formats = ((header[:4] == b"RIFF" and header[8:12] == b"WAVE", "wav"),
               (header.startswith(b"fLaC"), "flac"), (header.startswith(b"OggS"), "ogg"),
               (header[4:8] == b"ftyp", "mov"),
               (header.startswith(b"ID3") or len(header) > 1 and header[0] == 255 and header[1] & 224 == 224, "mp3"))
    fmt = next((name for matches, name in formats if matches), None)
    if fmt is None:
        raise ValueError("unsupported reference audio")
    demux = ["-enable_drefs", "0"] if fmt == "mov" else []
    subprocess.run([str(MEDIA_BIN / "ffmpeg"), "-nostdin", "-v", "error", "-protocol_whitelist", "file,pipe", "-f", fmt, *demux,
                    "-i", str(source), "-vn", "-map_metadata", "-1", "-t", "480", "-ar", "48000", "-ac", "2",
                    "-c:a", "pcm_s16le", "-f", "wav", "-n", str(destination)], check=True, stdout=subprocess.DEVNULL,
                   stderr=subprocess.DEVNULL, timeout=seconds_left(deadline, 60))
    return destination


def configure_allocator():
    # Configure before importing torch. Native, non-expandable segments also work without snapshots.
    for name in ("PYTORCH_ALLOC_CONF", "PYTORCH_CUDA_ALLOC_CONF"):
        os.environ[name] = "expandable_segments:False"


class AceStep(MediaRunner):
    def open_model(self, root):
        require_offline()
        require_media_tools()
        configure_allocator()
        os.environ["ACESTEP_CHECKPOINTS_DIR"] = str(root)
        os.environ["ACESTEP_DISABLE_TQDM"] = "1"
        import acestep
        import torch
        from acestep.handler import AceStepHandler
        from acestep.llm_inference import LLMHandler

        if not torch.cuda.is_available() or torch.cuda.get_device_properties(0).major < 8:
            raise ValueError("CUDA BF16 is required for ACE-Step")
        if not any((root / DIT).glob("*.safetensors")):
            raise ValueError("missing ACE-Step DiT weights")
        self.dit = AceStepHandler()
        def offline_check(**kwargs):
            if Path(kwargs["checkpoint_path"]).resolve() != root.resolve():
                raise ValueError("unverified ACE-Step weight directory")
        self.dit._ensure_models_present = offline_check
        _, ok = self.dit.initialize_service(project_root=str(Path(acestep.__file__).resolve().parent.parent),
                                           config_path=DIT, device="cuda", use_flash_attention=True,
                                           compile_model=False, offload_to_cpu=False, offload_dit_to_cpu=False,
                                           quantization=None, use_mlx_dit=False)
        if not ok or self.dit.model is None or not str(self.dit.device).startswith("cuda"):
            raise ValueError("ACE-Step GPU initialization failed")
        self.lm = LLMHandler()
        _, ok = self.lm.initialize(checkpoint_dir=str(root), lm_model_path=LM, backend="vllm", device="cuda",
                                   offload_to_cpu=False, dtype=torch.bfloat16)
        if not ok or not self.lm.llm_initialized or not str(self.lm.device).startswith("cuda"):
            raise ValueError("ACE-Step planning model initialization failed")

    def validate_inputs(self, inputs):
        if not isinstance(inputs, dict) or inputs.keys() - self.fields:
            raise ValueError("invalid ACE-Step inputs")
        ace_options(inputs)

    def render(self, inputs, destination, deadline):
        import soundfile
        from acestep.inference import GenerationConfig, GenerationParams, generate_music

        require_offline()
        opts = ace_options(inputs)
        reference = (prepare_reference(opts["reference"], destination.with_name("reference.wav"), deadline)
                     if "reference" in opts else None)
        cover = opts.get("mode") == "cover"
        thinking = reference is None
        params = GenerationParams(
            task_type="cover-nofsq" if cover else "text2music",
            instruction="Generate audio semantic tokens based on the given conditions:" if cover else
                        "Fill the audio semantic mask based on the given conditions:",
            caption=opts["prompt"] or "high quality studio produced song", lyrics=opts["lyrics"],
            instrumental=opts["instrumental"], vocal_language=opts["voice"], bpm=opts["bpm"], keyscale=opts["key"],
            duration=float(opts["duration"]), inference_steps=8, seed=opts["seed"], guidance_scale=1., shift=3.,
            src_audio=str(reference) if cover else None, reference_audio=str(reference) if reference and not cover else None,
            audio_cover_strength=opts.get("strength", 1.), cover_noise_strength=opts.get("noise", 0.),
            enable_normalization=True, normalization_db=-1., thinking=thinking, use_cot_metas=thinking,
            use_cot_caption=thinking and opts["expand"], use_cot_language=thinking and opts["voice"] == "unknown",
            use_constrained_decoding=True)
        seed = opts["seed"]
        result = generate_music(self.dit, self.lm, params, GenerationConfig(batch_size=1, use_random_seed=seed < 0,
                                seeds=None if seed < 0 else [seed], audio_format="wav"), save_dir=None)
        if not result.success or not result.audios:
            raise ValueError("ACE-Step generation failed")
        item = result.audios[0]
        audio = item["tensor"].detach().cpu().float().numpy()
        if audio.ndim == 2 and audio.shape[0] in (1, 2):
            audio = audio.T
        wav = destination.with_name("generation.wav")
        soundfile.write(wav, audio, int(item.get("sample_rate") or 48000), format="WAV")
        encode_audio(wav, destination, opts["format"], 48000, deadline)
        return {"format": opts["format"], "duration_seconds": audio_duration(destination, deadline)}
