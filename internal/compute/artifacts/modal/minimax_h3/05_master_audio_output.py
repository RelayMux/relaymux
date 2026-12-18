def _master_audio_output(mp4_path: Path, has_speech: bool = False) -> Dict[str, Any]:
    """W3: Gentle lossless-video broadcast audio mastering with speech-safe harsh-hiss guard."""
    t0 = time.perf_counter()
    try:
        before = _analyze_audio_spectrum(mp4_path)
    except Exception as exc:
        return {"mode": "probe_failed", "error": _sanitize_error_message(str(exc))}

    if not before.get("has_audio") or before.get("probe_error"):
        return {"mode": "no_audio", "before": before}

    hf4k = float(before.get("high_freq_ratio_4k") or 0.0)
    flat = float(before.get("spectral_flatness") or 0.0)
    rms_db = float(before.get("rms_dbfs") or -96.0)

    filters: List[str] = ["highpass=f=40"]
    if not has_speech and rms_db > -55.0:
        if hf4k >= 0.45 and flat >= 0.16:
            filters.extend(["highshelf=f=4200:t=q:w=0.7:g=-7", "lowpass=f=10500"])
            profile = "broadcast_deharsh_strong"
        elif hf4k >= 0.35 or (hf4k >= 0.28 and flat >= 0.14):
            filters.append("highshelf=f=5500:t=q:w=0.7:g=-5")
            profile = "broadcast_deharsh_gentle"
        else:
            profile = "broadcast_clean"
    else:
        profile = "broadcast_clean_speech" if has_speech else "broadcast_clean"

    # Transparent -1.5 dBTP ceiling limiter (level=disabled prevents auto-boosting quiet floors)
    filters.append("alimiter=limit=0.8414:level=disabled:attack=5:release=50")
    filter_chain = ",".join(filters)

    tmp_mp4 = mp4_path.with_suffix(f".mastered.{os.getpid()}.mp4")
    try:
        subprocess.run(
            [
                "ffmpeg",
                "-y",
                "-v",
                "error",
                "-i",
                str(mp4_path),
                "-c:v",
                "copy",
                "-c:a",
                "aac",
                "-b:a",
                "192k",
                "-ar",
                "32000",
                "-af",
                filter_chain,
                "-movflags",
                "+faststart",
                str(tmp_mp4),
            ],
            check=True,
            capture_output=True,
            timeout=60,
        )
        if not tmp_mp4.is_file() or tmp_mp4.stat().st_size == 0:
            raise RuntimeError("Audio mastering produced empty MP4")
        os.replace(tmp_mp4, mp4_path)
    except Exception as exc:
        tmp_mp4.unlink(missing_ok=True)
        print(f"[minimax-h3] Audio mastering skipped due to error: {_sanitize_error_message(str(exc))}", flush=True)
        return {
            "mode": "mastering_fallback",
            "profile": profile,
            "filter_chain": filter_chain,
            "before": before,
            "error": _sanitize_error_message(str(exc)),
            "elapsed_ms": round((time.perf_counter() - t0) * 1000.0, 1),
        }

    try:
        after = _analyze_audio_spectrum(mp4_path)
    except Exception:
        after = None

    return {
        "mode": profile,
        "has_speech": has_speech,
        "filter_chain": filter_chain,
        "before": before,
        "after": after,
        "elapsed_ms": round((time.perf_counter() - t0) * 1000.0, 1),
    }


# ---------------------------------------------------------------------------
# Tier-2 GPU Worker (MiniMaxH3Worker)
# ---------------------------------------------------------------------------


