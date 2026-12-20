"""Offline GPU startup shared by the standalone worker and the Modal adapter bundle."""


def activate_runtime(root, trace=None):
    import os
    import sys
    import tempfile
    import time
    import json
    import shutil
    from contextlib import ExitStack
    from pathlib import Path

    os.environ.update(HF_HUB_OFFLINE="1", TRANSFORMERS_OFFLINE="1", HF_DATASETS_OFFLINE="1", PIP_NO_INDEX="1",
                      HF_HUB_DISABLE_TELEMETRY="1", VLLM_NO_USAGE_STATS="1", DO_NOT_TRACK="1")
    import prepared
    from prepared import FILES, HERE, manifest, populate, unpack, BAKED, image_digest
    start = time.monotonic()

    engine = os.environ["RM_ENGINE"]
    portable = engine in getattr(prepared, "PORTABLE", {})
    if os.environ.get("RM_MANIFEST") != manifest(engine):
        raise ValueError("unverified recipe")
    files = FILES[engine]
    if root.is_symlink() or not root.is_dir():
        raise ValueError("invalid volume")
    with ExitStack() as rollback:
        staged = None
        if (engine == "comfyui" and root == Path("/runpod-volume")) or portable:
            # Use the container filesystem for checkpoint loads and mmap.
            staged = Path(tempfile.mkdtemp(prefix="weights-", dir="/tmp"))
            rollback.callback(shutil.rmtree, staged)
            populate(root, files, engine, verify_only=True, stage=staged)
        else:
            populate(root, files, engine, verify_only=True)
        verified = time.monotonic()
        image = os.environ.get("RM_IMAGE_RUNTIME")
        archive = os.environ.get("RM_ARCHIVE")
        if bool(image) == bool(archive) or portable and not image:
            raise ValueError("choose exactly one runtime digest")
        if image:
            if image_digest(engine, BAKED) != image:
                raise ValueError("untrusted runtime image")
            local = BAKED
        else:
            local = Path(tempfile.mkdtemp(prefix="worker-"))
            unpack(root, archive, local, **({"trace": trace} if trace else {}))
        stats = dict(layout="image" if image else "archive", verification_ms=round((verified-start)*1000),
                     runtime_ms=round((time.monotonic()-verified)*1000), weight_bytes=sum(x[1] for x in files.values()),
                     local_weights=staged is not None)
        libraries = str(local / "libraries")
        sys.path.insert(0, libraries)
        os.environ["PYTHONPATH"] = libraries + os.pathsep + str(HERE)
        if portable:
            os.environ["RM_LOCAL_WEIGHTS"] = str(staged)
        elif engine == "comfyui":
            Path("/opt/ComfyUI").symlink_to(local / "ComfyUI", target_is_directory=True)
            folder = local / "ComfyUI/models/checkpoints"
        else:
            folder = Path("/opt/model")
        # A snapshot can resume on a host with a different backing volume path.
        alias = Path("/rm-volume")
        source = alias if alias.is_symlink() and alias.resolve(strict=True) == root else root
        if not portable:
            folder.mkdir(parents=True, exist_ok=True)
            for name, (digest, _) in files.items():
                (folder / name).symlink_to(staged / name if staged is not None else source / digest / name)
        rollback.pop_all()
    os.environ["RM_ACTIVATED"] = manifest(engine)
    if trace:
        trace("activated", start, **stats)
    else:
        print(json.dumps(dict(stage="activated", **stats)))
