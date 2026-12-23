"""YuE2 generation from text or a previously supplied ABC score."""
import importlib.metadata
import re
import secrets
import time

from .ace_step import encode_audio, music_fields, probe_decoded_audio, text
from .base import choice, flag, number, require_offline
from .flashvsr import MediaRunner, require_media_tools, seconds_left


MAX_ABC_BYTES = 32000

DISCLOSURE = {
    "model_name": "YuE2-3B",
    "upstream_repo": "m-a-p/YuE2-3B",
    "vae_repo": "m-a-p/YuE2-Vae",
    "license": "YuE2-3B Commercial / Authorized Deployment",
    "access_mode": "public",
    "commercial_use_allowed": True,
    "ai_generated": True,
    "ai_generated_disclosure": "AI-generated audio created with YuE2-3B",
}


def _truncate_utf8(value, max_bytes):
    raw = value.encode("utf-8")
    if len(raw) <= max_bytes:
        return value
    return raw[:max_bytes].decode("utf-8", errors="ignore").rstrip()


def classify_abc_score(raw_abc, *, cot, include_abc_score, plan_truncated=False, max_bytes=MAX_ABC_BYTES):
    if cot == "off" or not include_abc_score:
        return "disabled", None
    txt = raw_abc.strip() if isinstance(raw_abc, str) else ""
    if not txt:
        return "missing", None
    if "\x00" in txt:
        return "invalid", None
    lines = [ln.rstrip() for ln in txt.splitlines()]
    if any(ln.lstrip().startswith("%%") for ln in lines):
        return "invalid", None
    if not any(re.match(r"^K:\s*\S", ln.strip()) for ln in lines):
        return "invalid", None
    if plan_truncated or len(txt.encode("utf-8")) > max_bytes:
        clipped = _truncate_utf8(txt, max_bytes)
        return ("truncated", clipped) if clipped else ("invalid", None)
    body_lines = [ln.strip() for ln in lines if ln.strip() and not re.match(r"^[A-Za-z]:|%", ln.strip())]
    if not any("|" in ln and re.search(r"[A-Ga-gz]", ln) for ln in body_lines):
        return "invalid", None
    return "ready", txt