@app.cls(
    image=gpu_image,
    gpu=GPU_SPEC,
    cpu=WORKER_CPU_CORES,
    memory=WORKER_MEMORY_MIB,
    volumes={"/models": weights_vol},
    secrets=_RUNTIME_SECRETS,
    scaledown_window=SCALEDOWN_WINDOW,
    timeout=1800,
    enable_memory_snapshot=ENABLE_GPU_SNAPSHOT,
    experimental_options={"enable_gpu_snapshot": ENABLE_GPU_SNAPSHOT},
    max_containers=5,
)
@modal.concurrent(max_inputs=1)
class MiniMaxH3Worker:
    @modal.enter(snap=ENABLE_GPU_SNAPSHOT)
    def start_engine(self) -> None:
        weights_vol.reload()
        base_dir = Path(BASE_MODEL_DIR)
        hybrid_dir = Path(HYBRID_MODEL_DIR)
        te_missing = (
            TEXT_ENCODER_MODE == "nvfp4_awq"
            and not (Path(NVFP4_TE_DIR) / NVFP4_TE_FILENAME).is_file()
        )
        tier_lora = _TIER_CFG.get("lora_cfg")
        lora_missing = bool(tier_lora) and not (Path(tier_lora["dir"]) / tier_lora["weight_name"]).is_file()
        if (
            not (base_dir / "Ref2VA" / "model_index.json").is_file()
            or not _is_hybrid_ready(hybrid_dir)
            or te_missing
            or lora_missing
        ):
            print("[minimax-h3] Volume weights incomplete on cold start; running weight bootstrap...", flush=True)
            _ensure_weights_and_hybrid_ready()

        os.makedirs(OUTPUTS_DIR, exist_ok=True)
        profile, cap, gpu_name = _detect_attention_profile()
        self.attention_profile = profile
        self.gpu_capability = f"{cap[0]}.{cap[1]}"
        self.gpu_name = gpu_name
        print(
            f"[minimax-h3] Launching SGLang Hybrid b25-49 tier={H3_TIER} te={TEXT_ENCODER_MODE} "
            f"lora={bool(tier_lora)} cache_dit={TIER_ENABLE_CACHE_DIT} on {gpu_name} "
            f"(SM {cap[0]}.{cap[1]}, profile={profile}, snap={ENABLE_GPU_SNAPSHOT})...",
            flush=True,
        )
        self.sglang_proc, self.sglang_log_fh, self.served_model_id, self.enter_load_s = _start_local_sglang(
            attention_profile=profile,
            enable_lora=bool(tier_lora),
            port=SGLANG_PORT,
        )
        self._cold_start_pending = True
        print(
            f"[minimax-h3] Worker READY in {self.enter_load_s:.2f}s (tier={H3_TIER}, model={self.served_model_id}, profile={profile})",
            flush=True,
        )

    @modal.enter(snap=False)
    def post_snapshot_restore(self) -> None:
        if not ENABLE_GPU_SNAPSHOT:
            return
        t0 = time.perf_counter()
        weights_vol.reload()
        # Verify SGLang child survived GPU snapshot restore; auto-recover if needed
        alive = False
        try:
            with urllib.request.urlopen(f"{SGLANG_BASE_URL}/v1/models", timeout=5.0) as resp:
                alive = resp.status == 200
        except Exception:
            alive = False
        if not alive:
            print("[minimax-h3] SGLang not reachable after snapshot restore; restarting local SGLang...", flush=True)
            _stop_local_sglang(getattr(self, "sglang_proc", None), getattr(self, "sglang_log_fh", None))
            self.sglang_proc, self.sglang_log_fh, self.served_model_id, self.enter_load_s = _start_local_sglang(
                attention_profile=getattr(self, "attention_profile", "sage_fp8"),
                enable_lora=bool(_TIER_CFG.get("lora_cfg")),
                port=SGLANG_PORT,
            )
        else:
            self.enter_load_s = round(time.perf_counter() - t0, 3)
            print(f"[minimax-h3] GPU Snapshot restored cleanly in {self.enter_load_s:.2f}s", flush=True)
        self._cold_start_pending = True

    @modal.exit()
    def stop_engine(self) -> None:
        _stop_local_sglang(getattr(self, "sglang_proc", None), getattr(self, "sglang_log_fh", None))

    @modal.method()
    def generate(self, job_id: str, spec: Dict[str, Any]) -> Dict[str, Any]:
        rec = jobs_dict.get(job_id) or {
            "id": job_id,
            "object": "video",
            "model": PUBLIC_MODEL_ID,
            "seconds": str(spec.get("seconds", 5)),
            "resolution": f"{spec.get('short_edge', 768)}p",
            "aspect_ratio": str(spec.get("aspect_ratio", "16:9")),
            "created_at": int(time.time()),
        }
        if rec.get("status") == "cancelled":
            return rec

        cold_s = float(getattr(self, "enter_load_s", 0.0)) if getattr(self, "_cold_start_pending", False) else 0.0
        self._cold_start_pending = False

        rec["status"] = "in_progress"
        rec["progress"] = 5
        rec["started_at"] = int(time.time())
        jobs_dict[job_id] = rec

        in_dir = Path(f"/tmp/h3_in_{job_id}")
        staged_dir = Path(INPUTS_DIR) / job_id
        out_mp4 = Path(OUTPUTS_DIR) / f"{job_id}.mp4"

        def _update_prog(pct: int) -> None:
            cur = jobs_dict.get(job_id)
            if isinstance(cur, dict) and cur.get("status") == "in_progress":
                cur["progress"] = max(int(cur.get("progress", 5)), min(95, int(pct)))
                jobs_dict[job_id] = cur

        try:
            has_volume_inputs = any(
                str(c.get("src") or "").startswith("volume://") for c in (spec.get("raw_conditions") or [])
            )
            if spec.get("uses_staged_inputs") or has_volume_inputs:
                weights_vol.reload()

            conditions: List[Dict[str, Any]] = []
            ref_video_counter = 0
            silent_ref_video_indices: List[int] = []
            for idx, item in enumerate(spec.get("raw_conditions") or [], 1):
                ctype = str(item.get("type") or "image").lower()
                role = str(item.get("role") or "reference").lower()
                src = str(item.get("src") or "")
                local_file = materialize_reference(src, in_dir, f"{idx:02d}_{ctype}_{role}", ctype)
                if ctype == "video" and role == "reference":
                    ref_video_counter += 1
                    if _probe_file_has_audio(local_file) is False:
                        silent_ref_video_indices.append(ref_video_counter)
                cond_entry: Dict[str, Any] = {
                    "type": ctype,
                    "uri": f"file://{local_file.as_posix()}",
                    "role": role,
                }
                if item.get("frame_index") is not None:
                    cond_entry["frame_index"] = int(item["frame_index"])
                conditions.append(cond_entry)

            final_prompt = str(spec["prompt"])
            raw_prompt = str(spec.get("raw_prompt") or final_prompt)
            prompt_source = str(spec.get("prompt_source") or "unknown")
            if spec.get("prompt_deferred"):
                ctx = build_reference_context(
                    task=str(spec["task"]),
                    duration_s=int(spec["seconds"]),
                    conditions=list(spec.get("raw_conditions") or []),
                    silent_ref_video_indices=tuple(silent_ref_video_indices),
                )
                final_prompt, prompt_source = expand_or_structure_h3_prompt(
                    raw_prompt=raw_prompt,
                    requested_mode=spec.get("prompt_expansion_mode"),
                    ctx=ctx,
                )

            generate_audio = _parse_bool_flag(spec.get("generate_audio"), default=True)
            steps_used = _resolve_tier_steps(spec.get("num_inference_steps"))

            sglang_body: Dict[str, Any] = {
                "model": self.served_model_id,
                "task": str(spec["task"]),
                "prompt": final_prompt,
                "seconds": int(spec["seconds"]),
                "target": {
                    "short_edge": int(spec["short_edge"]),
                    "aspect_ratio": str(spec["aspect_ratio"]),
                    "duration_seconds": int(spec["seconds"]),
                },
                "num_inference_steps": steps_used,
                "flow_shift": float(spec.get("flow_shift", 12.0)),
                "audio_flow_shift": float(spec.get("audio_flow_shift", 3.0)),
                "output_compression": OUTPUT_COMPRESSION,
                "x264_preset": X264_PRESET,
                "num_outputs_per_prompt": 1,
            }
            if TIER_ENABLE_CACHE_DIT:
                sglang_body["enable_cache_dit"] = True
                if TIER_CACHE_DIT_PARAMS:
                    sglang_body["cache_dit_params"] = dict(TIER_CACHE_DIT_PARAMS)
            if conditions:
                sglang_body["conditions"] = conditions
            if spec["task"] == "ref2va" or any(c.get("role") == "reference" for c in conditions):
                sglang_body["reference_resize_mode"] = str(spec.get("reference_resize_mode") or "match")
            if spec.get("seed") is not None:
                sglang_body["seed"] = int(spec["seed"])

            _update_prog(10)
            elapsed = _submit_and_poll_sglang(
                sglang_url=SGLANG_BASE_URL,
                body=sglang_body,
                out_mp4=out_mp4,
                timeout_s=1600,
                on_progress=_update_prog,
            )

            if not generate_audio:
                audio_qa = _strip_audio_lossless(out_mp4)
            else:
                num_ref_audios = sum(
                    1
                    for c in (spec.get("raw_conditions") or [])
                    if str(c.get("type") or "").lower() == "audio"
                    and str(c.get("role") or "reference").lower() == "reference"
                )
                has_speech = _prompt_has_speech(raw_prompt, final_prompt, num_ref_audios=num_ref_audios)
                audio_qa = _master_audio_output(out_mp4, has_speech=has_speech)

            video_bitrate_kbps = _probe_video_bitrate_kbps(out_mp4)
            weights_vol.commit()
            container_rate = compute_modal_container_rate_per_sec_usd()
            true_cost_usd = compute_modal_container_cost_usd(elapsed)
            true_cost_with_cold_usd = compute_modal_container_cost_usd(elapsed + cold_s)
            rec = jobs_dict.get(job_id) or rec
            rec.update(
                {
                    "status": "completed",
                    "progress": 100,
                    "completed_at": int(time.time()),
                    "video_url": f"/v1/videos/{job_id}/content",
                    "usage": {
                        "duration_seconds": int(spec["seconds"]),
                        "gpu_seconds": round(elapsed, 3),
                        "cold_start_seconds": round(cold_s, 3),
                        "gpu_cost_usd": round(elapsed * RTX_PRO_6000_COST_PER_SEC_USD, 6),
                        "container_cost_per_sec_usd": container_rate,
                        "true_container_cost_usd": true_cost_usd,
                        "true_container_cost_with_cold_usd": true_cost_with_cold_usd,
                        "worker_cpu_cores": WORKER_CPU_CORES,
                        "worker_memory_gib": round(WORKER_MEMORY_GIB, 2),
                        "tier": H3_TIER,
                        "text_encoder_mode": TEXT_ENCODER_MODE,
                        "cache_dit_enabled": TIER_ENABLE_CACHE_DIT,
                        "num_inference_steps": steps_used,
                        "output_compression": OUTPUT_COMPRESSION,
                        "video_bitrate_kbps": video_bitrate_kbps,
                        "generate_audio": generate_audio,
                        "prompt_source": prompt_source,
                        "silent_ref_videos": silent_ref_video_indices,
                        "audio_qa": audio_qa,
                    },
                    "error": None,
                }
            )
            jobs_dict[job_id] = rec
            print(
                f"[minimax-h3] job={job_id} task={spec['task']} {spec['short_edge']}p {spec['seconds']}s "
                f"steps={steps_used} crf_comp={OUTPUT_COMPRESSION} vbr={video_bitrate_kbps}kbps "
                f"audio={generate_audio} prompt_source={prompt_source} "
                f"silent_refs={silent_ref_video_indices} audio_mode={audio_qa.get('mode')} "
                f"done in {elapsed:.2f}s (cold={cold_s:.2f}s)",
                flush=True,
            )
            return rec
        except Exception as exc:
            safe_err = _sanitize_error_message(str(exc))
            rec = jobs_dict.get(job_id) or rec
            rec.update(
                {
                    "status": "failed",
                    "completed_at": int(time.time()),
                    "error": {"message": safe_err},
                }
            )
            jobs_dict[job_id] = rec
            print(f"[minimax-h3] job={job_id} FAILED: {safe_err}", flush=True)
            return rec
        finally:
            shutil.rmtree(in_dir, ignore_errors=True)
            vol_dirty = False
            if staged_dir.exists():
                shutil.rmtree(staged_dir, ignore_errors=True)
                vol_dirty = True
            for c in spec.get("raw_conditions") or []:
                if cleanup_uploaded_volume_input(str(c.get("src") or "")):
                    vol_dirty = True
            if vol_dirty:
                try:
                    weights_vol.commit()
                except Exception:
                    pass


