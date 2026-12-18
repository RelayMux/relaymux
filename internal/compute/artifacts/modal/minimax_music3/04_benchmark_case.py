    @modal.method()
    def benchmark_case(self, case_name: str, payload: Dict[str, Any]) -> Dict[str, Any]:
        """Isolated real-machine benchmark saving audio to /models/minimax-music-3-bench/."""
        t_call = time.perf_counter()
        weights_vol.reload()
        spec = normalize_music_spec(payload)
        safe_name = re.sub(r"[^A-Za-z0-9_-]+", "_", str(case_name or "probe"))[:64]
        out_file = Path(BENCH_DIR) / f"{safe_name}.{spec['audio_format']}"
        cold_s = float(getattr(self, "enter_load_s", 0.0)) if getattr(self, "_cold_start_pending", False) else 0.0
        self._cold_start_pending = False

        stats = self.engine.generate_to_file(spec, out_file, job_label=f"bench_{safe_name}")
        weights_vol.commit()
        return {
            "case": safe_name,
            "cold_start_s": round(cold_s, 3),
            "enter_load_s": self.enter_load_s,
            "output_rel_path": str(out_file.relative_to(Path(WEIGHTS_ROOT))),
            "rpc_wall_s": round(time.perf_counter() - t_call, 3),
            **stats,
        }


# ---------------------------------------------------------------------------
# Tier-1 CPU FastAPI Gateway (web_app, zero GPU wake on /health & polling)
# ---------------------------------------------------------------------------


def _format_job_response(rec: Dict[str, Any]) -> Dict[str, Any]:
    job_id = str(rec["id"])
    status = str(rec.get("status") or "queued")
    audio_fmt = str(rec.get("audio_format") or "mp3")
    out: Dict[str, Any] = {
        "id": job_id,
        "object": "audio.music",
        "model": PUBLIC_MODEL_ID,
        "status": status,
        "progress": int(rec.get("progress") or 0),
        "created_at": int(rec.get("created_at") or int(time.time())),
        "audio_format": audio_fmt,
        "mime_type": str(rec.get("mime_type") or AUDIO_FORMAT_MIME.get(audio_fmt, "audio/mpeg")),
        "duration_seconds": rec.get("duration_seconds"),
        "audio_url": (rec.get("audio_url") or f"/v1/audio/music/{job_id}/content") if status == "completed" else None,
        "metadata": rec.get("metadata") or build_compliance_metadata(),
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
            "features": {
                "music_generation": True,
                "lyrics_and_vocals": True,
                "instrumental": True,
                "audio_formats": ["mp3", "wav", "flac"],
                "one_way_inputs_upload": True,
                "max_input_upload_bytes": MAX_INPUT_BYTES,
                "sample_rate": SAMPLE_RATE,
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
                    **build_compliance_metadata(),
                }
            ],
        }

    @api.post("/v1/audio/music")
    async def create_music(
        body: Dict[str, Any] = Body(...),
        authorization: Optional[str] = Header(default=None),
    ):
        try:
            if body.get("reference_audio") or body.get("reference_audio_url"):
                raise ValueError("Audio references are not supported by this model")
            spec = normalize_music_spec(body)
        except ValueError as exc:
            raise HTTPException(status_code=400, detail=str(exc)) from exc

        job_id = f"mm3_{secrets.token_hex(12)}"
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
            "uploaded_input_uri": spec.get("uploaded_input_uri"),
            "metadata": build_compliance_metadata(),
            "usage": None,
            "error": None,
        }
        jobs_dict[job_id] = initial_rec
        MiniMaxMusic3Worker().generate_music_job.spawn(job_id, spec)
        return JSONResponse(status_code=202, content=_format_job_response(initial_rec))

    @api.get("/v1/audio/music/{job_id}")
    async def get_music(job_id: str, authorization: Optional[str] = Header(default=None)):
        clean_id = validate_job_id(job_id)
        rec = jobs_dict.get(clean_id)
        if not isinstance(rec, dict):
            raise HTTPException(status_code=404, detail="Music job not found")
        return _format_job_response(rec)

    @api.get("/v1/audio/music/{job_id}/content")
    async def get_music_content(job_id: str, authorization: Optional[str] = Header(default=None)):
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
            headers={
                "X-Model-Name": UPSTREAM_MODEL_NAME,
                "X-AI-Generated": "true",
            },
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
            if cleanup_uploaded_volume_input(str(rec.get("uploaded_input_uri") or "")):
                try:
                    weights_vol.commit()
                except Exception:
                    pass
        return _format_job_response(rec)

    @api.post("/v1/audio/music/{job_id}/cancel")
    async def cancel_music_post(job_id: str, authorization: Optional[str] = Header(default=None)):
        return _cancel_job(job_id)

    @api.delete("/v1/audio/music/{job_id}")
    async def cancel_music_delete(job_id: str, authorization: Optional[str] = Header(default=None)):
        return _cancel_job(job_id)

    return api


# ---------------------------------------------------------------------------
# Staged Local Entrypoint for Controlled Real-Machine Probes (Iron Law #4)
# ---------------------------------------------------------------------------
