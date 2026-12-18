"""Fixed ASGI entrypoint. The image and the JSON plan come from the signed-off build."""
import os

import modal

settings = {key: os.environ[key] for key in ("RELAYMUX_APP_NAME", "RM_IMAGE", "RM_PLAN")}
mounts = {}
if volume := os.environ.get("RM_VOLUME"):
    mounts["/rm-volume"] = modal.Volume.from_name(volume, create_if_missing=False).read_only()
    # The container re-imports this module to hydrate the same read-only volume dependency.
    settings.update(RM_VOLUME=volume, RM_CACHE_ROOT="/rm-volume", RM_ENGINE=os.environ["RM_ENGINE"],
                    RM_ARCHIVE=os.environ["RM_ARCHIVE"])
app = modal.App(settings["RELAYMUX_APP_NAME"], secrets=[modal.Secret.from_dict(settings)])
# Resolve the reference only at image pull time. Never attach registry credentials to the function.
pull_name = os.environ.get("RM_PULL_SECRET")
pull = modal.Secret.from_name(pull_name, required_keys=["REGISTRY_USERNAME", "REGISTRY_PASSWORD"]) if pull_name else None
image = modal.Image.from_registry(settings["RM_IMAGE"], secret=pull).entrypoint([])


@app.function(image=image, volumes=mounts, gpu="L4", timeout=300, startup_timeout=600, max_containers=1, scaledown_window=180)
@modal.concurrent(max_inputs=8)
@modal.asgi_app(requires_proxy_auth=True)
def web():
    if os.environ.get("RM_ARCHIVE"):
        from prepared import activate
        activate()
    from relaymux_worker import create_app
    return create_app()