# ---------------------------------------------------------------------------
# Request Parsing & Validation Helpers (Shared with Tier-1 CPU FastAPI)
# ---------------------------------------------------------------------------


def _resolve_tier_steps(
    raw: Any,
    *,
    default_steps: int = TIER_DEFAULT_STEPS,
    min_steps: int = TIER_MIN_STEPS,
    max_steps: int = TIER_MAX_STEPS,
    lock_tier_steps: bool = LOCK_TIER_STEPS,
) -> int:
    if raw is None or raw == "":
        return int(default_steps)
    if isinstance(raw, bool):
        raise ValueError("num_inference_steps must be an integer between 1 and 50")
    try:
        val = int(raw)
    except Exception as exc:
        raise ValueError("num_inference_steps must be an integer between 1 and 50") from exc
    if val < 1 or val > 50:
        raise ValueError("num_inference_steps must be between 1 and 50")
    if lock_tier_steps:
        return int(default_steps)
    if val < min_steps or val > max_steps:
        return int(default_steps)
    return val


def _parse_seconds(raw: Any, default_s: int = 5) -> int:
    if raw is None or raw == "":
        return default_s
    if isinstance(raw, bool):
        raise ValueError("seconds/duration must be a number between 4 and 15")
    try:
        val = int(round(float(str(raw).strip())))
    except Exception as exc:
        raise ValueError("seconds/duration must be a number between 4 and 15") from exc
    if val < 4 or val > 15:
        raise ValueError(f"seconds/duration must be between 4 and 15 (got {val})")
    return val


