"""Fixed ASGI entrypoint. The image and the JSON plan come from the signed-off build."""
import os

import modal

settings = {key: os.environ[key] for key in ("RELAYMUX_APP_NAME", "RM_IMAGE", "RM_PLAN")}
app = modal.App(settings["RELAYMUX_APP_NAME"], secrets=[modal.Secret.from_dict(settings)])
# Resolve the reference only at image pull time. Never attach registry credentials to the function.
pull_name = os.environ.get("RM_PULL_SECRET")
pull = modal.Secret.from_name(pull_name, required_keys=["REGISTRY_USERNAME", "REGISTRY_PASSWORD"]) if pull_name else None
image = modal.Image.from_registry(settings["RM_IMAGE"], secret=pull).entrypoint([])


@app.function(image=image, gpu="L4", timeout=300, max_containers=1, scaledown_window=180)
@modal.concurrent(max_inputs=8)
@modal.asgi_app(requires_proxy_auth=True)
def web():
    from relaymux_worker import create_app
    return create_app()
