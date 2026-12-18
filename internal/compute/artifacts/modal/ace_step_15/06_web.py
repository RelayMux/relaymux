# ---------------------------------------------------------------------------
# Tier-1 CPU FastAPI Gateway (web_app, zero GPU wake on /health & polling)
# ---------------------------------------------------------------------------


def _format_job_response(rec: Dict[str, Any]) -> Dict[str, Any]:
    job_id = str(rec["id"])
    status = str(rec.get("status") or "queued")
    out: Dict[str, Any] = {
        "id": job_id,
        "object": "audio.music",
        "model": PUBLIC_MODEL_ID,
        "status": status,
        "progress": int(rec.get("progress") or 0),
        "created_at": int(rec.get("created_at") or int(time.time())),
        "audio_format": str(rec.get("audio_format") or "mp3"),
        "mime_type": str(rec.get("mime_type") or AUDIO_FORMAT_MIME.get(str(rec.get("audio_format") or "mp3"), "audio/mpeg")),
        "duration_seconds": rec.get("duration_seconds"),
        "audio_url": (rec.get("audio_url") or f"/v1/audio/music/{job_id}/content") if status == "completed" else None,
        "usage": rec.get("usage"),
        "error": rec.get("error"),
    }
    if rec.get("storage_key"):
        out["storage_key"] = rec["storage_key"]
        out["storage_backend"] = rec.get("storage_backend") or "s3"
        out["size_bytes"] = rec.get("size_bytes") or 0
    if rec.get("completed_at") is not None:
        out["completed_at"] = int(rec["completed_at"])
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

    def verify_auth(authorization: Optional[str]) -> None:
        if PROXY_AUTH or os.environ.get("RELAYMUX_PROXY_AUTH", "false").lower() == "true":
            return
        expected = os.environ.get("RELAYMUX_MODAL_TOKEN", "").strip()
        if not expected:
            return
        token = ""
        if authorization:
            low = authorization.lower()
            if low.startswith("bearer "):
                token = authorization[7:].strip()
            elif low.startswith("key "):
                token = authorization[4:].strip()
        if not token or not hmac.compare_digest(token, expected):
            raise HTTPException(status_code=401, detail="Unauthorized")

    def validate_job_id(job_id: str) -> str:
        clean = str(job_id or "").strip()
        if not JOB_ID_RE.fullmatch(clean):
            raise HTTPException(status_code=400, detail="Invalid job_id")
        return clean

    @api.get("/health")
    async def health(authorization: Optional[str] = Header(default=None)):
        verify_auth(authorization)
        return {
            "ok": True,
            "status": "ok",
            "service": APP_NAME,
            "model": PUBLIC_MODEL_ID,
            "model_variant": DIT_CONFIG_PATH,
            "dit_params": DIT_PARAMS_LABEL,
            "gpu_awakened": False,
            "gpu_spec": GPU_SPEC,
            "worker_cpu": WORKER_CPU,
            "worker_memory_mib": WORKER_MEMORY_MIB,
            "true_container_rate_usd_per_sec": compute_true_container_rate_usd_per_sec(),
            "gpu_snapshot_enabled": ENABLE_GPU_SNAPSHOT,
            "features": {
                "music_generation": True,
                "lyrics_and_vocals": True,
                "instrumental": True,
                "expand_prompt": True,
                "reference_audio": True,
                "reference_modes": list(VALID_REFERENCE_MODES),
                "default_cover_strength": DEFAULT_COVER_STRENGTH,
                "default_cover_noise_strength": DEFAULT_COVER_NOISE_STRENGTH,
                "max_reference_audio_bytes": MAX_REF_AUDIO_BYTES,
                "one_way_inputs_upload": True,
                "max_input_upload_bytes": MAX_REF_AUDIO_BYTES,
                "audio_formats": ["mp3", "wav", "flac"],
                "duration_range": [MIN_DURATION_SEC, MAX_DURATION_SEC],
            },
        }

    @api.post("/v1/inputs")
    async def upload_input(
        request: Request,
        authorization: Optional[str] = Header(default=None),
        content_type: Optional[str] = Header(default=None),
        x_filename: Optional[str] = Header(default=None),
        content_length: Optional[str] = Header(default=None),
    ):
        import asyncio
        global _LAST_INPUT_SWEEP_TS

        verify_auth(authorization)
        if content_length:
            try:
                if int(content_length) > MAX_REF_AUDIO_BYTES:
                    raise HTTPException(
                        status_code=413,
                        detail=f"Input file exceeds max limit ({MAX_REF_AUDIO_BYTES} bytes)",
                    )
            except ValueError:
                pass

        mime = (content_type or "application/octet-stream").split(";", 1)[0].strip().lower() or "application/octet-stream"
        ext = _pick_upload_ext(mime, x_filename or "")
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
                    if total > MAX_REF_AUDIO_BYTES:
                        raise HTTPException(
                            status_code=413,
                            detail=f"Input file exceeds max limit ({MAX_REF_AUDIO_BYTES} bytes)",
                        )
                    fh.write(chunk)
            if total == 0:
                raise HTTPException(status_code=400, detail="Uploaded input body is empty")
            os.replace(tmp_path, final_path)
        except Exception:
            tmp_path.unlink(missing_ok=True)
            raise

        now_ts = time.time()
        if now_ts - _LAST_INPUT_SWEEP_TS >= INPUT_SWEEP_INTERVAL_SEC:
            _LAST_INPUT_SWEEP_TS = now_ts
            await asyncio.to_thread(sweep_expired_uploaded_inputs)
        await asyncio.to_thread(weights_vol.commit)

        rel = final_path.resolve().relative_to(Path(WEIGHTS_ROOT).resolve()).as_posix()
        return JSONResponse(
            status_code=201,
            content={
                "uri": f"volume://{rel}",
                "size_bytes": total,
                "mime_type": mime,
                "expires_in_sec": INPUT_UPLOAD_TTL_SEC,
            },
        )

    @api.get("/v1/models")
    async def list_models(authorization: Optional[str] = Header(default=None)):
        verify_auth(authorization)
        return {
            "object": "list",
            "data": [{"id": PUBLIC_MODEL_ID, "object": "model", "owned_by": "ace-music"}],
        }

    @api.post("/v1/audio/music")
    async def create_music(
        body: Dict[str, Any] = Body(...),
        authorization: Optional[str] = Header(default=None),
    ):
        import asyncio

        verify_auth(authorization)
        try:
            spec = normalize_music_spec(body)
        except ValueError as exc:
            raise HTTPException(status_code=400, detail=str(exc)) from exc

        job_id = f"ace_{secrets.token_hex(12)}"
        staged_created = False
        if spec.get("reference_audio"):
            try:
                raw_ref_str = str(spec["reference_audio"])
                if raw_ref_str.startswith("volume://"):
                    await asyncio.to_thread(weights_vol.reload)
                staged_ref = await asyncio.to_thread(
                    stage_reference_audio,
                    raw_ref_str,
                    job_id,
                )
                spec["reference_audio"] = staged_ref
                if not staged_ref.startswith("volume://"):
                    await asyncio.to_thread(weights_vol.commit)
                    staged_created = True
            except (ValueError, urllib.error.URLError, TimeoutError, OSError) as exc:
                cleanup_staged_reference(job_id)
                raise HTTPException(status_code=400, detail=_sanitize_error_message(str(exc))) from exc

        created_at = int(time.time())
        initial_rec: Dict[str, Any] = {
            "id": job_id,
            "object": "audio.music",
            "model": PUBLIC_MODEL_ID,
            "status": "queued",
            "progress": 0,
            "created_at": created_at,
            "audio_format": spec["audio_format"],
            "mime_type": AUDIO_FORMAT_MIME[spec["audio_format"]],
            "duration_seconds": spec["duration"],
            "audio_url": None,
            "uploaded_input_uri": str(spec["reference_audio"])
            if str(spec.get("reference_audio") or "").startswith("volume://")
            else None,
            "usage": None,
            "error": None,
        }
        try:
            jobs_dict[job_id] = initial_rec
            AceStep15Worker().generate_music_job.spawn(job_id, spec)
        except Exception:
            if staged_created and cleanup_staged_reference(job_id):
                try:
                    await asyncio.to_thread(weights_vol.commit)
                except Exception:
                    pass
            raise
        return JSONResponse(status_code=202, content=_format_job_response(initial_rec))

    @api.get("/v1/audio/music/{job_id}")
    async def get_music(job_id: str, authorization: Optional[str] = Header(default=None)):
        verify_auth(authorization)
        clean_id = validate_job_id(job_id)
        rec = jobs_dict.get(clean_id)
        if not isinstance(rec, dict):
            raise HTTPException(status_code=404, detail="Music job not found")
        return _format_job_response(rec)

    @api.get("/v1/audio/music/{job_id}/content")
    async def get_music_content(job_id: str, authorization: Optional[str] = Header(default=None)):
        verify_auth(authorization)
        clean_id = validate_job_id(job_id)
        rec = jobs_dict.get(clean_id)
        if not isinstance(rec, dict) or rec.get("status") != "completed":
            raise HTTPException(status_code=404, detail="Music content not ready or not found")

        weights_vol.reload()
        audio_fmt = normalize_audio_format(rec.get("audio_format") or "mp3")
        out_root = Path(OUTPUTS_DIR).resolve()
        audio_path = (out_root / f"{clean_id}.{audio_fmt}").resolve()
        if not audio_path.is_relative_to(out_root) or not audio_path.is_file():
            raise HTTPException(status_code=404, detail="Music output file missing")
        return FileResponse(
            path=str(audio_path),
            media_type=AUDIO_FORMAT_MIME[audio_fmt],
            filename=f"{clean_id}.{audio_fmt}",
        )

    def _cancel_job(job_id: str) -> Dict[str, Any]:
        clean_id = validate_job_id(job_id)
        rec = jobs_dict.get(clean_id)
        if not isinstance(rec, dict):
            raise HTTPException(status_code=404, detail="Music job not found")
        if rec.get("status") == "queued":
            rec["status"] = "cancelled"
            rec["completed_at"] = int(time.time())
            jobs_dict[clean_id] = rec
            if cleanup_staged_reference(clean_id) or cleanup_uploaded_volume_input(str(rec.get("uploaded_input_uri") or "")):
                try:
                    weights_vol.commit()
                except Exception:
                    pass
        return _format_job_response(rec)

    @api.post("/v1/audio/music/{job_id}/cancel")
    async def cancel_music_post(job_id: str, authorization: Optional[str] = Header(default=None)):
        verify_auth(authorization)
        return _cancel_job(job_id)

    @api.delete("/v1/audio/music/{job_id}")
    async def cancel_music_delete(job_id: str, authorization: Optional[str] = Header(default=None)):
        verify_auth(authorization)
        return _cancel_job(job_id)

    return api


