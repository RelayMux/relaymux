FROM python:3.11-slim-bookworm@sha256:ef56ae98435cc40d8a27020b0b32a9941515acd5840f0fba34858bb34dd362d1 AS worker
WORKDIR /opt/worker
ENV PYTHONPATH=/opt/worker PYTHONUNBUFFERED=1 PORT=8000 PORT_HEALTH=8000

# This target only ships the worker and the reviewed recipes. One image serves
# CPU preparation and both offline GPU runtimes. It contains no model weights.
FROM worker AS prepared
COPY delivery.py runtime_boot.py relaymux_worker.py readiness.py files.json sdxl.json prepared.py activation.py comfyui.lock vllm.lock ./
CMD ["python", "/opt/worker/prepared.py"]

# Build dependencies from the same hash-locked wheels as CPU preparation.
# Keep the large dependency layer independent of the protocol/adapter code.
FROM worker AS recipe
COPY prepared.py files.json comfyui.lock vllm.lock ./
FROM recipe AS build-comfyui
RUN python -B -c "from prepared import *; BAKED.mkdir(); install_runtime('comfyui', BAKED)"
FROM recipe AS build-vllm
RUN python -B -c "from prepared import *; BAKED.mkdir(); install_runtime('vllm', BAKED)"

FROM prepared AS comfyui
COPY --from=build-comfyui /opt/runtime /opt/runtime
ENV RM_ENGINE=comfyui PYTHONDONTWRITEBYTECODE=1

FROM prepared AS vllm
COPY --from=build-vllm /opt/runtime /opt/runtime
ENV RM_ENGINE=vllm PYTHONDONTWRITEBYTECODE=1
