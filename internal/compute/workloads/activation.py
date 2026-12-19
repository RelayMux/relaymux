"""Offline GPU startup shared by the standalone worker and the Modal adapter bundle."""


def activate_runtime(root, trace=None):
    import os
    import sys
    import tempfile
    import time
    import json
    from pathlib import Path

    os.environ.update(HF_HUB_OFFLINE="1", TRANSFORMERS_OFFLINE="1", HF_DATASETS_OFFLINE="1",
                      HF_HUB_DISABLE_TELEMETRY="1", VLLM_NO_USAGE_STATS="1", DO_NOT_TRACK="1")
    from prepared import FILES, HERE, manifest, populate, unpack, BAKED, image_digest
    start = time.monotonic()

    engine = os.environ["RM_ENGINE"]
    if os.environ.get("RM_MANIFEST") != manifest(engine):
        raise ValueError("unverified recipe")
    files = FILES[engine]
    if root.is_symlink() or not root.is_dir():
        raise ValueError("invalid volume")
    populate(root, files, engine, verify_only=True)
    verified = time.monotonic()
    if image := os.environ.get("RM_IMAGE_RUNTIME"):
        if os.environ.get("RM_ARCHIVE") or image_digest(engine, BAKED) != image:
            raise ValueError("untrusted runtime image")
        local = BAKED
    else:
        local = Path(tempfile.mkdtemp(prefix="worker-"))
        unpack(root, os.environ["RM_ARCHIVE"], local, **({"trace": trace} if trace else {}))
    stats = dict(layout="image" if image else "archive", verification_ms=round((verified-start)*1000),
                 runtime_ms=round((time.monotonic()-verified)*1000), weight_bytes=sum(x[1] for x in files.values()))
    libraries = str(local / "libraries")
    sys.path.insert(0, libraries)
    os.environ["PYTHONPATH"] = libraries + os.pathsep + str(HERE)
    if engine == "comfyui":
        Path("/opt/ComfyUI").symlink_to(local / "ComfyUI", target_is_directory=True)
        folder = local / "ComfyUI/models/checkpoints"
    else:
        folder = Path("/opt/model")
    folder.mkdir(parents=True, exist_ok=True)
    # A snapshot can resume on a host with a different backing volume path.
    alias = Path("/rm-volume")
    source = alias if alias.is_symlink() and alias.resolve(strict=True) == root else root
    for name, (digest, _) in files.items():
        (folder / name).symlink_to(source / digest / name)
    os.environ["RM_ACTIVATED"] = manifest(engine)
    if trace:
        trace("activated", start, **stats)
    else:
        print(json.dumps(dict(stage="activated", **stats)))
