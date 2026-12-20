"""CPU-only cache preparation and offline GPU activation. No provider SDK here."""
from concurrent.futures import ThreadPoolExecutor
import hashlib
import hmac
import http.server
import json
import os
from pathlib import Path, PurePosixPath
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import threading
import time
import urllib.parse
import urllib.request

HERE = Path(__file__).resolve().parent
# The adapter and the pinned worker image can be upgraded independently.
EXECUTION_TRACE_VERSION = 2
SOURCES = {
    "comfyui": ("stabilityai/sdxl-turbo", "71153311d3dbb46851df1931d3ca6e939de83304"),
    "vllm": ("Qwen/Qwen2.5-0.5B-Instruct", "7ae557604adf67be50417f59c2c2f167def9a775"),
}
COMFY_REV = "51696e3fdcdfad657cb15854345fbcbbe70eef8d"
FILES = json.loads((HERE / "files.json").read_bytes())
PORTABLE = json.loads((HERE / "portable_catalog.json").read_bytes())["models"]


def load_portable_files(path):
    from runners.base import weight_path
    sets = json.loads(path.read_bytes())
    if not isinstance(sets, dict) or not sets or not sets.keys() <= PORTABLE.keys():
        raise ValueError("invalid portable file catalog")
    for engine, files in sets.items():
        model = PORTABLE[engine]
        if not isinstance(files, dict) or not 0 < len(files) <= 256:
            raise ValueError("invalid portable file catalog")
        if model.get("file_count", len(files)) != len(files):
            raise ValueError("incomplete portable file catalog")
        entries = {}
        total = 0
        for name, row in files.items():
            if (not weight_path(name) or not isinstance(row, dict) or set(row) != {"sha256", "size"}
                    or not isinstance(row["sha256"], str) or not HEX.fullmatch(row["sha256"])
                    or type(row["size"]) is not int or not 0 < row["size"] <= (200 << 30) - total):
                raise ValueError("invalid portable file pin")
            entries[name] = row["sha256"], row["size"]
            total += row["size"]
        if (any(entries.get(name, (None,))[0] != value for name, value in model.get("pins", {}).items())
                or not set(model.get("required", ())) <= entries.keys()):
            raise ValueError("missing required portable weights")
        names = {name.lower() for name in entries}
        if len(names) != len(entries) or any(str(parent) in names for name in names for parent in PurePosixPath(name).parents):
            raise ValueError("conflicting portable file paths")
        FILES[engine] = entries


def manifest(engine):
    if engine in PORTABLE:
        files = {name: {"sha256": digest, "size": size} for name, (digest, size) in FILES[engine].items()}
        recipe = [engine, PORTABLE[engine].get("commit", ""), files]
        return hashlib.sha256(json.dumps(recipe, sort_keys=True, separators=(",", ":")).encode()).hexdigest()
    lock = (HERE / (engine + ".lock")).read_text(encoding="utf8").encode()
    recipe = [FILES[engine], hashlib.sha256(lock).hexdigest(), COMFY_REV if engine == "comfyui" else ""]
    return hashlib.sha256(json.dumps(recipe, sort_keys=True, separators=(",", ":")).encode()).hexdigest()


HEX = re.compile("[a-f0-9]{64}")
MAX_ARCHIVE = 20 << 30
if (HERE / "portable_files.json").is_file():
    load_portable_files(HERE / "portable_files.json")


def weights(engine):
    return {k: v[0] for k, v in FILES[engine].items() if engine in PORTABLE or k.endswith(".safetensors")}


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


def copy_verified_weight(source, target, digest, size):
    # The local file must contain exactly the bytes checked during this read.
    h = hashlib.sha256()
    with source.open("rb") as src:
        dst = target.open("xb")
        try:
            with dst:
                remaining = size
                while remaining:
                    data = src.read(min(8 << 20, remaining))
                    if not data:
                        raise ValueError("short weight")
                    h.update(data)
                    dst.write(data)
                    remaining -= len(data)
                if src.read(1) or h.hexdigest() != digest:
                    raise ValueError("missing or corrupt weight")
        except BaseException:
            target.unlink()
            raise


def populate(root, files, engine, *, verify_only=False, check_digest=True, stage=None):
    if not verify_only and not check_digest:
        raise ValueError("cannot skip digest on download")
    if stage is not None and (not verify_only or not check_digest):
        raise ValueError("weight staging requires offline digest verification")
    portable = engine in PORTABLE
    if portable and not verify_only:
        raise ValueError("portable weights must be pre-distributed offline")
    repo, revision = SOURCES.get(engine, (None, None))
    downloaded = 0
    for name, (digest, size) in files.items():
        if portable:
            from runners.base import weight_path
            valid = weight_path(name)
        else:
            valid = re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.-]{0,120}", name)
        if not HEX.fullmatch(digest) or not valid:
            raise ValueError("bad manifest")
        dest = root / digest / name
        if dest.is_symlink() or dest.parent.is_symlink() or (portable and any(
                p.is_symlink() for p in dest.parents if p.is_relative_to(root))):
            raise ValueError("unexpected link")
        if not verify_only and not dest.exists():
            dest.parent.mkdir(parents=True, exist_ok=True)
            with dest.open("xb") as out:
                fetch(name, f"https://huggingface.co/{repo}/resolve/{revision}/{name}", out, size)
            downloaded += size
        if not dest.is_file() or dest.stat().st_size != size:
            raise ValueError("missing or corrupt weight")
        if stage is not None:
            (stage / name).parent.mkdir(parents=True, exist_ok=True)
            copy_verified_weight(dest, stage / name, digest, size)
        elif check_digest and checksum(dest) != digest:
            raise ValueError("missing or corrupt weight")
    return downloaded


