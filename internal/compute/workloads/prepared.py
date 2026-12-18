"""CPU-only cache preparation and offline GPU activation. No provider SDK here."""
import hashlib
import hmac
import http.server
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import threading
import urllib.parse
import urllib.request

HERE = Path(__file__).resolve().parent
SOURCES = {
    "comfyui": ("stabilityai/sdxl-turbo", "71153311d3dbb46851df1931d3ca6e939de83304"),
    "vllm": ("Qwen/Qwen2.5-0.5B-Instruct", "7ae557604adf67be50417f59c2c2f167def9a775"),
}
COMFY_REV = "51696e3fdcdfad657cb15854345fbcbbe70eef8d"
FILES = {
    "comfyui": {
        "sd_xl_turbo_1.0_fp16.safetensors": ("e869ac7d6942cb327d68d5ed83a40447aadf20e0c3358d98b2cc9e270db0da26", 6938081905),
    },
    "vllm": {
        "model.safetensors": ("fdf756fa7fcbe7404d5c60e26bff1a0c8b8aa1f72ced49e7dd0210fe288fb7fe", 988097824),
        "config.json": ("18e18afcaccafade98daf13a54092927904649e1dd4eba8299ab717d5d94ff45", 659),
        "generation_config.json": ("e558847a8b4402616f1273797b015104dc266fe4b520056fca88823ba8f8ebe6", 242),
        "tokenizer.json": ("c0382117ea329cdf097041132f6d735924b697924d6f6fc3945713e96ce87539", 7031645),
        "tokenizer_config.json": ("5b5d4f65d0acd3b2d56a35b56d374a36cbc1c8fa5cf3b3febbbfabf22f359583", 7305),
        "vocab.json": ("ca10d7e9fb3ed18575dd1e277a2579c16d108e32f27439684afa0e10b1440910", 2776833),
        "merges.txt": ("599bab54075088774b1733fde865d5bd747cbcc7a547c5bc12610e874e26f5e3", 1671839),
    },
}
HEX = re.compile("[a-f0-9]{64}")
MAX_ARCHIVE = 20 << 30


class HubRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        parts = urllib.parse.urlsplit(newurl)
        host = parts.hostname or ""
        if (parts.scheme != "https" or parts.username is not None or parts.port not in (None, 443)
                or not (host == "huggingface.co" or host.endswith((".huggingface.co", ".hf.co")))):
            raise ValueError("untrusted model redirect")
        return super().redirect_request(req, fp, code, msg, headers, newurl)


def fetch(name, url, out, size):
    # Stream directly into the attached volume. No deployment key or signed URL in logs.
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), HubRedirect())
    with opener.open(url, timeout=90) as response:
        left = size
        while left:
            data = response.read(min(8 << 20, left))
            if not data:
                raise ValueError("short weight")
            out.write(data)
            left -= len(data)
        if response.read(1):
            raise ValueError("oversized weight")


def checksum(path):
    with path.open("rb") as f:
        return hashlib.file_digest(f, "sha256").hexdigest()


def populate(root, files, engine, *, verify_only=False):
    repo, revision = SOURCES[engine]
    downloaded = 0
    for name, (digest, size) in files.items():
        if not HEX.fullmatch(digest) or not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.-]{0,120}", name):
            raise ValueError("bad manifest")
        dest = root / digest / name
        if dest.parent.is_symlink() or dest.is_symlink():
            raise ValueError("unexpected link")
        if not dest.exists() and not verify_only:
            dest.parent.mkdir(parents=True, exist_ok=True)
            with dest.open("xb") as out:
                fetch(name, f"https://huggingface.co/{repo}/resolve/{revision}/{name}", out, size)
            downloaded += size
        if not dest.is_file() or dest.stat().st_size != size or checksum(dest) != digest:
            raise ValueError("missing or corrupt weight")
    return downloaded


