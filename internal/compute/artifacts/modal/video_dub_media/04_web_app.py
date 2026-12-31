# ---------------------------------------------------------------------------
# Tier-1 CPU FastAPI Gateway (web_app, zero GPU wake on /health, upload & poll)
# ---------------------------------------------------------------------------


def _format_dub_response(rec: Dict[str, Any]) -> Dict[str, Any]:
    out = dict(rec)
    out.setdefault("object", "video.dubbing")
    out.setdefault("model", PUBLIC_MODEL_ID)
    return out


def normalize_dubbing_spec(body: Dict[str, Any]) -> Dict[str, Any]:
    if not isinstance(body, dict):
        raise ValueError("Request body must be a JSON object")
    action = str(body.get("action") or "prep").strip().lower()
    if action not in VALID_ACTIONS:
        raise ValueError(f"Unsupported action '{action}'; expected one of: prep, mix, lipsync")

    if action == "prep":
        src_uri = body.get("source_video_uri")
        src_b64 = body.get("source_video_b64") or body.get("video_base64")
        if not src_uri and not src_b64:
            raise ValueError("prep action requires source_video_uri or source_video_b64")
        if src_uri and not str(src_uri).startswith("volume://video-dub-inputs/"):
            raise ValueError("source_video_uri must reference a file uploaded via POST /v1/inputs")
        max_spk = int(body.get("max_speakers") or 6)
        if max_spk < 1 or max_spk > MAX_SPEAKERS_LIMIT:
            raise ValueError(f"max_speakers must be between 1 and {MAX_SPEAKERS_LIMIT}")
        return {
            "action": "prep",
            "source_video_uri": str(src_uri) if src_uri else None,
            "source_video_b64": str(src_b64) if src_b64 else None,
            "source_language": str(body.get("source_language") or "auto").strip().lower(),
            "max_speakers": max_spk,
        }

    if action == "lipsync":
        raw_mode = str(body.get("lip_sync_mode") or body.get("engine") or "fast").strip().lower()
        if raw_mode in BANNED_LIPSYNC_ENGINES:
            raise ValueError(f"Engine '{raw_mode}' is prohibited due to non-commercial licensing; use 'fast' or 'hq'")
        if raw_mode not in VALID_LIPSYNC_MODES:
            raise ValueError(f"Unsupported lip_sync_mode '{raw_mode}'; expected one of: fast, hq")
        mix_job_id = str(body.get("mix_job_id") or "").strip()
        if mix_job_id and not JOB_ID_RE.fullmatch(mix_job_id):
            raise ValueError("Invalid mix_job_id")
        src_uri = body.get("source_video_uri")
        src_b64 = body.get("source_video_b64") or body.get("video_base64")
        if not mix_job_id and not src_uri and not src_b64:
            raise ValueError("lipsync action requires mix_job_id, source_video_uri, or source_video_b64")
        if src_uri and not str(src_uri).startswith(("volume://video-dub-inputs/", "volume://video-dub-work/", "volume://video-dub-outputs/")):
            raise ValueError("source_video_uri must reference a file under volume://video-dub-{inputs,work,outputs}/")
        aud_uri = body.get("audio_uri")
        if aud_uri and not str(aud_uri).startswith(("volume://video-dub-inputs/", "volume://video-dub-work/")):
            raise ValueError("audio_uri must reference a file under volume://video-dub-{inputs,work}/")
        max_yaw = float(body.get("max_yaw_deg") if body.get("max_yaw_deg") is not None else DEFAULT_MAX_YAW_DEG)
        if not math.isfinite(max_yaw) or max_yaw < 10.0 or max_yaw > 75.0:
            raise ValueError("max_yaw_deg must be between 10.0 and 75.0")
        min_face = int(body.get("min_face_px") if body.get("min_face_px") is not None else DEFAULT_MIN_FACE_PX)
        if min_face < 32 or min_face > 512:
            raise ValueError("min_face_px must be between 32 and 512")
        min_asd = float(body.get("min_asd_score") if body.get("min_asd_score") is not None else DEFAULT_MIN_ASD_SCORE)
        if not math.isfinite(min_asd) or min_asd < 0.0 or min_asd > 1.0:
            raise ValueError("min_asd_score must be between 0.0 and 1.0")
        min_vis = float(body.get("min_mouth_visibility") if body.get("min_mouth_visibility") is not None else DEFAULT_MIN_MOUTH_VISIBILITY)
        if not math.isfinite(min_vis) or min_vis < 0.0 or min_vis > 1.0:
            raise ValueError("min_mouth_visibility must be between 0.0 and 1.0")
        return {
            "action": "lipsync",
            "lip_sync_mode": raw_mode,
            "mix_job_id": mix_job_id or None,
            "source_video_uri": str(src_uri) if src_uri else None,
            "source_video_b64": str(src_b64) if src_b64 else None,
            "audio_uri": str(aud_uri) if aud_uri else None,
            "audio_b64": str(body["audio_b64"]) if body.get("audio_b64") else None,
            "max_yaw_deg": round(max_yaw, 1),
            "min_face_px": min_face,
            "min_asd_score": round(min_asd, 3),
            "min_mouth_visibility": round(min_vis, 3),
            "force_all_frames": bool(body.get("force_all_frames", False)),
        }

    # action == "mix"
    prep_job_id = str(body.get("prep_job_id") or "").strip()
    if prep_job_id and not JOB_ID_RE.fullmatch(prep_job_id):
        raise ValueError("Invalid prep_job_id")
    if not prep_job_id and (not body.get("source_video_uri") or not body.get("bgm_uri")):
        raise ValueError("mix action requires prep_job_id (or both source_video_uri and bgm_uri)")
    segs = body.get("dubbed_segments")
    if not isinstance(segs, list) or not segs:
        raise ValueError("mix action requires a non-empty dubbed_segments array")
    for idx, seg in enumerate(segs):
        if not isinstance(seg, dict):
            raise ValueError(f"dubbed_segments[{idx}] must be an object")
        if seg.get("start_s") is None or seg.get("end_s") is None:
            raise ValueError(f"dubbed_segments[{idx}] requires start_s and end_s")
        if not seg.get("audio_b64") and not seg.get("audio_uri"):
            raise ValueError(f"dubbed_segments[{idx}] requires audio_b64 or audio_uri")
    ducking_db = float(body.get("ducking_db") if body.get("ducking_db") is not None else -3.5)
    if not math.isfinite(ducking_db) or ducking_db < -18.0 or ducking_db > 0.0:
        raise ValueError("ducking_db must be between -18.0 and 0.0")
    target_lufs = float(body.get("target_lufs") if body.get("target_lufs") is not None else -14.0)
    if not math.isfinite(target_lufs) or target_lufs < -24.0 or target_lufs > -8.0:
        raise ValueError("target_lufs must be between -24.0 and -8.0")
    max_atempo = float(body.get("max_atempo") if body.get("max_atempo") is not None else 1.15)
    if not math.isfinite(max_atempo) or max_atempo < 1.0 or max_atempo > 1.35:
        raise ValueError("max_atempo must be between 1.0 and 1.35")

    return {
        "action": "mix",
        "prep_job_id": prep_job_id or None,
        "source_video_uri": str(body["source_video_uri"]) if body.get("source_video_uri") else None,
        "bgm_uri": str(body["bgm_uri"]) if body.get("bgm_uri") else None,
        "dubbed_segments": segs,
        "ducking_db": round(ducking_db, 2),
        "target_lufs": round(target_lufs, 2),
        "max_atempo": round(max_atempo, 3),
        "emit_srt": bool(body.get("emit_srt", True)),
    }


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
            "gpu_snapshot_enabled": ENABLE_GPU_SNAPSHOT,
            "endpoints": ["/v1/videos/dubbing", "/v1/inputs"],
            "features": {
                "stem_separation": ["bs_roformer", "htdemucs"],
                "asr": "faster-whisper-large-v3-turbo",
                "speaker_diarization": "campplus_cosine",
                "pure_cpu_sidechain_mix": True,
                "lossless_mp4_remux": True,
                "one_way_inputs_upload": True,
                "max_input_upload_bytes": MAX_INPUT_UPLOAD_BYTES,
                "lip_sync_ready": True,
                "lip_sync_modes": sorted(VALID_LIPSYNC_MODES),
                "lip_sync_face_detector": "mediapipe_facemesh_apache2",
                "banned_noncommercial_engines": sorted(BANNED_LIPSYNC_ENGINES),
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
    async def create_dubbing_job(
        body: Dict[str, Any] = Body(...),
        authorization: Optional[str] = Header(default=None),
    ):
        try:
            spec = normalize_dubbing_spec(body)
        except ValueError as exc:
            raise HTTPException(status_code=400, detail=str(exc)) from exc

        prefix = {"prep": "dubp", "mix": "dubm", "lipsync": "dubl"}[spec["action"]]
        job_id = f"{prefix}_{secrets.token_hex(12)}"
        initial_rec: Dict[str, Any] = {
            "id": job_id,
            "object": "video.dubbing",
            "action": spec["action"],
            "model": PUBLIC_MODEL_ID,
            "status": "queued",
            "progress": 0,
            "created_at": int(time.time()),
            "metadata": {**build_compliance_metadata(), "action": spec["action"]},
            "usage": None,
            "error": None,
        }
        jobs_dict[job_id] = initial_rec
        if spec["action"] == "prep":
            DubPrepWorker().prep_video_job.spawn(job_id, spec)
        elif spec["action"] == "lipsync":
            LipSyncWorker().lipsync_video_job.spawn(job_id, spec)
        else:
            mix_dubbed_video_job.spawn(job_id, spec)
        return JSONResponse(status_code=202, content=_format_dub_response(initial_rec))

    @api.get("/v1/videos/dubbing/{job_id}")
    async def get_dubbing_job(job_id: str, authorization: Optional[str] = Header(default=None)):
        clean_id = validate_job_id(job_id)
        rec = jobs_dict.get(clean_id)
        if not isinstance(rec, dict):
            raise HTTPException(status_code=404, detail="Dubbing job not found")
        return _format_dub_response(rec)

    @api.get("/v1/videos/dubbing/{job_id}/content")
    async def get_dubbing_content(job_id: str, authorization: Optional[str] = Header(default=None)):
        clean_id = validate_job_id(job_id)
        rec = jobs_dict.get(clean_id)
        if not isinstance(rec, dict) or rec.get("status") != "completed":
            raise HTTPException(status_code=404, detail="Dubbed video not ready or not found")
        weights_vol.reload()
        out_root = Path(OUTPUTS_DIR).resolve()
        mp4_path = (out_root / f"{clean_id}.mp4").resolve()
        if not mp4_path.is_relative_to(out_root) or not mp4_path.is_file():
            raise HTTPException(status_code=404, detail="Dubbed video file missing")
        return FileResponse(path=str(mp4_path), media_type="video/mp4", filename=f"{clean_id}.mp4")

    @api.get("/v1/videos/dubbing/{job_id}/subtitles")
    async def get_dubbing_subtitles(job_id: str, authorization: Optional[str] = Header(default=None)):
        clean_id = validate_job_id(job_id)
        rec = jobs_dict.get(clean_id)
        if not isinstance(rec, dict) or rec.get("status") != "completed":
            raise HTTPException(status_code=404, detail="Subtitles not ready or not found")
        weights_vol.reload()
        out_root = Path(OUTPUTS_DIR).resolve()
        srt_path = (out_root / f"{clean_id}.srt").resolve()
        if not srt_path.is_relative_to(out_root) or not srt_path.is_file():
            raise HTTPException(status_code=404, detail="Subtitle file missing")
        return FileResponse(path=str(srt_path), media_type="text/plain; charset=utf-8", filename=f"{clean_id}.srt")

    @api.get("/v1/videos/dubbing/{job_id}/assets/{asset_name}")
    async def get_dubbing_asset(job_id: str, asset_name: str, authorization: Optional[str] = Header(default=None)):
        clean_id = validate_job_id(job_id)
        clean_asset = str(asset_name or "").strip()
        if not ASSET_NAME_RE.fullmatch(clean_asset) or ".." in clean_asset or not clean_asset.endswith(".wav"):
            raise HTTPException(status_code=400, detail="Invalid asset name")
        weights_vol.reload()
        job_root = (Path(WORK_DIR) / clean_id).resolve()
        target = (job_root / clean_asset).resolve()
        if not target.is_relative_to(job_root) or not target.is_file():
            raise HTTPException(status_code=404, detail="Prep asset not found")
        return FileResponse(path=str(target), media_type="audio/wav", filename=clean_asset)

    def _cancel_job(job_id: str) -> Dict[str, Any]:
        clean_id = validate_job_id(job_id)
        rec = jobs_dict.get(clean_id)
        if not isinstance(rec, dict):
            raise HTTPException(status_code=404, detail="Dubbing job not found")
        if rec.get("status") == "queued":
            rec["status"] = "cancelled"
            rec["completed_at"] = int(time.time())
            jobs_dict[clean_id] = rec
        return _format_dub_response(rec)

    @api.post("/v1/videos/dubbing/{job_id}/cancel")
    async def cancel_dub_post(job_id: str, authorization: Optional[str] = Header(default=None)):
        return _cancel_job(job_id)

    @api.delete("/v1/videos/dubbing/{job_id}")
    async def cancel_dub_delete(job_id: str, authorization: Optional[str] = Header(default=None)):
        return _cancel_job(job_id)

    return api
