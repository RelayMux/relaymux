def _run_h3_flashvsr_pipeline(
    job_id: str,
    spec: Dict[str, Any],
    *,
    h3_generate_fn: Optional[Callable[[str, Dict[str, Any]], Dict[str, Any]]] = None,
    flashvsr_upscale_fn: Optional[Callable[[str, Dict[str, Any]], Dict[str, Any]]] = None,
    jobs_store: Any = None,
    volume: Any = None,
    outputs_dir: str = OUTPUTS_DIR,
    flashvsr_outputs_dir: str = FLASHVSR_OUTPUTS_DIR,
) -> Dict[str, Any]:
    """Pure-CPU sequential orchestrator: MiniMax-H3 768p -> shared volume:// -> FlashVSR+ 1080p/2K.

    Ensures zero GPU overlap: H3 RTX-PRO-6000 releases completely before FlashVSR+ L40S starts.
    """
    store = jobs_dict if jobs_store is None else jobs_store
    vol = weights_vol if volume is None else volume

    target_edge = int(spec.get("target_short_edge") or spec.get("short_edge") or 1080)
    target_cfg = _resolve_flashvsr_target(target_edge)
    if target_cfg is None:
        raise ValueError(f"Unsupported two-stage upscale target short_edge={target_edge}")
    target_short, max_long, res_label = target_cfg

    rec = store.get(job_id) or {
        "id": job_id,
        "object": "video",
        "model": PUBLIC_MODEL_ID,
        "seconds": str(spec.get("seconds", 5)),
        "resolution": res_label,
        "aspect_ratio": str(spec.get("aspect_ratio", "16:9")),
        "created_at": int(time.time()),
    }
    if rec.get("status") == "cancelled":
        return rec

    rec["status"] = "in_progress"
    rec["progress"] = max(int(rec.get("progress") or 0), 5)
    rec["started_at"] = int(time.time())
    store[job_id] = rec

    stage1_job_id = f"{job_id}_s1_768p"
    stage2_job_id = f"{job_id}_s2_{res_label}"
    stage1_spec = dict(spec)
    stage1_spec["short_edge"] = 768
    stage1_spec["target_short_edge"] = 768

    stage1_mp4 = Path(outputs_dir) / f"{stage1_job_id}.mp4"
    stage2_mp4 = Path(flashvsr_outputs_dir) / f"{stage2_job_id}.mp4"
    final_mp4 = Path(outputs_dir) / f"{job_id}.mp4"

    try:
        # Stage 1: Generate native 768p on H3 RTX-PRO-6000; GPU releases immediately on return.
        if h3_generate_fn is None:
            h3_generate_fn = MiniMaxH3Worker().generate.remote
        s1_rec = h3_generate_fn(stage1_job_id, stage1_spec)
        if not isinstance(s1_rec, dict) or s1_rec.get("status") != "completed":
            err_msg = (
                (s1_rec.get("error") or {}).get("message")
                if isinstance(s1_rec, dict) and isinstance(s1_rec.get("error"), dict)
                else str((s1_rec or {}).get("error") if isinstance(s1_rec, dict) else "Stage 1 H3 generation failed")
            )
            raise RuntimeError(f"Stage 1 (H3 768p) failed: {err_msg}")

        cur = store.get(job_id)
        if isinstance(cur, dict) and cur.get("status") == "cancelled":
            return cur

        rec = cur if isinstance(cur, dict) else rec
        rec["status"] = "in_progress"
        rec["progress"] = 65
        store[job_id] = rec

        # Stage 2: Zero-copy volume:// handoff to FlashVSR+ L40S worker.
        upscale_mode = _normalize_upscale_mode(spec.get("upscale_mode") or spec.get("quality"))
        color_correction = str(spec.get("color_correction") or "wavelet").strip().lower()
        if color_correction not in ("wavelet", "none"):
            color_correction = "wavelet"
        decode_every = int(spec.get("decode_every") or 16)
        upscale_spec: Dict[str, Any] = {
            "video_src": f"volume://minimax-h3-outputs/{stage1_job_id}.mp4",
            "uses_staged_inputs": False,
            "seconds": int(spec.get("seconds", 5)),
            "target_short": target_short,
            "max_long": max_long,
            "resolution_label": res_label,
            "mode": upscale_mode,
            "color_correction": color_correction,
            "decode_every": decode_every,
            "seed": int(spec["seed"]) if spec.get("seed") is not None else 1,
            "output_upload_urls": None,
        }
        if flashvsr_upscale_fn is None:
            flashvsr_cls = modal.Cls.from_name(FLASHVSR_APP_NAME, "FlashVSRVideoWorker")
            flashvsr_upscale_fn = flashvsr_cls().upscale_video.remote

        s2_rec = flashvsr_upscale_fn(stage2_job_id, upscale_spec)
        if not isinstance(s2_rec, dict) or s2_rec.get("status") != "completed":
            err_msg = (
                (s2_rec.get("error") or {}).get("message")
                if isinstance(s2_rec, dict) and isinstance(s2_rec.get("error"), dict)
                else str((s2_rec or {}).get("error") if isinstance(s2_rec, dict) else "Stage 2 FlashVSR+ upscale failed")
            )
            raise RuntimeError(f"Stage 2 (FlashVSR+ {res_label}) failed: {err_msg}")

        vol.reload()
        if not stage2_mp4.is_file():
            raise RuntimeError(f"Stage 2 output missing in shared volume: {stage2_mp4.name}")
        Path(outputs_dir).mkdir(parents=True, exist_ok=True)
        shutil.move(str(stage2_mp4), str(final_mp4))
        if stage1_mp4.exists():
            stage1_mp4.unlink(missing_ok=True)
        vol.commit()

        h3_usage = s1_rec.get("usage") if isinstance(s1_rec.get("usage"), dict) else {}
        up_usage = s2_rec.get("usage") if isinstance(s2_rec.get("usage"), dict) else {}
        h3_gpu_s = float(h3_usage.get("gpu_seconds") or 0.0)
        up_gpu_s = float(up_usage.get("gpu_seconds") or 0.0)
        h3_cold_s = float(h3_usage.get("cold_start_seconds") or 0.0)
        up_cold_s = float(up_usage.get("cold_start_seconds") or 0.0)
        h3_cost_usd = float(
            h3_usage.get("true_container_cost_usd")
            if h3_usage.get("true_container_cost_usd") is not None
            else compute_modal_container_cost_usd(h3_gpu_s)
        )
        up_cost_usd = float(
            up_usage.get("true_container_cost_usd")
            if up_usage.get("true_container_cost_usd") is not None
            else compute_modal_container_cost_usd(
                up_gpu_s,
                gpu_cost_per_sec_usd=FLASHVSR_L40S_COST_PER_SEC_USD,
                cpu_cores=FLASHVSR_WORKER_CPU_CORES,
                memory_gib=FLASHVSR_WORKER_MEMORY_GIB,
            )
        )
        total_cost_usd = round(h3_cost_usd + up_cost_usd, 6)

        rec = store.get(job_id) or rec
        rec.update(
            {
                "status": "completed",
                "progress": 100,
                "resolution": res_label,
                "completed_at": int(time.time()),
                "video_url": f"/v1/videos/{job_id}/content",
                "usage": {
                    **h3_usage,
                    "duration_seconds": int(spec.get("seconds", 5)),
                    "gpu_seconds": round(h3_gpu_s + up_gpu_s, 3),
                    "h3_gpu_seconds": round(h3_gpu_s, 3),
                    "upscale_gpu_seconds": round(up_gpu_s, 3),
                    "cold_start_seconds": round(h3_cold_s + up_cold_s, 3),
                    "h3_cold_start_seconds": round(h3_cold_s, 3),
                    "upscale_cold_start_seconds": round(up_cold_s, 3),
                    "h3_container_cost_usd": round(h3_cost_usd, 6),
                    "upscale_container_cost_usd": round(up_cost_usd, 6),
                    "true_container_cost_usd": total_cost_usd,
                    "upstream_cost_usd": total_cost_usd,
                    "pipeline": "h3_768p_to_flashvsr_cpu_orchestrated",
                    "upscaler": "flashvsr-video",
                    "upscale_mode": upscale_mode,
                    "output_resolution": res_label,
                    "output_size": up_usage.get("output_size"),
                },
                "error": None,
            }
        )
        store[job_id] = rec
        print(
            f"[minimax-h3] job={job_id} 2-stage 768p->{res_label} ({upscale_mode}) complete: "
            f"h3={h3_gpu_s:.2f}s + flashvsr={up_gpu_s:.2f}s, cost=${total_cost_usd:.5f}",
            flush=True,
        )
        return rec
    except Exception as exc:
        safe_err = _sanitize_error_message(str(exc))
        rec = store.get(job_id) or rec
        rec.update(
            {
                "status": "failed",
                "completed_at": int(time.time()),
                "error": {"message": safe_err},
            }
        )
        store[job_id] = rec
        print(f"[minimax-h3] job={job_id} 2-stage FAILED: {safe_err}", flush=True)
        return rec
    finally:
        try:
            changed = False
            if stage1_mp4.exists():
                stage1_mp4.unlink(missing_ok=True)
                changed = True
            if stage2_mp4.exists():
                stage2_mp4.unlink(missing_ok=True)
                changed = True
            if changed:
                vol.commit()
        except Exception:
            pass
        try:
            if hasattr(store, "pop"):
                store.pop(stage1_job_id, None)
        except Exception:
            pass