def _parse_short_edge(raw: Any, default_edge: int = 768) -> int:
    if raw is None or raw == "":
        return default_edge
    if isinstance(raw, bool):
        raise ValueError("Unsupported resolution; expected 480p, 768p, 1080p, or 2k")
    if isinstance(raw, (int, float)):
        val = int(raw)
        if val in (480, 768, 1080, 1440):
            return val
        raise ValueError(f"Unsupported resolution {raw}; expected 480p, 768p, 1080p, or 2k")
    txt = str(raw).strip().lower()
    if txt in ("480p", "480", "854x480", "480x854", "864x480", "480x864"):
        return 480
    if txt in ("768p", "768", "1344x768", "768x1344", "1366x768", "768x1366", "1376x768", "768x1376"):
        return 768
    if txt in ("1080p", "1080", "fhd", "1920x1080", "1080x1920", "1890x1080", "1080x1890"):
        return 1080
    if txt in ("2k", "1440p", "1440", "qhd", "2560x1440", "1440x2560", "2520x1440", "1440x2520"):
        return 1440
    if "x" in txt:
        parts = txt.split("x", 1)
        if parts[0].isdigit() and parts[1].isdigit():
            edge = min(int(parts[0]), int(parts[1]))
            if edge in (480, 768, 1080, 1440):
                return edge
    raise ValueError(f"Unsupported resolution '{raw}'; expected 480p, 768p, 1080p, or 2k")


def _resolution_label_from_short_edge(short_edge: int) -> str:
    if int(short_edge) == 1440:
        return "2k"
    return f"{int(short_edge)}p"


def _resolve_flashvsr_target(short_edge: int) -> Optional[Tuple[int, int, str]]:
    edge = int(short_edge)
    if edge == 1080:
        return (1080, 1920, "1080p")
    if edge == 1440:
        return (1440, 2560, "2k")
    return None


def _normalize_upscale_mode(raw: Any, default_mode: str = FLASHVSR_DEFAULT_MODE) -> str:
    txt = str(raw or "").strip().lower()
    mapping = {
        "turbo": "turbo",
        "standard": "turbo",
        "fast": "turbo",
        "default": "turbo",
        "base": "base",
        "pro": "base",
        "quality": "base",
        "sharp": "base",
    }
    if not txt:
        return mapping.get(str(default_mode or "turbo").strip().lower(), "turbo")
    return mapping.get(txt, "turbo")
