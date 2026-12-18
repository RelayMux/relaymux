"""Fixed ASGI entrypoint. The image and the JSON plan come from the signed-off build."""
import os

import modal

settings = {key: os.environ[key] for key in ("RELAYMUX_APP_NAME", "RM_IMAGE", "RM_PLAN")}
app = modal.App(settings["RELAYMUX_APP_NAME"], secrets=[modal.Secret.from_dict(settings)])
image = modal.Image.from_registry(settings["RM_IMAGE"]).entrypoint([])


@app.function(image=image, gpu="L4", timeout=300, max_containers=1, scaledown_window=180)
@modal.concurrent(max_inputs=8)
@modal.asgi_app(requires_proxy_auth=True)
def web():
    from relaymux_worker import create_app
    return create_app()