def yue_options(body):
    if "reference_audio" in body or "reference_audio_url" in body:
        raise ValueError("GPU generation requires a previously transcribed reference")
    normalized = dict(body)
    for name in ("seconds", "duration_seconds"):
        if "duration" not in normalized and name in body:
            normalized["duration"] = body[name]
    info = music_fields(normalized, max_duration=300, seed_max=2**63 - 1)
    description = next(filter(None, (text(body, k, 2000) for k in ("prompt", "style", "tags"))), "")
    lyrics = text(body, "lyrics", 8192)
    if not (lyrics or description):
        raise ValueError("music prompt or lyrics required")
    style = [description]
    if info["instrumental"] or not lyrics:
        lyrics = "[Instrumental]"
        style.append("instrumental, no vocals")
    elif info["voice"] != "unknown":
        style.append("vocal language " + info["voice"])
    if info["bpm"] is not None:
        style.append(f"{info['bpm']} BPM")
    if info["key"]:
        style.append(info["key"])
    cot = choice(body, "cot", "full", ("full", "melody", "off"))
    abc = text(body, "abc", 32768) or text(body, "abc_score", 32768)
    if abc and (cot == "off" or any(line.lstrip().startswith("%%") for line in abc.splitlines())):
        raise ValueError("incompatible ABC score")
    tokens = round(info["duration"] * 25)
    return dict(info, style=", ".join(filter(None, style)), lyrics=lyrics, cot=cot, abc=abc or None,
                cfg=number(body, "cfg_scale", 0, 0, 5) if "cfg_scale" in body else None,
                ode=number(body, "ode_steps", 32, 8, 64, integer=True),
                abc_tokens=number(body, "abc_max_tokens", 2048 if info["duration"] <= 90 else 4096, 64, 4096, integer=True),
                min_tokens=min(200, max(50, tokens // 2)), max_tokens=tokens,
                include_abc=flag(body, "include_abc_score", cot != "off"))


class YuE2(MediaRunner):
    def open_model(self, root):
        require_offline()
        require_media_tools()
        if importlib.metadata.version("yue2-infer") != "0.1.5":
            raise ValueError("unexpected YuE2 runtime version")
        import torch
        from yue2.modeling_vae import YuE2VAE
        from yue2.pipeline import YuE2Pipeline
        from yue2.protocol import GenerationConfig

        if not torch.cuda.is_available():
            raise ValueError("YuE2 CUDA device unavailable")
        self.model = YuE2Pipeline(str(root / "YuE2-3B"), str(root / "YuE2-Vae"), device="cuda",
                                  memory_budget_gib=24, backend="torch", generation_config=GenerationConfig(ode_steps=32),
                                  verify_hashes=False, quantization="none", offload_ar=False, progress=False)
        param = next(self.model._load_model().parameters())
        if param.device.type != "cuda" or param.dtype != torch.bfloat16:
            raise ValueError("YuE2 GPU BF16 activation failed")
        self.model._vae = YuE2VAE.from_pretrained(self.model.vae_dir, decoder_only=True, device="cpu", local_files_only=True)

    def validate_inputs(self, inputs):
        if not isinstance(inputs, dict) or inputs.keys() - self.fields:
            raise ValueError("invalid YuE2 inputs")
        yue_options(inputs)

    def render(self, inputs, destination, deadline):
        import soundfile
        import torch
        from yue2.protocol import GenerationConfig

        spec = yue_options(inputs)
        seed = spec["seed"] if spec["seed"] >= 0 else secrets.randbelow(2**31)
        cutoff = min(deadline, time.monotonic() + min(630, max(180, spec["duration"] * 1.8 + 90)))
        def cancelled():
            return time.monotonic() >= cutoff
        self.model.generation_config = GenerationConfig(ode_steps=spec["ode"])
        request = self.model._request(style=spec["style"], lyrics=spec["lyrics"], cot=spec["cot"], seed=seed,
                                      abc=spec["abc"], cfg_scale=spec["cfg"])
        with torch.inference_mode():
            plan = self.model.plan(request=request, abc_sampling={"max_tokens": spec["abc_tokens"]}, cancelled=cancelled)
            tokens = self.model.generate_semantic(plan, sampling={"min_tokens": spec["min_tokens"], "max_tokens": spec["max_tokens"]},
                                                  cancelled=cancelled)
            latents = self.model.synthesize(tokens, cancelled=cancelled)
            seconds_left(cutoff, 630)
            waveform = self.model.decode(latents)
        wav = destination.with_name("generated.wav")
        rate = 48000
        if waveform.ndim == 2 and waveform.shape[0] in (1, 2):
            waveform = waveform.T
        soundfile.write(wav, waveform, rate, format="WAV")
        encode_audio(wav, destination, spec["format"], rate, deadline,
                     {"artist": DISCLOSURE["model_name"], "copyright": DISCLOSURE["license"],
                      "comment": DISCLOSURE["ai_generated_disclosure"]})
        probed = probe_decoded_audio(destination, deadline)
        score_status, abc_text = classify_abc_score(
            getattr(plan, "abc", None) or spec["abc"],
            cot=spec["cot"],
            include_abc_score=spec["include_abc"],
            plan_truncated=bool(getattr(plan, "truncated", False)),
        )
        info = dict(
            format=spec["format"],
            duration_seconds=probed["duration_seconds"],
            duration_ms=probed["duration_ms"],
            sample_rate=probed["sample_rate"],
            channels=probed["channels"],
            cot=spec["cot"],
            score_status=score_status,
            seed_used=seed,
            metadata=dict(DISCLOSURE),
        )
        if abc_text:
            info["abc_score"] = abc_text
        return info
