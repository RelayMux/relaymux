# ---------------------------------------------------------------------------
# Tier-1 CPU FastAPI Gateway (web_app, zero GPU wake on /health & polling)
# ---------------------------------------------------------------------------


def _format_job_response(rec: Dict[str, Any]) -> Dict[str, Any]:
    out = dict(rec)
    out.setdefault("object", "audio.speech")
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
    from fastapi import Body, FastAPI, Header, HTTPException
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
            "endpoints": ["/v1/audio/speech"],
            "features": {
                "speech_synthesis": True,
                "voice_cloning": True,
                "direct_emo_audio_transfer": True,
                "emo_vector_8d": True,
                "hard_duration_factor": True,
                "closed_loop_target_duration_ms": True,
                "explicit_pinyin_control": True,
                "audio_formats": sorted(AUDIO_FORMAT_MIME.keys()),
                "languages": sorted(VALID_LANGUAGES),
                "sample_rate": NATIVE_SAMPLE_RATE,
                "max_input_chars": MAX_INPUT_CHARS,
                "max_reference_audio_bytes": MAX_REFERENCE_AUDIO_BYTES,
                "tunable_parameters": [
                    "language", "duration_factor", "target_duration_ms",
                    "slot_lock_min_factor", "slot_lock_max_factor", "slot_lock_tolerance_ms",
                    "speed", "emo_audio", "emo_vector", "emo_alpha", "emo_text",
                    "pause_ms", "max_chunk_chars", "disable_chunking",
                    "normalize_loudness", "target_lufs",
                    "temperature", "top_p", "top_k", "repetition_penalty",
                    "num_beams", "interval_silence", "max_mel_tokens",
                    "max_text_tokens_per_segment", "use_random", "seed",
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
                    "owned_by": "indexteam",
                    **build_compliance_metadata(),
                    "capabilities": {
                        "speech": {
                            "sample_rate": NATIVE_SAMPLE_RATE,
                            "audio_formats": sorted(AUDIO_FORMAT_MIME.keys()),
                            "languages": sorted(VALID_LANGUAGES),
                            "supports_voice_cloning": True,
                            "supports_emo_audio": True,
                            "supports_duration_factor": True,
                            "supports_target_duration_ms": True,
                            "max_input_chars": MAX_INPUT_CHARS,
                            "max_reference_audio_bytes": MAX_REFERENCE_AUDIO_BYTES,
                        }
                    },
                }
            ],
        }

    @api.post("/v1/audio/speech")
    async def create_speech(
        body: Dict[str, Any] = Body(...),
        authorization: Optional[str] = Header(default=None),
    ):
        try:
            spec = normalize_speech_spec(body)
            ref_bytes, ref_ext, emo_bytes, emo_ext = decode_reference_and_emo_audio(body)
        except ValueError as exc:
            raise HTTPException(status_code=400, detail=str(exc)) from exc

        job_id = f"idx_{secrets.token_hex(12)}"
        created_at = int(time.time())
        initial_rec: Dict[str, Any] = {
            "id": job_id,
            "object": "audio.speech",
            "model": PUBLIC_MODEL_ID,
            "status": "queued",
            "progress": 0,
            "created_at": created_at,
            "audio_format": spec["audio_format"],
            "mime_type": AUDIO_FORMAT_MIME[spec["audio_format"]],
            "duration_seconds": 0.0,
            "duration_ms": 0,
            "audio_url": None,
            "metadata": {
                **build_compliance_metadata(),
                "mode": spec["mode"],
                "chunks": len(spec["chunks"]),
            },
            "usage": None,
            "error": None,
        }
        jobs_dict[job_id] = initial_rec
        IndexTTS25Worker().synthesize_speech_job.spawn(
            job_id, spec, ref_bytes, ref_ext, emo_bytes, emo_ext
        )
        return JSONResponse(status_code=202, content=_format_job_response(initial_rec))

    @api.get("/v1/audio/speech/{job_id}")
    async def get_speech(job_id: str, authorization: Optional[str] = Header(default=None)):
        clean_id = validate_job_id(job_id)
        rec = jobs_dict.get(clean_id)
        if not isinstance(rec, dict):
            raise HTTPException(status_code=404, detail="Speech job not found")
        return _format_job_response(rec)

    @api.get("/v1/audio/speech/{job_id}/content")
    async def get_speech_content(job_id: str, authorization: Optional[str] = Header(default=None)):
        clean_id = validate_job_id(job_id)
        rec = jobs_dict.get(clean_id)
        if not isinstance(rec, dict) or rec.get("status") != "completed":
            raise HTTPException(status_code=404, detail="Speech content not ready or not found")

        weights_vol.reload()
        audio_fmt = normalize_audio_format(rec.get("audio_format") or "mp3")
        out_root = Path(OUTPUTS_DIR).resolve()
        audio_path = (out_root / f"{clean_id}.{audio_fmt}").resolve()
        if not audio_path.is_relative_to(out_root) or not audio_path.is_file():
            raise HTTPException(status_code=404, detail="Speech output file missing")
        return FileResponse(
            path=str(audio_path),
            media_type=AUDIO_FORMAT_MIME[audio_fmt],
            filename=f"{clean_id}.{audio_fmt}",
            headers={
                "X-Model-Name": UPSTREAM_MODEL_NAME,
                "X-AI-Generated": "true",
            },
        )

    def _cancel_job(job_id: str) -> Dict[str, Any]:
        clean_id = validate_job_id(job_id)
        rec = jobs_dict.get(clean_id)
        if not isinstance(rec, dict):
            raise HTTPException(status_code=404, detail="Speech job not found")
        if rec.get("status") == "queued":
            rec["status"] = "cancelled"
            rec["completed_at"] = int(time.time())
            jobs_dict[clean_id] = rec
        return _format_job_response(rec)

    @api.post("/v1/audio/speech/{job_id}/cancel")
    async def cancel_speech_post(job_id: str, authorization: Optional[str] = Header(default=None)):
        return _cancel_job(job_id)

    @api.delete("/v1/audio/speech/{job_id}")
    async def cancel_speech_delete(job_id: str, authorization: Optional[str] = Header(default=None)):
        return _cancel_job(job_id)

    return api