def install_runtime(engine, stage):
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
        src.unlink()


def build_runtime(engine, stage):
    install_runtime(engine, stage)
    with tarfile.open(stage / "runtime.tar", "w") as archive:
        for name in ("libraries", "ComfyUI"):
            if (stage / name).exists():
                archive.add(stage / name, arcname=name)
    return stage / "runtime.tar"


def volume_root():
    root = Path(os.environ["RM_CACHE_ROOT"])
    if str(root) not in ("/rm-volume", "/runpod-volume") or not root.is_dir() or root.is_symlink() or not os.path.ismount(root):
        raise ValueError("prepared volume is not mounted")
    return root


def archive_file(root, digest):
    if not HEX.fullmatch(digest):
        raise ValueError("bad archive digest")
    path = root / (digest + ".tar")
    if path.is_symlink():
        raise ValueError("unexpected archive link")
    return path


BAKED = Path("/opt/runtime")


def image_digest(engine, directory):
    # Image layers are immutable. Hash the installed files too, before imports
    # can create bytecode caches or the model paths are linked.
    h = hashlib.sha256(manifest(engine).encode())
    if (directory.is_symlink() or not (directory / "libraries").is_dir()
            or (engine == "comfyui" and not (directory / "ComfyUI/main.py").is_file())):
        raise ValueError("wrong runtime image")
    files = []
    for path in sorted(directory.rglob("*")):
        if path.is_symlink() and not path.resolve(strict=True).is_relative_to(directory):
            raise ValueError("external runtime link")
        if path.is_file():
            files.append(path)
    # map preserves input order. Bound queued futures as well as open files on Python 3.11.
    with ThreadPoolExecutor(max_workers=4) as pool:
        for offset in range(0, len(files), 256):
            batch = files[offset:offset + 256]
            for path, digest in zip(batch, pool.map(checksum, batch), strict=True):
                h.update(path.relative_to(directory).as_posix().encode() + bytes(1))
                h.update(bytes.fromhex(digest))
    return h.hexdigest()


def stage_cpu(root, engine, digest, baked=False):
    files = FILES[engine]
    portable = engine in PORTABLE
    if portable and not baked:
        raise ValueError("portable workloads require a pinned baked runtime")
    downloaded = populate(root, files, engine, verify_only=portable or bool(digest))
    data = {"manifest": manifest(engine), "engine": engine, "downloaded": downloaded,
            "weights": weights(engine),
            "weight_bytes": sum(v[1] for v in files.values())}
    if baked:
        if portable:
            commit = PORTABLE[engine].get("commit", "")
            revisions = json.loads((BAKED / "revisions.json").read_bytes())
            if revisions.get(engine) != commit:
                raise ValueError("portable runtime revision mismatch")
        actual = image_digest(engine, BAKED)
        if digest and digest != actual:
            raise ValueError("runtime image changed")
        return dict(data, image_runtime=actual)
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
    return dict(data, archive=digest)


def unpack(root, digest, local, *, trace=None):
    # Copy first to close the hash/extract race on a shared writable filesystem.
    started = time.monotonic()
    with archive_file(root, digest).open("rb") as src, tempfile.TemporaryFile() as verified:
        h = hashlib.sha256()
        while chunk := src.read(8 << 20):
            if verified.tell() + len(chunk) > MAX_ARCHIVE:
                raise ValueError("runtime too large")
            h.update(chunk)
            verified.write(chunk)
        if h.hexdigest() != digest:
            raise ValueError("untrusted runtime")
        if trace:
            trace("archive_verified", started)
        started = time.monotonic()
        verified.seek(0)
        with tarfile.open(fileobj=verified, mode="r:") as archive:
            archive.extractall(local, filter="data")
        if trace:
            trace("archive_unpacked", started)


def activate():
    from activation import activate_runtime
    from readiness import trace
    activate_runtime(volume_root(), trace=trace)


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
            baked = os.environ.get("RM_LAYOUT") == "image"
            data = stage_cpu(volume_root(), os.environ["RM_ENGINE"],
                             os.environ.get("RM_IMAGE_RUNTIME" if baked else "RM_ARCHIVE", ""), baked)
            result = {"state": "verified", "result": data}
        except Exception:
            result = {"state": "failed"}
        threading.Event().wait(900)
        server.shutdown()


if __name__ == "__main__":
    if "RM_CPU_TOKEN" in os.environ:
        report_cpu()
    else:
        from readiness import start_health
        start_health()
        activate()
        import uvicorn
        from relaymux_worker import create_app
        uvicorn.run(create_app(), host="0.0.0.0", port=8000, access_log=False)
