FROM python:3.11-slim-bookworm AS base
RUN apt-get update && apt-get install -y --no-install-recommends git libgl1 libglib2.0-0 libgomp1 ffmpeg && rm -rf /var/lib/apt/lists/*
WORKDIR /opt/worker
ENV PYTHONPATH=/opt/worker PYTHONUNBUFFERED=1 PORT=8000 PORT_HEALTH=8000
COPY runtime_boot.py relaymux_worker.py ./
CMD ["python", "/opt/worker/relaymux_worker.py"]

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