def build_runtime(engine, stage):
    """Build in private CPU scratch. Only the digest from this process is trusted."""
    libraries = stage / "libraries"
    subprocess.run([sys.executable, "-I", "-m", "pip", "--isolated", "install", "--no-cache-dir",
                    "--disable-pip-version-check", "--only-binary=:all:", "--no-deps", "--require-hashes",
                    "--no-compile", "--target", str(libraries), "-r", str(HERE / (engine + ".lock"))],
                   check=True, timeout=640, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    if engine == "comfyui":
        src = stage / "source.tar.gz"
        url = f"https://codeload.github.com/Comfy-Org/ComfyUI/tar.gz/{COMFY_REV}"
        opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
        with opener.open(url, timeout=80) as response, src.open("xb") as dest:
            if response.geturl() != url:
                raise ValueError("unexpected ComfyUI redirect")
            dest.write(response.read(64 << 20))
        if checksum(src) != "4183339f3643861529dfc709bd4e13c094393f51de821cec548ebdf522f08d51":
            raise ValueError("ComfyUI source drift")
        with tarfile.open(src, "r:gz") as tree:
            tree.extractall(stage, filter="data")
        (stage / ("ComfyUI-" + COMFY_REV)).rename(stage / "ComfyUI")
    with tarfile.open(stage / "runtime.tar", "w") as archive:
        for name in ("libraries", "ComfyUI"):
            if (stage / name).exists():
                archive.add(stage / name, arcname=name)
    return stage / "runtime.tar"


def volume_root():
    root = Path(os.environ["RM_CACHE_ROOT"])
    if str(root) not in ("/rm-volume", "/runpod-volume") or not root.is_dir() or root.is_symlink():
        raise ValueError("prepared volume is not mounted")
    return root


def archive_file(root, digest):
    if not HEX.fullmatch(digest):
        raise ValueError("bad archive digest")
    path = root / (digest + ".tar")
    if path.is_symlink():
        raise ValueError("unexpected archive link")
    return path


def stage_cpu(root, engine, digest):
    files = FILES[engine]
    downloaded = populate(root, files, engine, verify_only=bool(digest))
    if not digest:
        with tempfile.TemporaryDirectory() as directory:
            path = build_runtime(engine, Path(directory))
            if path.stat().st_size > MAX_ARCHIVE:
                raise ValueError("runtime too large")
            digest = checksum(path)
            target = archive_file(root, digest)
            if not target.exists():
                with path.open("rb") as src, target.open("xb") as dst:
                    shutil.copyfileobj(src, dst, 8 << 20)
    archive = archive_file(root, digest)
    if not archive.is_file() or archive.stat().st_size > MAX_ARCHIVE or checksum(archive) != digest:
        raise ValueError("runtime checksum mismatch")
    return {"archive": digest, "engine": engine, "downloaded": downloaded,
            "weights": {k: v[0] for k, v in files.items() if k.endswith(".safetensors")},
            "weight_bytes": sum(v[1] for v in files.values())}


def unpack(root, digest, local):
    # Copy first to close the hash/extract race on a shared writable filesystem.
    with archive_file(root, digest).open("rb") as src, tempfile.TemporaryFile() as verified:
        h = hashlib.sha256()
        while chunk := src.read(8 << 20):
            if verified.tell() + len(chunk) > MAX_ARCHIVE:
                raise ValueError("runtime too large")
            h.update(chunk)
            verified.write(chunk)
        if h.hexdigest() != digest:
            raise ValueError("untrusted runtime")
        verified.seek(0)
        with tarfile.open(fileobj=verified, mode="r:") as archive:
            archive.extractall(local, filter="data")


def activate():
    root, engine = volume_root(), os.environ["RM_ENGINE"]
    files = FILES[engine]
    populate(root, files, engine, verify_only=True)
    local = Path(tempfile.mkdtemp(prefix="worker-"))
    unpack(root, os.environ["RM_ARCHIVE"], local)
    libraries = str(local / "libraries")
    sys.path.insert(0, libraries)
    os.environ["PYTHONPATH"] = libraries + os.pathsep + str(HERE)
    os.environ.update(HF_HUB_OFFLINE="1", TRANSFORMERS_OFFLINE="1")
    if engine == "comfyui":
        Path("/opt/ComfyUI").symlink_to(local / "ComfyUI", target_is_directory=True)
        folder = local / "ComfyUI/models/checkpoints"
    else:
        folder = Path("/opt/model")
    folder.mkdir(parents=True, exist_ok=True)
    for name, (digest, _) in files.items():
        (folder / name).symlink_to(root / digest / name)


def report_cpu():
    """One operation per CPU Pod. Only an authenticated status read is exposed."""
    token = os.environ.pop("RM_CPU_TOKEN")
    if not HEX.fullmatch(token):
        raise ValueError("invalid status key")
    result = {"state": "preparing"}

    class Handler(http.server.BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def do_GET(self):
            if self.path != "/status" or not hmac.compare_digest(
                    self.headers.get("Authorization", ""), "Bearer " + token):
                return self.send_error(403)
            body = json.dumps(result).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

    with http.server.HTTPServer(("0.0.0.0", 8000), Handler) as server:
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            data = stage_cpu(volume_root(), os.environ["RM_ENGINE"], os.environ.get("RM_ARCHIVE", ""))
            result = {"state": "verified", "result": data}
        except Exception:
            result = {"state": "failed"}
        threading.Event().wait(900)
        server.shutdown()


if __name__ == "__main__":
    if "RM_CPU_TOKEN" in os.environ:
        report_cpu()
    else:
        activate()
        import uvicorn
        from relaymux_worker import create_app
        uvicorn.run(create_app(), host="0.0.0.0", port=8000, access_log=False)
