@app.function(
    image=cpu_image,
    cpu=1.0,
    memory=1024,
    volumes={WEIGHTS_ROOT: weights_vol},
    secrets=[auth_secret],
    scaledown_window=60,
)
@modal.asgi_app(requires_proxy_auth=PROXY_AUTH)
def web_app():
    from fastapi import FastAPI, Header, HTTPException, Request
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
            "gpu_awakened": False,
            "default_mode": DEFAULT_MODE,
            "gpu_spec": GPU_SPEC,
            "gpu_snapshot_enabled": ENABLE_GPU_SNAPSHOT,
            "features": {
                "temporal_consistent_video_upscale": True,
                "lossless_audio_passthrough": True,
                "streaming_bounded_ram": True,
                "one_way_inputs_upload": True,
                "max_input_upload_bytes": MAX_INPUT_BYTES,
                "modes": ["turbo", "base"],
                "resolutions": ["1080p", "2k"],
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

        if content_length:
            try:
                if int(content_length) > MAX_INPUT_BYTES:
                    raise HTTPException(
                        status_code=413,
                        detail=f"Input file exceeds max limit ({MAX_INPUT_BYTES} bytes)",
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
                    if total > MAX_INPUT_BYTES:
                        raise HTTPException(
                            status_code=413,
                            detail=f"Input file exceeds max limit ({MAX_INPUT_BYTES} bytes)",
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
        return {
            "object": "list",
            "data": [{"id": PUBLIC_MODEL_ID, "object": "model", "owned_by": "openimaginglab"}],
        }

    async def _handle_create_video(request: Request, authorization: Optional[str]) -> JSONResponse:
        try:
            body = await request.json()
        except Exception as exc:
            raise HTTPException(status_code=400, detail=f"Invalid JSON body: {exc}") from exc
        if not isinstance(body, dict):
            raise HTTPException(status_code=400, detail="Request body must be a JSON object")

        raw_video = str(body.get("video_url") or body.get("source_video") or "").strip()
        if not raw_video:
            ref_vids = body.get("reference_video_urls") or body.get("reference_videos") or []
            if isinstance(ref_vids, list) and ref_vids:
                first_v = ref_vids[0]
                raw_video = (
                    str(first_v.get("url") or first_v.get("uri") or "").strip()
                    if isinstance(first_v, dict)
                    else str(first_v or "").strip()
                )
        if not raw_video:
            raise HTTPException(status_code=400, detail="Missing required field: video_url (or reference_video_urls[0])")

        try:
            if raw_video.lower().startswith("file://"):
                raise ValueError("Direct file:// URIs are not permitted")
            if raw_video.startswith("volume://"):
                weights_vol.reload()
                resolve_volume_video_uri(raw_video)
            else:
                m = DATA_URI_RE.match(raw_video)
                if m:
                    b64_part = re.sub(r"\s+", "", m.group(2))
                    est_bytes = (len(b64_part) * 3) // 4
                    if est_bytes <= 0 or est_bytes > MAX_INPUT_BYTES:
                        raise ValueError(f"Inline video data URI exceeds max size ({MAX_INPUT_BYTES} bytes)")
                else:
                    validate_remote_url(raw_video)

            target_short, max_long, res_label = resolve_target_resolution(
                body.get("resolution"),
                body.get("target_resolution"),
            )
            mode = resolve_flashvsr_mode(quality=body.get("quality"), variant=body.get("variant"))
            color_correction = normalize_color_correction(body.get("color_correction"), default_val="wavelet")
            decode_every = snap_decode_every(body.get("decode_every"), default_val=DEFAULT_DECODE_EVERY)
            seed_val = int(body["seed"]) if (body.get("seed") is not None and str(body.get("seed")).strip() != "") else 1
            est_seconds = max(1, min(65, int(round(float(body.get("seconds") or body.get("duration") or 6)))))
        except ValueError as exc:
            raise HTTPException(status_code=400, detail=str(exc)) from exc

        job_id = f"fvsr_{secrets.token_hex(12)}"
        uses_staged_inputs = False
        video_src = raw_video
        if raw_video.startswith("data:") and len(raw_video) > INLINE_SPEC_STAGE_THRESHOLD:
            stage_root = Path(INPUTS_DIR) / job_id
            staged_file = materialize_video_input(raw_video, stage_root, "source")
            rel = staged_file.resolve().relative_to(Path(INPUTS_DIR).resolve()).as_posix()
            video_src = f"staged://{rel}"
            uses_staged_inputs = True
            weights_vol.commit()

        created_at = int(time.time())
        initial_rec: Dict[str, Any] = {
            "id": job_id,
            "object": "video",
            "model": PUBLIC_MODEL_ID,
            "status": "queued",
            "progress": 0,
            "seconds": str(est_seconds),
            "resolution": res_label,
            "created_at": created_at,
            "video_url": None,
            "uploaded_input_uri": video_src if str(video_src).startswith("volume://") else None,
            "usage": None,
            "error": None,
        }
        jobs_dict[job_id] = initial_rec

        spec: Dict[str, Any] = {
            "video_src": video_src,
            "uses_staged_inputs": uses_staged_inputs,
            "seconds": est_seconds,
            "target_short": target_short,
            "max_long": max_long,
            "resolution_label": res_label,
            "mode": mode,
            "color_correction": color_correction,
            "decode_every": decode_every,
            "seed": seed_val,
            "output_upload_urls": body.get("output_upload_urls") if isinstance(body.get("output_upload_urls"), list) else None,
        }
        FlashVSRVideoWorker().upscale_video.spawn(job_id, spec)

        return JSONResponse(status_code=202, content=_format_job_response(initial_rec))

    @api.post("/v1/videos")
    async def create_video(request: Request, authorization: Optional[str] = Header(default=None)):
        return await _handle_create_video(request, authorization)

    @api.post("/v1/videos/upscale")
    async def create_video_upscale(request: Request, authorization: Optional[str] = Header(default=None)):
        return await _handle_create_video(request, authorization)

    @api.get("/v1/videos/{job_id}")
    async def get_video(job_id: str, authorization: Optional[str] = Header(default=None)):
        clean_id = validate_job_id(job_id)
        rec = jobs_dict.get(clean_id)
        if not isinstance(rec, dict):
            raise HTTPException(status_code=404, detail="Video job not found")
        return _format_job_response(rec)

    @api.get("/v1/videos/{job_id}/content")
    async def get_video_content(job_id: str, authorization: Optional[str] = Header(default=None)):
        clean_id = validate_job_id(job_id)
        rec = jobs_dict.get(clean_id)
        if not isinstance(rec, dict) or rec.get("status") != "completed":
            raise HTTPException(status_code=404, detail="Video content not ready or not found")

        weights_vol.reload()
        out_root = Path(OUTPUTS_DIR).resolve()
        mp4_path = (out_root / f"{clean_id}.mp4").resolve()
        if not mp4_path.is_relative_to(out_root) or not mp4_path.is_file():
            raise HTTPException(status_code=404, detail="Video MP4 file missing")
        return FileResponse(path=str(mp4_path), media_type="video/mp4", filename=f"{clean_id}.mp4")

    def _cancel_job(job_id: str) -> Dict[str, Any]:
        clean_id = validate_job_id(job_id)
        rec = jobs_dict.get(clean_id)
        if not isinstance(rec, dict):
            raise HTTPException(status_code=404, detail="Video job not found")
        if rec.get("status") == "queued":
            rec["status"] = "cancelled"
            rec["completed_at"] = int(time.time())
            jobs_dict[clean_id] = rec
            if cleanup_uploaded_volume_input(str(rec.get("uploaded_input_uri") or "")):
                try:
                    weights_vol.commit()
                except Exception:
                    pass
        return _format_job_response(rec)

    @api.post("/v1/videos/{job_id}/cancel")
    async def cancel_video_post(job_id: str, authorization: Optional[str] = Header(default=None)):
        return _cancel_job(job_id)

    @api.delete("/v1/videos/{job_id}")
    async def cancel_video_delete(job_id: str, authorization: Optional[str] = Header(default=None)):
        return _cancel_job(job_id)

    return api
