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
    import asyncio
    from fastapi import FastAPI, Header, HTTPException, Request, Response
    from fastapi.responses import JSONResponse

    api = FastAPI(title="Model Worker API")

    @api.get("/health")
    async def health(authorization: str | None = Header(default=None)):
        return {
            "ok": True,
            "service": APP_NAME,
            "model": "seedvr2",
            "dit_model": DIT_MODEL,
            "gpu_awakened": False,
            "one_way_inputs_upload": True,
            "max_input_upload_bytes": MAX_INPUT_BYTES,
        }

    @api.post("/v1/inputs")
    async def upload_input(
        request: Request,
        authorization: str | None = Header(default=None),
        content_type: str | None = Header(default=None),
        x_filename: str | None = Header(default=None),
        content_length: str | None = Header(default=None),
    ):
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

    @api.post("/v1/images/upscale")
    async def upscale_image(request: Request, authorization: str | None = Header(default=None)):
        body = await request.json()

        image_bytes: bytes | None = None
        if isinstance(body.get("image_base64"), str) and body["image_base64"].strip():
            raw_b64 = body["image_base64"].strip()
            if "," in raw_b64 and raw_b64.lower().startswith("data:"):
                raw_b64 = raw_b64.split(",", 1)[1]
            image_bytes = base64.b64decode(raw_b64, validate=False)
        if not image_bytes:
            raise HTTPException(status_code=400, detail="Missing image_base64")
        if len(image_bytes) > MAX_INPUT_BYTES:
            raise HTTPException(status_code=413, detail=f"Input image exceeds {MAX_INPUT_BYTES} bytes limit")

        worker = SeedVR2Worker()
        call = await worker.upscale.spawn.aio(
            image_bytes=image_bytes,
            upscale_mode=str(body.get("upscale_mode") or "factor"),
            upscale_factor=float(body.get("upscale_factor") or 2.0),
            target_resolution=str(body["target_resolution"]) if body.get("target_resolution") else None,
            noise_scale=float(body.get("noise_scale") if body.get("noise_scale") is not None else 0.1),
            output_format=str(body.get("output_format") or "png"),
            seed=int(body["seed"]) if body.get("seed") is not None else None,
        )
        return await queue_image(call)

    queue_image = install_image_tasks(api)
    return api