# ---------------------------------------------------------------------------
# Staged Local Entrypoint for Controlled Real-Machine Probes (Iron Law #4)
# ---------------------------------------------------------------------------


@app.local_entrypoint()
def run_probe(stage: str = "probe15") -> None:
    """
    Staged single-stream benchmark runner (single-tier 4B XL-Turbo):
      - stage=probe15  : 15s instrumental probe
      - stage=full60   : 60s pure instrumental + 60s Chinese song with lyrics (same warm container)
    """
    worker = AceStep15Worker()
    if stage == "probe15":
        res = worker.benchmark_case.remote(
            "probe15_xl",
            {
                "prompt": "Warm cinematic lo-fi electric piano, soft vinyl texture, gentle brushed drums, relaxed evening atmosphere",
                "instrumental": True,
                "duration": 15,
                "bpm": 88,
                "key_scale": "C major",
                "audio_format": "mp3",
                "seed": 42,
            },
        )
        print(json.dumps(res, indent=2, ensure_ascii=False), flush=True)
        return

    if stage == "full60":
        inst = worker.benchmark_case.remote(
            "inst60_xl",
            {
                "prompt": "Uplifting indie folk instrumental with warm acoustic fingerstyle guitar, cello swells, soft shaker percussion, crisp studio mix",
                "instrumental": True,
                "duration": 60,
                "bpm": 108,
                "key_scale": "G major",
                "audio_format": "mp3",
                "seed": 101,
            },
        )
        zh = worker.benchmark_case.remote(
            "zh_vocal60_xl",
            {
                "prompt": "Modern Mandarin pop ballad, clear expressive female vocal, grand piano, lush warm strings, subtle acoustic drums, studio mastering",
                "lyrics": (
                    "[Verse]\n"
                    "霓虹在雨后的街道慢慢闪烁\n"
                    "风吹过窗台带走昨夜的沉默\n"
                    "我把未说完的话折叠进星河\n"
                    "等天亮之后再轻轻对你诉说\n\n"
                    "[Chorus]\n"
                    "穿过城市的雾和漫长的夜色\n"
                    "你是我心里最温柔的轮廓\n"
                    "就算时间把所有足迹都淹没\n"
                    "这一次我依然向着光奔跑着\n"
                ),
                "instrumental": False,
                "duration": 60,
                "bpm": 82,
                "key_scale": "A minor",
                "vocal_language": "zh",
                "audio_format": "mp3",
                "seed": 202,
            },
        )
        print(json.dumps({"inst60": inst, "zh_vocal60": zh}, indent=2, ensure_ascii=False), flush=True)
        return

    raise ValueError(f"Unknown probe stage '{stage}'; expected 'probe15' or 'full60'")
