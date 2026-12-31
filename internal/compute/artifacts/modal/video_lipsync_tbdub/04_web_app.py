# ---------------------------------------------------------------------------
# Tier-1 CPU FastAPI Gateway (web_app, zero GPU wake on /health, upload & poll)
# ---------------------------------------------------------------------------


def _format_lipsync_response(rec: Dict[str, Any]) -> Dict[str, Any]:
    out = dict(rec)
    out.setdefault("object", "video.dubbing")
    out.setdefault("action", "lipsync")
    out.setdefault("model", PUBLIC_MODEL_ID)
    return out


@app.function(
    image=cpu_image,
    cpu=1.0,
    memory=1024,
    volumes={WEIGHTS_ROOT: weights_vol},
    secrets=[auth_secret],
    scaledown_window=60,
    min_containers=0,
    timeout=120,
)
@modal.asgi_app(requires_proxy_auth=PROXY_AUTH)
def web_app():
    from fastapi import Body, FastAPI, Header, HTTPException, Request
    from fastapi.responses import FileResponse, JSONResponse

    api = FastAPI(title="Model Worker API")

    def validate_job_id(job_id: str) -> str:
        clean = str(job_id or "").strip()
        if not JOB_ID_RE.fullmatch(clean):
            raise HTTPException(status_code=400, detail="Invalid job_id")
        return clean

    @api.get("/health")
    async def health(authorization: Optional[str] = Header(default=None)):
        return {
            "ok": True,
            "status": "ok",
            "service": APP_NAME,
            "model": PUBLIC_MODEL_ID,
            **build_compliance_metadata(),
            "gpu_awakened": False,
            "gpu_spec": GPU_SPEC,
            "worker_cpu": WORKER_CPU,
            "worker_memory_mib": WORKER_MEMORY_MIB,
            "true_container_rate_usd_per_sec": compute_true_container_rate_usd_per_sec(),
            "gpu_snapshot_enabled": ENABLE_GPU_SNAPSHOT,
            "endpoints": ["/v1/videos/dubbing", "/v1/inputs"],
            "features": {
                "mask_free_dit_lipsync": True,
                "inference_modes": sorted(VALID_INFERENCE_MODES),
                "face_detector": "mediapipe_apache2",
                "shot_level_face_gate": True,
                "audio_48k_preservation": True,
                "one_way_inputs_upload": True,
                "max_input_upload_bytes": MAX_INPUT_UPLOAD_BYTES,
                "tunable_parameters": [
                    "inference_mode", "num_steps", "sigma_shift",
                    "ref_cfg_scale", "audio_cfg_scale",
                    "motion_from_latents", "student_first_clip_padding",
                    "per_chunk_audio", "cropped_input", "cpu_offload",
                    "seed", "output_crf",
                    "face_gate_enabled", "min_face_ratio", "max_yaw_deg",
                    "min_window_sec", "window_merge_gap_sec", "audio_preserve_mix",
                ],
            },
        }

    @api.get("/v1/models")
    async def list_models(authorization: Optional[str] = Header(default=None)):
        return {
            "object": "list",
            "data": [
                {
                    "id": PUBLIC_MODEL_ID,
                    "object": "model",
                    "owned_by": "relaymux",
                    **build_compliance_metadata(),
                }
            ],
        }

    @api.post("/v1/inputs")
    async def upload_input(
        request: Request,
        authorization: Optional[str] = Header(default=None),
        content_type: Optional[str] = Header(default=None),
        x_filename: Optional[str] = Header(default=None),
    ):
        mime = (content_type or "video/mp4").split(";", 1)[0].strip().lower()
        ext = ".mp4"
        if "quicktime" in mime or str(x_filename or "").lower().endswith(".mov"):
            ext = ".mov"
        elif "webm" in mime or str(x_filename or "").lower().endswith(".webm"):
            ext = ".webm"
        elif mime.startswith("audio/wav"):
            ext = ".wav"
        elif mime.startswith("audio/mpeg"):
            ext = ".mp3"

        uploads_dir = Path(INPUTS_DIR) / "uploads"
        uploads_dir.mkdir(parents=True, exist_ok=True)
        upload_id = f"in_{secrets.token_hex(12)}"
        tmp_path = uploads_dir / f"{upload_id}{ext}.tmp"
        final_path = uploads_dir / f"{upload_id}{ext}"

        total = 0
        try:
            with tmp_path.open("wb") as fh:
                async for chunk in request.stream():
                    if not chunk:
                        continue
                    total += len(chunk)
                    if total > MAX_INPUT_UPLOAD_BYTES:
                        raise HTTPException(status_code=413, detail="Uploaded media exceeds 200 MiB limit")
                    fh.write(chunk)
            if total == 0:
                raise HTTPException(status_code=400, detail="Empty upload body")
            os.replace(tmp_path, final_path)
        except Exception:
            tmp_path.unlink(missing_ok=True)
            raise

        weights_vol.commit()
        rel = final_path.resolve().relative_to(Path(WEIGHTS_ROOT).resolve()).as_posix()
        return JSONResponse(status_code=201, content={"uri": f"volume://{rel}", "size_bytes": total, "mime_type": mime})

    @api.post("/v1/videos/dubbing")
    async def create_lipsync_job(
        body: Dict[str, Any] = Body(...),
        authorization: Optional[str] = Header(default=None),
    ):
        try:
            spec = normalize_lipsync_spec(body)
        except ValueError as exc:
            raise HTTPException(status_code=400, detail=str(exc)) from exc

        job_id = f"lip_{secrets.token_hex(12)}"
        initial_rec: Dict[str, Any] = {
            "id": job_id,
            "object": "video.dubbing",
            "action": "lipsync",
            "model": PUBLIC_MODEL_ID,
            "status": "queued",
            "progress": 0,
            "created_at": int(time.time()),
            "metadata": {
                **build_compliance_metadata(),
                "action": "lipsync",
                "inference_mode": spec["inference_mode"],
                "num_steps": spec["num_steps"],
            },
            "usage": None,
            "error": None,
        }
        jobs_dict[job_id] = initial_rec
        TBDubLipSyncWorker().lipsync_video_job.spawn(job_id, spec)
        return JSONResponse(status_code=202, content=_format_lipsync_response(initial_rec))

    @api.get("/v1/videos/dubbing/{job_id}")
    async def get_lipsync_job(job_id: str, authorization: Optional[str] = Header(default=None)):
        clean_id = validate_job_id(job_id)
        rec = jobs_dict.get(clean_id)
        if not isinstance(rec, dict):
            raise HTTPException(status_code=404, detail="Lip-sync job not found")
        return _format_lipsync_response(rec)

    @api.get("/v1/videos/dubbing/{job_id}/content")
    async def get_lipsync_content(job_id: str, authorization: Optional[str] = Header(default=None)):
        clean_id = validate_job_id(job_id)
        rec = jobs_dict.get(clean_id)
        if not isinstance(rec, dict) or rec.get("status") != "completed":
            raise HTTPException(status_code=404, detail="Lip-synced video not ready or not found")
        weights_vol.reload()
        out_root = Path(OUTPUTS_DIR).resolve()
        mp4_path = (out_root / f"{clean_id}.mp4").resolve()
        if not mp4_path.is_relative_to(out_root) or not mp4_path.is_file():
            raise HTTPException(status_code=404, detail="Lip-synced video file missing")
        return FileResponse(path=str(mp4_path), media_type="video/mp4", filename=f"{clean_id}.mp4")

    def _cancel_job(job_id: str) -> Dict[str, Any]:
        clean_id = validate_job_id(job_id)
        rec = jobs_dict.get(clean_id)
        if not isinstance(rec, dict):
            raise HTTPException(status_code=404, detail="Lip-sync job not found")
        if rec.get("status") == "queued":
            rec["status"] = "cancelled"
            rec["completed_at"] = int(time.time())
            jobs_dict[clean_id] = rec
        return _format_lipsync_response(rec)

    @api.post("/v1/videos/dubbing/{job_id}/cancel")
    async def cancel_lipsync_post(job_id: str, authorization: Optional[str] = Header(default=None)):
        return _cancel_job(job_id)

    @api.delete("/v1/videos/dubbing/{job_id}")
    async def cancel_lipsync_delete(job_id: str, authorization: Optional[str] = Header(default=None)):
        return _cancel_job(job_id)

    return api
