# ---------------------------------------------------------------------------
# Tier-1 CPU FastAPI Gateway (web_app, zero GPU wake on /health & polling)
# ---------------------------------------------------------------------------


@app.function(
    image=cpu_image,
    cpu=1.0,
    memory=1024,
    volumes={"/models": weights_vol},
    secrets=_RUNTIME_SECRETS,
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
        expander_configured = bool(
            os.environ.get("H3_PROMPT_EXPANDER_BASE_URL", "").strip()
            and os.environ.get("H3_PROMPT_EXPANDER_API_KEY", "").strip()
        )
        return {
            "ok": True,
            "status": "ok",
            "service": APP_NAME,
            "model": PUBLIC_MODEL_ID,
            "tier": H3_TIER,
            "gpu_awakened": False,
            "default_steps": TIER_DEFAULT_STEPS,
            "text_encoder_mode": TEXT_ENCODER_MODE,
            "lora_enabled": bool(_TIER_CFG.get("lora_cfg")),
            "cache_dit_enabled": TIER_ENABLE_CACHE_DIT,
            "worker_cpu_cores": WORKER_CPU_CORES,
            "worker_memory_gib": round(WORKER_MEMORY_GIB, 2),
            "container_cost_per_sec_usd": compute_modal_container_rate_per_sec_usd(),
            "scaledown_window_sec": SCALEDOWN_WINDOW,
            "expander_configured": expander_configured,
            "expander_model": (os.environ.get("H3_PROMPT_EXPANDER_MODEL", "gpt-6-luna").strip() or "gpt-6-luna")
            if expander_configured
            else None,
            "features": {
                "generate_audio_mute_strip": True,
                "ref_video_silence_probe": True,
                "broadcast_audio_mastering": True,
                "high_bitrate_crf_comp": OUTPUT_COMPRESSION,
                "lock_tier_steps": LOCK_TIER_STEPS,
                "cpu_two_stage_upscale": True,
                "one_way_inputs_upload": True,
                "max_input_upload_bytes": MAX_INPUT_BYTES,
                "flashvsr_app_name": FLASHVSR_APP_NAME,
                "resolutions": ["480p", "768p", "1080p", "2k"],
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
            "data": [
                {
                    "id": PUBLIC_MODEL_ID,
                    "object": "model",
                    "owned_by": "minimax",
                }
            ],
        }

    @api.post("/v1/videos")
    async def create_video(request: Request, authorization: Optional[str] = Header(default=None)):
        try:
            body = await request.json()
        except Exception as exc:
            raise HTTPException(status_code=400, detail=f"Invalid JSON body: {exc}") from exc
        if not isinstance(body, dict):
            raise HTTPException(status_code=400, detail="Request body must be a JSON object")

        raw_prompt = str(body.get("prompt") or "").strip()
        if not raw_prompt:
            raise HTTPException(status_code=400, detail="Missing required field: prompt")

        target_obj = body.get("target") if isinstance(body.get("target"), dict) else {}
        raw_dur = (
            body.get("seconds")
            if body.get("seconds") is not None
            else (body.get("duration") if body.get("duration") is not None else target_obj.get("duration_seconds"))
        )
        raw_res = (
            target_obj.get("short_edge")
            if target_obj.get("short_edge") is not None
            else (body.get("resolution") if body.get("resolution") is not None else body.get("size"))
        )
        raw_aspect = target_obj.get("aspect_ratio") or body.get("aspect_ratio")

        try:
            if "volume://" in json.dumps(body, ensure_ascii=False):
                weights_vol.reload()
            seconds = _parse_seconds(raw_dur, default_s=5)
            short_edge = _parse_short_edge(raw_res, default_edge=768)
            raw_conditions, task = _validate_and_collect_conditions(body)
            aspect_ratio = _parse_aspect_ratio(raw_aspect, task=task)
            steps = _resolve_tier_steps(body.get("num_inference_steps"))
            seed_val: Optional[int] = None
            if body.get("seed") is not None and str(body.get("seed")).strip() != "":
                seed_val = int(body["seed"])
            generate_audio = _parse_bool_flag(body.get("generate_audio"), default=True)
        except ValueError as exc:
            raise HTTPException(status_code=400, detail=str(exc)) from exc

        has_ref_videos = any(c["type"] == "video" and c["role"] == "reference" for c in raw_conditions)
        if has_ref_videos:
            # Defer prompt expansion to GPU worker where materialized ref videos can be probed by ffprobe (<50ms)
            structured_prompt = raw_prompt
            expansion_source = "deferred_for_ref_video_probe"
            prompt_deferred = True
        else:
            ctx = build_reference_context(task=task, duration_s=seconds, conditions=raw_conditions)
            structured_prompt, expansion_source = expand_or_structure_h3_prompt(
                raw_prompt=raw_prompt,
                requested_mode=body.get("prompt_expansion_mode"),
                ctx=ctx,
            )
            prompt_deferred = False

        job_id = f"vid_{secrets.token_hex(12)}"
        uses_staged_inputs = False
        inline_total = sum(len(c["src"]) for c in raw_conditions if c["src"].startswith("data:"))
        if inline_total > INLINE_SPEC_STAGE_THRESHOLD:
            stage_root = Path(INPUTS_DIR) / job_id
            stage_root.mkdir(parents=True, exist_ok=True)
            for idx, cond in enumerate(raw_conditions, 1):
                if cond["src"].startswith("data:"):
                    staged_file = materialize_reference(
                        cond["src"],
                        stage_root,
                        f"{idx:02d}_{cond['type']}_{cond['role']}",
                        cond["type"],
                    )
                    rel = staged_file.resolve().relative_to(Path(INPUTS_DIR).resolve()).as_posix()
                    cond["src"] = f"staged://{rel}"
                    uses_staged_inputs = True
            if uses_staged_inputs:
                weights_vol.commit()

        res_label = _resolution_label_from_short_edge(short_edge)
        needs_upscale = _resolve_flashvsr_target(short_edge) is not None
        created_at = int(time.time())
        initial_rec: Dict[str, Any] = {
            "id": job_id,
            "object": "video",
            "model": PUBLIC_MODEL_ID,
            "status": "queued",
            "progress": 0,
            "seconds": str(seconds),
            "resolution": res_label,
            "aspect_ratio": aspect_ratio,
            "created_at": created_at,
            "video_url": None,
            "uploaded_input_uris": [
                str(c.get("src")) for c in raw_conditions if str(c.get("src") or "").startswith("volume://")
            ],
            "usage": None,
            "error": None,
        }
        jobs_dict[job_id] = initial_rec

        spec: Dict[str, Any] = {
            "task": task,
            "prompt": structured_prompt,
            "raw_prompt": raw_prompt,
            "prompt_source": expansion_source,
            "prompt_deferred": prompt_deferred,
            "prompt_expansion_mode": body.get("prompt_expansion_mode"),
            "generate_audio": generate_audio,
            "seconds": seconds,
            "short_edge": 768 if needs_upscale else short_edge,
            "target_short_edge": short_edge,
            "upscale_mode": body.get("upscale_mode") or body.get("quality"),
            "color_correction": body.get("color_correction"),
            "decode_every": body.get("decode_every"),
            "aspect_ratio": aspect_ratio,
            "seed": seed_val,
            "num_inference_steps": steps,
            "flow_shift": float(body.get("flow_shift") or 12.0),
            "audio_flow_shift": float(body.get("audio_flow_shift") or 3.0),
            "reference_resize_mode": str(body.get("reference_resize_mode") or "match"),
            "raw_conditions": raw_conditions,
            "uses_staged_inputs": uses_staged_inputs,
        }
        if needs_upscale:
            orchestrate_h3_upscale.spawn(job_id, spec)
        else:
            MiniMaxH3Worker().generate.spawn(job_id, spec)

        return JSONResponse(
            status_code=202,
            content={
                "id": job_id,
                "object": "video",
                "model": PUBLIC_MODEL_ID,
                "status": "queued",
                "progress": 0,
                "seconds": str(seconds),
                "resolution": res_label,
                "aspect_ratio": aspect_ratio,
                "created_at": created_at,
            },
        )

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
            vol_dirty = False
            for uri in rec.get("uploaded_input_uris") or []:
                if cleanup_uploaded_volume_input(str(uri)):
                    vol_dirty = True
            if vol_dirty:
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
