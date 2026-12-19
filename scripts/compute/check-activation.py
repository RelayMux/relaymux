"""Exercise an already-built local prepared image, with networking disabled."""
import argparse
from pathlib import Path
import re
import subprocess

# Container-only fixtures. The model files are tiny, the mount and archive are real.
CHECK = r"""
from pathlib import Path
import hashlib
import os
import sys
import tarfile
import tempfile
from unittest.mock import patch
import prepared as p
from activation import activate_runtime

engine, target, layout = sys.argv[1:]
root = p.volume_root()
files = {}
for name in p.FILES[engine]:
    data = name.encode()
    sha = hashlib.sha256(data).hexdigest()
    (root / sha).mkdir()
    (root / sha / name).write_bytes(data)
    files[name] = [sha, len(data)]
p.FILES[engine] = files
os.environ.update(RM_ENGINE=engine, RM_MANIFEST=p.manifest(engine))
local = p.BAKED if layout == "image" else Path(tempfile.mkdtemp())
(local / "libraries").mkdir(parents=True)
(local / "libraries/local_fixture.py").write_text("loaded=True")
if engine == "comfyui":
    (local / "ComfyUI").mkdir()
    (local / "ComfyUI/main.py").touch()
if layout == "image":
    os.environ["RM_IMAGE_RUNTIME"] = p.image_digest(engine, local)
else:
    path = root / "sample.tar"
    with tarfile.open(path, "w") as archive:
        for entry in local.iterdir():
            archive.add(entry, arcname=entry.name)
    os.environ["RM_ARCHIVE"] = p.checksum(path)
    path.rename(p.archive_file(root, os.environ["RM_ARCHIVE"]))
with patch.object(p, "fetch", side_effect=AssertionError("external fetch")) as fetch:
    name = next(iter(files))
    path = root / files[name][0] / name
    path.unlink()
    for defect in ("missing", "symlink", "corrupt"):
        if defect == "symlink":
            path.symlink_to("/etc/hosts")
        if defect == "corrupt":
            path.unlink()
            path.write_bytes(bytes(len(name)))
        try:
            activate_runtime(root)
            raise AssertionError("invalid model accepted")
        except ValueError:
            pass
    path.write_bytes(name.encode())
    activate_runtime(root)
    import local_fixture
    assert local_fixture.loaded and os.environ["HF_HUB_OFFLINE"] == "1"
    folder = Path("/opt/ComfyUI/models/checkpoints" if engine == "comfyui" else "/opt/model")
    for name in files:
        assert (folder / name).read_bytes() == name.encode()
    fetch.assert_not_called()
    print(target, engine, layout, len(files), "verified offline")
"""


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--image", default="relaymux-m925-offline:prepared")
    image = parser.parse_args().image
    if not re.fullmatch(r"[a-z0-9][a-z0-9_.:/@-]+", image):
        parser.error("expected local image name")
    for target in ("modal", "serverless", "pod"):
        root = "/rm-volume" if target == "modal" else "/runpod-volume"
        for engine in ("vllm", "comfyui"):
            for layout in (("archive",) if target == "modal" and engine == "vllm" else ("archive", "image")):
                subprocess.run(["docker", "run", "--pull=never", "--network=none", "--rm", "-i",
                                "--tmpfs", root, "-e", "RM_CACHE_ROOT=" + root, "--entrypoint", "python",
                                image, "-B", "-", engine, target, layout], input=CHECK.encode(), check=True,
                               cwd=Path(__file__).resolve().parents[2], timeout=45)


if __name__ == "__main__":
    main()
