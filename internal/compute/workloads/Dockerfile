FROM python:3.11-slim-bookworm@sha256:ef56ae98435cc40d8a27020b0b32a9941515acd5840f0fba34858bb34dd362d1 AS worker
WORKDIR /opt/worker
ENV PYTHONPATH=/opt/worker PYTHONUNBUFFERED=1 PORT=8000 PORT_HEALTH=8000
COPY runtime_boot.py relaymux_worker.py ./
CMD ["python", "/opt/worker/relaymux_worker.py"]

# This target only ships the worker and the reviewed recipes. One image serves
# CPU preparation and both offline GPU runtimes. It contains no model weights.
FROM worker AS prepared
COPY prepared.py activation.py comfyui.lock vllm.lock ./
CMD ["python", "/opt/worker/prepared.py"]

FROM worker AS base
RUN apt-get update && apt-get install -y --no-install-recommends git libgl1 libglib2.0-0 libgomp1 ffmpeg && rm -rf /var/lib/apt/lists/*

FROM base AS comfyui
ENV RM_ENGINE=comfyui
RUN git clone --depth=1 --branch v0.3.65 https://github.com/Comfy-Org/ComfyUI.git /opt/ComfyUI && \
    pip install --no-cache-dir torch==2.8.0 torchvision==0.23.0 torchaudio==2.8.0 \
    fastapi==0.116.1 uvicorn==0.35.0 httpx==0.28.1 huggingface-hub==0.34.4 \
    -r /opt/ComfyUI/requirements.txt && pip check

FROM base AS vllm
ENV RM_ENGINE=vllm
RUN pip install --no-cache-dir vllm==0.10.2 torch==2.8.0 fastapi==0.116.1 uvicorn==0.35.0 \
    httpx==0.28.1 huggingface-hub==0.34.4 && pip check
