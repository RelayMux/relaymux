"""Platform-independent inputs, verified model files and image result custody."""
import base64
import binascii
from hashlib import file_digest, sha256
from io import BytesIO
import json
import math
import os
from pathlib import Path
import re
import secrets
import time


MAX_IMAGE = 2 << 20
MAX_RESULT = 15 << 20  # Execution storage has a 16 MiB envelope budget.
PATH_PART = re.compile(r"[A-Za-z0-9][A-Za-z0-9._-]{0,127}")
DEVICE = re.compile(r"CON|PRN|AUX|NUL|(?:COM|LPT)[1-9]", re.I)


def weight_path(name):
    return len(name) <= 240 and all(PATH_PART.fullmatch(part) and not part.endswith(".")
                                    and not DEVICE.fullmatch(part.split(".")[0]) for part in name.split("/"))


def require_offline():
    if any(os.environ.get(k) != "1" for k in ("HF_HUB_OFFLINE", "TRANSFORMERS_OFFLINE")):
        raise ValueError("offline model runtime required")


def decode_image(encoded):
    if type(encoded) is not str or not encoded or len(encoded) > 4 * ((MAX_IMAGE + 2) // 3):
        raise ValueError("invalid image input")
    try:
        raw = base64.b64decode(encoded, validate=True)
    except binascii.Error:
        raise ValueError("invalid image input") from None
    if not raw or len(raw) > MAX_IMAGE:
        raise ValueError("invalid image input")
    from PIL import Image, ImageOps
    try:
        with Image.open(BytesIO(raw), formats=("PNG", "JPEG", "WEBP")) as image:
            if max(image.size) > 4096 or getattr(image, "n_frames", 1) != 1:
                raise ValueError("invalid image dimensions")
            oriented = ImageOps.exif_transpose(image)
            result = oriented.convert("RGBA" if "A" in image.getbands() or "transparency" in image.info else "RGB")
            result.info.clear()
            return result
    except (OSError, Image.DecompressionBombError):
        raise ValueError("invalid image input") from None


def number(body, key, default, minimum, maximum, *, integer=False):
    value = body.get(key, default)
    if (type(value) not in ((int,) if integer else (int, float)) or not minimum <= value <= maximum
            or not math.isfinite(value)):
        raise ValueError("invalid model parameter")
    return value


def flag(body, key, default):
    value = body.get(key, default)
    if type(value) is not bool:
        raise ValueError("invalid model flag")
    return value


def choice(body, key, default, choices):
    value = body.get(key, default)
    if not isinstance(value, str) or value not in choices:
        raise ValueError("invalid model option")
    return value


def prompt(body, key="prompt", default=""):
    value = body.get(key, default)
    if not isinstance(value, str) or len(value) > 2048 or "\x00" in value:
        raise ValueError("invalid prompt")
    return value


def seed(body):
    return number(body, "seed", secrets.randbelow(1 << 31), 0, (1 << 32) - 1, integer=True)


def image_result(image, fmt="png"):
    MIME = {"png": "image/png", "jpeg": "image/jpeg", "webp": "image/webp"}
    if not 0 < min(image.size) <= max(image.size) <= 4096 or fmt not in MIME:
        raise ValueError("invalid result image")
    out = BytesIO()
    clean = image.convert("RGB") if fmt == "jpeg" else image.copy()
    clean.info.clear()
    clean.save(out, format=fmt.upper())
    data = out.getvalue()
    return {"b64_json": base64.b64encode(data).decode("ascii"), "mime_type": MIME[fmt],
            "width": clean.width, "height": clean.height}


def layer_result(images, *, tight, threshold):
    if not 1 <= len(images) <= 16:
        raise ValueError("invalid layer count")
    width, height = images[0].size
    result = []
    for index, image in enumerate(images):
        if image.size != (width, height):
            raise ValueError("inconsistent layer canvas")
        rgba = image.convert("RGBA")
        bounds = {"x": 0, "y": 0, "w": 1, "h": 1}
        cropped = False
        if index and tight:
            box = rgba.getchannel("A").point([int(a >= threshold) * 255 for a in range(256)]).getbbox()
            if box is None:
                continue
            left, top, right, bottom = box
            bounds = dict(x=round(left / width, 4), y=round(top / height, 4),
                          w=round((right - left) / width, 4), h=round((bottom - top) / height, 4))
            rgba = rgba.crop(box)
            cropped = True
        result.append(dict(image_result(rgba), layer_index=len(result),
                           role="foreground" if index else "background", bounds=bounds,
                           already_cropped=cropped))
    return {"layers": result, "canvas": {"width": width, "height": height}}


class Runner:
    """Implements contract.Runtime, with a streaming file path for large checkpoints."""

    def __init__(self, model):
        self.spec = model
        self.fields = frozenset(model["inputs"].split())
        self.root = None

    def load(self, weights):
        # contract.WorkerAdapter already validated these bytes against its manifest.
        import tempfile
        require_offline()
        directory = tempfile.TemporaryDirectory(prefix="portable-weights-")
        root = Path(directory.name)
        try:
            for name, value in weights.items():
                if not weight_path(name) or type(value) is not bytes:
                    raise ValueError("invalid model file")
                path = root / name
                path.parent.mkdir(parents=True, exist_ok=True)
                with path.open("xb") as f:
                    f.write(value)
            self.load_tree(root, {k: sha256(v).hexdigest() for k, v in weights.items()})
        except BaseException:
            directory.cleanup()
            raise
        # Lazy loaders retain the original path. Keep it alive until worker exit.
        self._weights_dir = directory

    def load_tree(self, root, pins, *, verified=False):
        require_offline()
        if (not pins or any(pins.get(k) != v for k, v in self.spec.get("pins", {}).items())
                or not set(self.spec.get("required", ())) <= pins.keys()):
            raise ValueError("incomplete model files")
        for name, digest in pins.items():
            if not weight_path(name) or not re.fullmatch(r"[a-f0-9]{64}", digest):
                raise ValueError("invalid model file pin")
        actual = set()
        for path in root.rglob("*"):
            if path.is_symlink():
                raise ValueError("unexpected model link")
            if path.is_file():
                name = path.relative_to(root).as_posix()
                if name not in pins:
                    raise ValueError("unexpected model file")
                actual.add(name)
                if not verified:
                    with path.open("rb") as stream:
                        if file_digest(stream, "sha256").hexdigest() != pins[name]:
                            raise ValueError("model checksum mismatch")
        if actual != pins.keys():
            raise ValueError("missing model file")
        self.open_model(root)
        self.root = root

    def validate_inputs(self, inputs):
        if not isinstance(inputs, dict) or inputs.keys() - self.fields or "image_base64" not in inputs:
            raise ValueError("invalid model inputs")

    def infer(self, inputs):
        require_offline()
        if self.root is None:
            raise ValueError("model not loaded")
        self.validate_inputs(inputs)
        started = time.monotonic()
        try:
            result = self.run(decode_image(inputs["image_base64"]), inputs)
            encoded = json.dumps(result, allow_nan=False, separators=(",", ":")).encode()
            if len(encoded) > MAX_RESULT:
                raise ValueError("result too large")
        except Exception:
            # Model dependencies can raise errors containing inputs or local paths.
            raise ValueError("portable inference failed") from None
        print(json.dumps({"stage": "portable_inference", "elapsed_ms": round((time.monotonic() - started) * 1000)}), flush=True)
        yield encoded