@app.function(
    image=cpu_image,
    cpu=1.0,
    memory=1024,
    volumes={"/models": weights_vol},
    secrets=_RUNTIME_SECRETS,
    timeout=2400,
)
def orchestrate_h3_upscale(job_id: str, spec: Dict[str, Any]) -> Dict[str, Any]:
    return _run_h3_flashvsr_pipeline(job_id, spec)


def _parse_aspect_ratio(raw: Any, task: str) -> str:
    txt = str(raw or "").strip()
    if not txt or txt.lower() == "auto":
        return "auto" if task == "fl2va" and txt.lower() == "auto" else "16:9"
    if txt in ALLOWED_ASPECT_RATIOS:
        return txt
    if re.fullmatch(r"[1-9]\d*:[1-9]\d*", txt):
        return txt
    raise ValueError(f"Unsupported aspect_ratio '{txt}'")


def _extract_url_str(item: Any) -> str:
    if isinstance(item, str):
        return item.strip()
    if isinstance(item, dict):
        return str(item.get("url") or item.get("uri") or "").strip()
    raise ValueError("Invalid media reference item")


def _validate_and_collect_conditions(payload: Dict[str, Any]) -> Tuple[List[Dict[str, Any]], str]:
    raw_conditions: List[Dict[str, Any]] = []

    def add_item(raw_src: Any, media_type: str, role: str, frame_index: Optional[int] = None) -> None:
        src = _extract_url_str(raw_src)
        if not src:
            raise ValueError(f"Empty {media_type} reference URL")
        clean_type = str(media_type or "").strip().lower()
        clean_role = str(role or "").strip().lower()
        if clean_type not in ("image", "video", "audio"):
            raise ValueError(f"Unsupported reference media type: {clean_type}")
        if clean_role not in ("reference", "keyframe"):
            raise ValueError(f"Unsupported reference role: {clean_role}")
        if src.lower().startswith("file://"):
            raise ValueError("Direct file:// URIs are not permitted")
        if src.startswith("volume://"):
            resolve_volume_input_uri(src)
        else:
            m = DATA_URI_RE.match(src)
            if m:
                b64_part = re.sub(r"\s+", "", m.group(2))
                est_bytes = (len(b64_part) * 3) // 4
                if est_bytes <= 0 or est_bytes > MAX_INPUT_BYTES:
                    raise ValueError(f"Inline data URI exceeds max size ({MAX_INPUT_BYTES} bytes)")
                try:
                    base64.b64decode(b64_part[:64] + ("=" * ((4 - len(b64_part[:64]) % 4) % 4)), validate=False)
                except Exception as exc:
                    raise ValueError(f"Invalid base64 data URI: {exc}") from exc
            else:
                validate_remote_url(src)

        entry: Dict[str, Any] = {"type": clean_type, "role": clean_role, "src": src}
        if frame_index is not None:
            entry["frame_index"] = int(frame_index)
        raw_conditions.append(entry)

    first = payload.get("first_frame_url") or payload.get("image_url")
    last = payload.get("last_frame_url") or payload.get("end_image_url")
    if first:
        add_item(first, "image", "keyframe", frame_index=0)
    if last:
        add_item(last, "image", "keyframe", frame_index=-1)

    for u in payload.get("reference_image_urls") or []:
        add_item(u, "image", "reference")
    for u in payload.get("reference_video_urls") or []:
        add_item(u, "video", "reference")
    for u in payload.get("reference_audio_urls") or []:
        add_item(u, "audio", "reference")

    if isinstance(payload.get("reference_conditions"), list):
        for item in payload["reference_conditions"]:
            if isinstance(item, dict) and (item.get("url") or item.get("uri")):
                add_item(
                    item.get("url") or item.get("uri"),
                    str(item.get("type") or "image"),
                    str(item.get("role") or "reference"),
                    frame_index=item.get("frame_index"),
                )
    elif isinstance(payload.get("conditions"), list) and not raw_conditions:
        for item in payload["conditions"]:
            if isinstance(item, dict) and (item.get("uri") or item.get("url")):
                add_item(
                    item.get("uri") or item.get("url"),
                    str(item.get("type") or "image"),
                    str(item.get("role") or "reference"),
                    frame_index=item.get("frame_index"),
                )

    if len(raw_conditions) > 16:
        raise ValueError(f"Too many reference assets ({len(raw_conditions)} > 16)")

    has_ref_media = any(c["role"] == "reference" for c in raw_conditions)
    has_keyframe = any(c["role"] == "keyframe" for c in raw_conditions)
    explicit_task = str(payload.get("task") or "").strip().lower()
    if explicit_task in ("t2va", "fl2va", "ref2va"):
        task = explicit_task
        if task == "fl2va" and has_ref_media:
            task = "ref2va"
        elif task == "fl2va" and not has_keyframe:
            raise ValueError("task 'fl2va' requires first_frame_url or last_frame_url")
        elif task == "ref2va" and not has_ref_media:
            raise ValueError("task 'ref2va' requires at least one reference asset")
    elif has_ref_media:
        task = "ref2va"
    elif has_keyframe:
        task = "fl2va"
    else:
        task = "t2va"

    return raw_conditions, task


def _format_job_response(rec: Dict[str, Any]) -> Dict[str, Any]:
    job_id = str(rec["id"])
    status = str(rec.get("status") or "queued")
    out: Dict[str, Any] = {
        "id": job_id,
        "object": "video",
        "model": PUBLIC_MODEL_ID,
        "status": status,
        "progress": int(rec.get("progress") or 0),
        "seconds": str(rec.get("seconds") or "5"),
        "resolution": str(rec.get("resolution") or "768p"),
        "aspect_ratio": str(rec.get("aspect_ratio") or "16:9"),
        "created_at": int(rec.get("created_at") or int(time.time())),
        "video_url": f"/v1/videos/{job_id}/content" if status == "completed" else None,
        "usage": rec.get("usage"),
        "error": rec.get("error"),
    }
    if rec.get("completed_at") is not None:
        out["completed_at"] = int(rec["completed_at"])
    return out
