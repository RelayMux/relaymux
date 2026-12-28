# ---------------------------------------------------------------------------
# Tier-2 GPU Worker (L4 + GPU Snapshot + HF_HUB_OFFLINE=1 + SIGALRM=240s)
# ---------------------------------------------------------------------------


def _cleanup_path(path: Optional[Union[Path, str]]) -> None:
    if not path:
        return
    try:
        Path(path).unlink(missing_ok=True)
    except Exception:
        pass


@app.cls(
    image=gpu_image,
    gpu=GPU_SPEC,
    cpu=WORKER_CPU,
    memory=WORKER_MEMORY_MIB,
    volumes={WEIGHTS_ROOT: weights_vol},
    secrets=[auth_secret],
    enable_memory_snapshot=ENABLE_GPU_SNAPSHOT,
    experimental_options={"enable_gpu_snapshot": ENABLE_GPU_SNAPSHOT},
    scaledown_window=SCALEDOWN_WINDOW,
    min_containers=0,
    max_containers=5,
    timeout=WORKER_TIMEOUT,
)
@modal.concurrent(max_inputs=1)
class SheetSage2Worker:
    @modal.enter(snap=ENABLE_GPU_SNAPSHOT)
    def start_engine(self) -> None:
        import torch
        import transformers
        from transformers import AutoModel

        t0 = time.perf_counter()
        weights_vol.reload()
        os.makedirs(INPUTS_DIR, exist_ok=True)
        os.makedirs(OUTPUTS_DIR, exist_ok=True)

        assert_real_module(torch, "torch")
        assert_real_module(transformers, "transformers")
        if not torch.cuda.is_available():
            raise RuntimeError("CUDA is unavailable in SheetSage2Worker; refusing silent CPU fallback")

        verified = assert_weights_prepopulated(WEIGHTS_DIR, verify_mert_sha256=False)
        props = torch.cuda.get_device_properties(0)
        self.gpu_name = str(props.name)
        self.total_vram_gib = round(props.total_memory / (1024.0 ** 3), 2)

        self.model = (
            AutoModel.from_pretrained(
                verified["sheetsage2_dir"],
                base_model_path=verified["mert2_dir"],
                local_files_only=True,
                trust_remote_code=True,
                torch_dtype=torch.bfloat16,
                attn_implementation="sdpa",
            )
            .eval()
            .to("cuda")
        )
        torch.cuda.synchronize()
        self.enter_load_s = round(time.perf_counter() - t0, 3)
        self._cold_start_pending = True
        vram_alloc, vram_res = _get_cuda_vram_mib()
        print(
            f"[sheetsage2][ready] snap={ENABLE_GPU_SNAPSHOT} gpu={self.gpu_name} "
            f"load={self.enter_load_s:.2f}s vram={vram_alloc:.0f}/{vram_res:.0f}MiB",
            flush=True,
        )

    @modal.method()
    def transcribe_job(self, job_id: str, spec: Dict[str, Any]) -> Dict[str, Any]:
        import torch

        rec = jobs_dict.get(job_id)
        if isinstance(rec, dict) and rec.get("status") == "cancelled":
            _cleanup_path(spec.get("input_path"))
            return rec

        input_path = Path(str(spec["input_path"]))
        output_formats = list(spec.get("output_formats") or KNOWN_OUTPUT_FORMATS)
        stage = {"name": "reload_volume"}
        t_wall0 = time.perf_counter()
        cold_s = float(getattr(self, "enter_load_s", 0.0)) if getattr(self, "_cold_start_pending", False) else 0.0
        self._cold_start_pending = False
        if torch.cuda.is_available():
            torch.cuda.reset_peak_memory_stats()

        try:
            weights_vol.reload()
            if isinstance(rec, dict):
                rec["status"] = "in_progress"
                jobs_dict[job_id] = rec

            if not input_path.is_file():
                raise ValueError("audio_decode_failed")

            stage["name"] = "decode_duration"
            duration_ms = probe_decoded_duration_ms(input_path)
            if duration_ms < MIN_DURATION_MS or duration_ms > MAX_DURATION_MS:
                raise ValueError("duration_out_of_range")

            with tempfile.TemporaryDirectory(prefix="rm-ss2-") as tmp:
                scratch = Path(tmp)
                with _InferenceWatchdog(
                    job_label=job_id,
                    stage_getter=lambda: stage["name"],
                    timeout_sec=INFERENCE_HARD_TIMEOUT_SEC,
                    heartbeat_sec=HEARTBEAT_INTERVAL_SEC,
                ):
                    stage["name"] = "transcribe"
                    t_inf0 = time.perf_counter()
                    with torch.inference_mode():
                        result = self.model.transcribe(
                            str(input_path),
                            output_dir=scratch,
                            melody_only=False,
                            dtype="bf16",
                            preset="default",
                            max_seconds=MAX_DURATION_SEC,
                        )
                    torch.cuda.synchronize()
                    infer_s = round(time.perf_counter() - t_inf0, 3)

                    stage["name"] = "export_outputs"
                    job_out_dir = Path(OUTPUTS_DIR) / job_id
                    if job_out_dir.exists():
                        shutil.rmtree(job_out_dir, ignore_errors=True)
                    built = build_transcription_outputs(
                        task_id=job_id,
                        model_id=PUBLIC_MODEL_ID,
                        duration_ms=duration_ms,
                        output_formats=output_formats,
                        scratch_dir=scratch,
                        transcribe_result=result if isinstance(result, dict) else {},
                        out_dir=job_out_dir,
                    )

            weights_vol.commit()
            wall_s = round(time.perf_counter() - t_wall0, 3)
            peak_alloc = round(torch.cuda.max_memory_allocated() / (1024.0 * 1024.0), 1) if torch.cuda.is_available() else 0.0
            peak_res = round(torch.cuda.max_memory_reserved() / (1024.0 * 1024.0), 1) if torch.cuda.is_available() else 0.0
            print(
                f"[sheetsage2][done] job={job_id} dur_ms={duration_ms} infer_s={infer_s} wall_s={wall_s} "
                f"cold_s={cold_s} peak_vram={peak_alloc:.0f}/{peak_res:.0f}MiB partial={built['metadata']['partial']}",
                flush=True,
            )
            done_rec = {
                "id": job_id,
                "object": "audio.music.transcription",
                "model": PUBLIC_MODEL_ID,
                "status": "completed",
                "created_at": int((rec or {}).get("created_at") or time.time()),
                "completed_at": int(time.time()),
                "duration_ms": duration_ms,
                "metadata": built["metadata"],
                "outputs": built["outputs"],
                "error": None,
            }
            jobs_dict[job_id] = done_rec
            return done_rec
        except Exception as exc:
            raw_msg = str(exc)
            code = "transcription_failed"
            for cand in (
                "audio_decode_failed",
                "duration_out_of_range",
                "abc_export_failed",
                "midi_export_failed",
                "events_export_failed",
                "analysis_export_failed",
            ):
                if raw_msg.startswith(cand):
                    code = cand
                    break
            if isinstance(exc, TimeoutError):
                code = "task_timeout"
            safe_err = re.sub(r"/(?:models|tmp|opt|root)/\S+", "", raw_msg)[:300]
            print(
                f"[sheetsage2][error] job={job_id} stage={stage['name']} code={code} err={safe_err}",
                flush=True,
            )
            fail_rec = {
                "id": job_id,
                "object": "audio.music.transcription",
                "model": PUBLIC_MODEL_ID,
                "status": "failed",
                "created_at": int((rec or {}).get("created_at") or time.time()),
                "completed_at": int(time.time()),
                "error": {"code": code, "message": safe_err},
            }
            jobs_dict[job_id] = fail_rec
            return fail_rec
        finally:
            _cleanup_path(input_path)
            try:
                weights_vol.commit()
            except Exception:
                pass
            gc.collect()
            try:
                if torch.cuda.is_available():
                    torch.cuda.empty_cache()
            except Exception:
                pass


