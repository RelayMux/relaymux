"""Offline GPU startup shared by the standalone worker and the Modal adapter bundle."""


def activate_runtime(root):
    import os
    import sys
    import tempfile
    from pathlib import Path

    from prepared import FILES, HERE, populate, unpack

    engine = os.environ["RM_ENGINE"]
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