# ---------------------------------------------------------------------------
# Tier-1 CPU FastAPI Gateway (Zero GPU Wakeup, Proxy Auth, 128 MiB Streaming)
# ---------------------------------------------------------------------------


def _format_job(rec: Dict[str, Any]) -> Dict[str, Any]:
    out = {
        "id": rec["id"],
        "object": "audio.music.transcription",
        "model": rec.get("model") or PUBLIC_MODEL_ID,
        "status": rec.get("status") or "queued",
        "created_at": rec.get("created_at"),
    }
    if rec.get("completed_at") is not None:
        out["completed_at"] = rec["completed_at"]
    if rec.get("duration_ms") is not None:
        out["duration_ms"] = rec["duration_ms"]
    if rec.get("metadata") is not None:
        out["metadata"] = rec["metadata"]
    if rec.get("outputs") is not None:
        out["outputs"] = rec["outputs"]
    if rec.get("error") is not None:
        out["error"] = rec["error"]
    return out


@app.function(
    image=cpu_image,
    cpu=1.0,
    memory=2048,
    volumes={WEIGHTS_ROOT: weights_vol},
    secrets=[auth_secret],
    scaledown_window=60,
    min_containers=0,
    timeout=180,
)
@modal.asgi_app(requires_proxy_auth=PROXY_AUTH)
def web_app():
    from fastapi import FastAPI, File, Form, Header, HTTPException, UploadFile
    from fastapi.responses import FileResponse, JSONResponse

    api = FastAPI(title="SheetSage2 Music Transcription Worker API")

    async def _dict_get(key: str) -> Any:
        if not isinstance(jobs_dict, dict) and hasattr(jobs_dict, "get") and hasattr(jobs_dict.get, "aio"):
            return await jobs_dict.get.aio(key)
        return jobs_dict.get(key)

    async def _dict_put(key: str, value: Any) -> None:
        if not isinstance(jobs_dict, dict) and hasattr(jobs_dict, "put") and hasattr(jobs_dict.put, "aio"):
            await jobs_dict.put.aio(key, value)
            return
        jobs_dict[key] = value

    async def _vol_commit() -> None:
        try:
            if isinstance(weights_vol, modal.Volume) and hasattr(weights_vol.commit, "aio"):
                await weights_vol.commit.aio()
            else:
                weights_vol.commit()
        except Exception:
            pass

    async def _vol_reload() -> None:
        try:
            if isinstance(weights_vol, modal.Volume) and hasattr(weights_vol.reload, "aio"):
                await weights_vol.reload.aio()
            else:
                weights_vol.reload()
        except Exception:
            pass

    async def _spawn_worker(job_id: str, spec: Dict[str, Any]) -> None:
        worker_inst = SheetSage2Worker()
        spawn_fn = worker_inst.transcribe_job.spawn
        if type(spawn_fn).__module__.startswith("modal") and hasattr(spawn_fn, "aio"):
            await spawn_fn.aio(job_id, spec)
        else:
            spawn_fn(job_id, spec)

    def validate_job_id(job_id: str) -> str:
        clean = str(job_id or "").strip()
        if not JOB_ID_RE.fullmatch(clean):
            raise HTTPException(status_code=400, detail={"code": "invalid_request", "message": "Invalid job_id"})
        return clean

    @api.get("/health")
    async def health(authorization: Optional[str] = Header(default=None)):
        return {
            "ok": True,
            "status": "ok",
            "service": APP_NAME,
            "model": PUBLIC_MODEL_ID,
            "gpu_awakened": False,
            "gpu_spec": GPU_SPEC,
            "worker_cpu": WORKER_CPU,
            "worker_memory_mib": WORKER_MEMORY_MIB,
            "gpu_snapshot_enabled": ENABLE_GPU_SNAPSHOT,
            "commercial_use_allowed": COMMERCIAL_USE_ALLOWED,
            "access_mode": DEFAULT_ACCESS_MODE,
        }

    @api.get("/v1/models")
    async def list_models(authorization: Optional[str] = Header(default=None)):
        return {
            "object": "list",
            "data": [
                {
                    "id": PUBLIC_MODEL_ID,
                    "object": "model",
                    "owned_by": "m-a-p",
                    "capabilities": {
                        "music_transcription": {
                            "input_types": ["upload", "asset"],
                            "audio_formats": ["wav", "flac", "mp3"],
                            "max_upload_bytes": MAX_UPLOAD_BYTES,
                            "min_duration_ms": MIN_DURATION_MS,
                            "max_duration_ms": MAX_DURATION_MS,
                            "output_formats": list(KNOWN_OUTPUT_FORMATS),
                            "default_output_formats": list(KNOWN_OUTPUT_FORMATS),
                        }
                    },
                }
            ],
        }

    @api.post("/v1/audio/music/transcriptions")
    async def create_transcription(
        file: UploadFile = File(...),
        model: str = Form(default=PUBLIC_MODEL_ID),
        output_formats: Optional[str] = Form(default=None),
        authorization: Optional[str] = Header(default=None),
    ):
        try:
            selected_formats = normalize_output_formats(output_formats)
        except ValueError as exc:
            raise HTTPException(status_code=400, detail={"code": "unsupported_output_format", "message": str(exc)}) from exc

        job_id = f"ss2_{secrets.token_hex(12)}"
        inputs_root = Path(INPUTS_DIR)
        inputs_root.mkdir(parents=True, exist_ok=True)
        tmp_path = inputs_root / f"{job_id}.part"
        total = 0
        head = bytearray()
        try:
            with tmp_path.open("wb") as out_f:
                while True:
                    chunk = await file.read(1 << 20)
                    if not chunk:
                        break
                    total += len(chunk)
                    if total > MAX_UPLOAD_BYTES:
                        raise HTTPException(status_code=413, detail={"code": "file_too_large", "message": "audio file exceeds 128 MiB limit"})
                    if len(head) < 4096:
                        head.extend(chunk[: 4096 - len(head)])
                    out_f.write(chunk)
            if total == 0:
                raise HTTPException(status_code=422, detail={"code": "audio_decode_failed", "message": "empty audio upload"})
            detected = detect_audio_magic(bytes(head))
            if detected is None:
                raise HTTPException(status_code=415, detail={"code": "unsupported_audio_format", "message": "expected wav, flac, or mp3"})
            _, ext = detected
            final_input = inputs_root / f"{job_id}{ext}"
            tmp_path.rename(final_input)
        except HTTPException:
            _cleanup_path(tmp_path)
            raise
        except Exception as exc:
            _cleanup_path(tmp_path)
            raise HTTPException(status_code=500, detail={"code": "transcription_failed", "message": "upload failed"}) from exc

        await _vol_commit()

        rec: Dict[str, Any] = {
            "id": job_id,
            "object": "audio.music.transcription",
            "model": PUBLIC_MODEL_ID,
            "status": "queued",
            "created_at": int(time.time()),
            "input_path": str(final_input),
            "output_formats": selected_formats,
        }
        await _dict_put(job_id, rec)
        await _spawn_worker(
            job_id,
            {"input_path": str(final_input), "output_formats": selected_formats},
        )
        return JSONResponse(status_code=202, content=_format_job(rec))

    @api.get("/v1/audio/music/transcriptions/{job_id}")
    async def get_transcription(job_id: str, authorization: Optional[str] = Header(default=None)):
        clean_id = validate_job_id(job_id)
        rec = await _dict_get(clean_id)
        if not isinstance(rec, dict):
            raise HTTPException(status_code=404, detail={"code": "not_found", "message": "Transcription job not found"})
        return _format_job(rec)

    @api.get("/v1/audio/music/transcriptions/{job_id}/outputs/{kind}")
    async def get_transcription_output(job_id: str, kind: str, authorization: Optional[str] = Header(default=None)):
        clean_id = validate_job_id(job_id)
        if kind not in OUTPUT_FILE_SPECS:
            raise HTTPException(status_code=404, detail={"code": "not_found", "message": "Unknown output kind"})
        rec = await _dict_get(clean_id)
        if not isinstance(rec, dict) or rec.get("status") != "completed":
            raise HTTPException(status_code=404, detail={"code": "not_found", "message": "Transcription output not ready"})
        await _vol_reload()
        filename, media_type = OUTPUT_FILE_SPECS[kind]
        out_root = Path(OUTPUTS_DIR).resolve()
        file_path = (out_root / clean_id / filename).resolve()
        if not file_path.is_relative_to(out_root) or not file_path.is_file():
            raise HTTPException(status_code=404, detail={"code": "not_found", "message": "Output file missing"})
        return FileResponse(path=str(file_path), media_type=media_type, filename=f"{clean_id}-{filename}")

    async def _cancel(job_id: str) -> Dict[str, Any]:
        clean_id = validate_job_id(job_id)
        rec = await _dict_get(clean_id)
        if not isinstance(rec, dict):
            raise HTTPException(status_code=404, detail={"code": "not_found", "message": "Transcription job not found"})
        if rec.get("status") == "queued":
            rec["status"] = "cancelled"
            rec["completed_at"] = int(time.time())
            await _dict_put(clean_id, rec)
            _cleanup_path(rec.get("input_path"))
            await _vol_commit()
        return _format_job(rec)

    @api.post("/v1/audio/music/transcriptions/{job_id}/cancel")
    async def cancel_post(job_id: str, authorization: Optional[str] = Header(default=None)):
        return await _cancel(job_id)

    @api.delete("/v1/audio/music/transcriptions/{job_id}")
    async def cancel_delete(job_id: str, authorization: Optional[str] = Header(default=None)):
        return await _cancel(job_id)

    return api
