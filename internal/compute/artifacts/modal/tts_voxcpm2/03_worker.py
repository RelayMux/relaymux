# ---------------------------------------------------------------------------
# Watchdog & Isolated GPU Worker (VoxCPM2 48kHz, HF_HUB_OFFLINE=1, Snapshot)
# ---------------------------------------------------------------------------


def _get_cuda_vram_mib() -> Tuple[float, float]:
    try:
        import torch

        if torch.cuda.is_available():
            return (
                torch.cuda.memory_allocated() / (1024.0 * 1024.0),
                torch.cuda.memory_reserved() / (1024.0 * 1024.0),
            )
    except Exception:
        pass
    return 0.0, 0.0


def _get_host_rss_gib() -> float:
    try:
        import psutil

        return psutil.Process(os.getpid()).memory_info().rss / (1024.0 ** 3)
    except Exception:
        return 0.0


class _InferenceWatchdog:
    def __init__(
        self,
        *,
        job_label: str,
        stage_getter: Callable[[], str],
        timeout_sec: int = INFERENCE_HARD_TIMEOUT_SEC,
        heartbeat_sec: float = HEARTBEAT_INTERVAL_SEC,
    ) -> None:
        self.job_label = job_label
        self.stage_getter = stage_getter
        self.timeout_sec = int(timeout_sec)
        self.heartbeat_sec = float(heartbeat_sec)
        self._stop_event = threading.Event()
        self._thread: Optional[threading.Thread] = None
        self._t0 = 0.0
        self._prev_handler = None
        self._alarm_armed = False

    def _on_alarm(self, _signum: int, _frame: Any) -> None:
        elapsed = time.perf_counter() - self._t0
        raise TimeoutError(
            f"VoxCPM2 hard fuse triggered after {elapsed:.1f}s "
            f"(limit={self.timeout_sec}s, stage={self.stage_getter()})"
        )

    def _heartbeat_loop(self) -> None:
        while not self._stop_event.wait(self.heartbeat_sec):
            elapsed = time.perf_counter() - self._t0
            v_alloc, v_res = _get_cuda_vram_mib()
            print(
                f"[voxcpm2][heartbeat] job={self.job_label} stage={self.stage_getter()} "
                f"elapsed={elapsed:.1f}s vram_alloc={v_alloc:.0f}MiB vram_res={v_res:.0f}MiB "
                f"host_rss={_get_host_rss_gib():.2f}GiB",
                flush=True,
            )

    def __enter__(self) -> "_InferenceWatchdog":
        self._t0 = time.perf_counter()
        if hasattr(signal, "SIGALRM") and threading.current_thread() is threading.main_thread():
            self._prev_handler = signal.signal(signal.SIGALRM, self._on_alarm)
            signal.alarm(self.timeout_sec)
            self._alarm_armed = True
        self._thread = threading.Thread(target=self._heartbeat_loop, daemon=True)
        self._thread.start()
        return self

    def __exit__(self, _exc_type: Any, _exc: Any, _tb: Any) -> None:
        self._stop_event.set()
        if self._alarm_armed:
            signal.alarm(0)
            if self._prev_handler is not None:
                signal.signal(signal.SIGALRM, self._prev_handler)
            self._alarm_armed = False
        if self._thread is not None:
            self._thread.join(timeout=1.0)


def synthesize_voxcpm2_chunks(
    model: Any,
    spec: Dict[str, Any],
    ref_wav_path: Optional[Path],
    tmp_dir: Path,
    stage: Dict[str, str],
    sample_rate: int = NATIVE_SAMPLE_RATE,
) -> Tuple[Any, int]:
    """Synthesize all text chunks, locking Chunk 0 as speaker anchor on multi-chunk pure VoiceDesign."""
    import soundfile as sf
    import torch

    chunks: List[str] = list(spec["chunks"])
    style = str(spec.get("sanitized_style") or "").strip()
    prompt_text = str(spec.get("prompt_text") or "").strip()
    cfg_val = float(spec.get("cfg_value", 2.0))
    steps = int(spec.get("inference_timesteps", 10))
    pause_ms = int(spec.get("pause_ms", 320))
    lock_timbre = bool(spec.get("lock_chunk_timbre", True))
    extra_gen_kwargs: Dict[str, Any] = {}
    if spec.get("normalize_text") is not None:
        extra_gen_kwargs["normalize"] = bool(spec["normalize_text"])
    if spec.get("retry_badcase") is not None:
        extra_gen_kwargs["retry_badcase"] = bool(spec["retry_badcase"])
    if spec.get("retry_badcase_max_times") is not None:
        extra_gen_kwargs["retry_badcase_max_times"] = int(spec["retry_badcase_max_times"])
    seed = spec.get("seed")
    sr = int(sample_rate)

    wav_arrays: List[Any] = []
    anchor_wav_path: Optional[Path] = ref_wav_path
    is_pure_design = ref_wav_path is None

    for idx, chunk_text in enumerate(chunks):
        stage["name"] = f"generate_{idx + 1}_of_{len(chunks)}"
        if seed is not None:
            chunk_seed = int(seed) + idx
            torch.manual_seed(chunk_seed)
            if torch.cuda.is_available():
                torch.cuda.manual_seed_all(chunk_seed)

        if is_pure_design and (idx == 0 or not lock_timbre):
            # Chunk 0 in pure VoiceDesign establishes the speaker timbre (or every chunk if lock_chunk_timbre=False).
            gen_text = f"({style}){chunk_text}" if style else chunk_text
            wav = model.generate(
                text=gen_text,
                cfg_value=cfg_val,
                inference_timesteps=steps,
                **extra_gen_kwargs,
            )
            # Lock Chunk 0's output as reference_wav_path for Chunks 1..N to prevent timbre drift.
            if idx == 0 and lock_timbre and len(chunks) > 1:
                anchor_wav_path = tmp_dir / "voice_design_anchor_chunk0.wav"
                sf.write(str(anchor_wav_path), wav, sr, subtype="PCM_16")
        elif prompt_text and ref_wav_path is not None and idx == 0:
            # Exact continuation cloning on Chunk 0 when caller provided reference transcript.
            wav = model.generate(
                text=chunk_text,
                prompt_wav_path=str(ref_wav_path),
                prompt_text=prompt_text,
                cfg_value=cfg_val,
                inference_timesteps=steps,
                **extra_gen_kwargs,
            )
        else:
            # Controllable or zero-shot cloning anchored on user ref (or Chunk-0 anchor).
            gen_text = f"({style}){chunk_text}" if style else chunk_text
            wav = model.generate(
                text=gen_text,
                reference_wav_path=str(anchor_wav_path) if anchor_wav_path is not None else None,
                cfg_value=cfg_val,
                inference_timesteps=steps,
                **extra_gen_kwargs,
            )
        wav_arrays.append(wav)

    stitched = concat_audio_chunks(wav_arrays, sample_rate=sr, pause_ms=pause_ms)
    return stitched, sr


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
class VoxCPM2Worker:
    @modal.enter(snap=ENABLE_GPU_SNAPSHOT)
    def start_engine(self) -> None:
        import torch
        from voxcpm import VoxCPM

        t0 = time.perf_counter()
        weights_vol.reload()
        os.makedirs(OUTPUTS_DIR, exist_ok=True)
        if not torch.cuda.is_available():
            raise RuntimeError("CUDA is unavailable in VoxCPM2Worker; refusing silent CPU fallback")

        verified = assert_weights_prepopulated(MODEL_DIR)
        props = torch.cuda.get_device_properties(0)
        self.gpu_name = str(props.name)
        self.total_vram_gib = round(props.total_memory / (1024.0 ** 3), 2)

        self.model = VoxCPM(
            verified["model_dir"],
            zipenhancer_model_path=None,
            enable_denoiser=False,
            optimize=VOXCPM2_OPTIMIZE,
            device="cuda",
        )
        self.sample_rate = int(getattr(self.model.tts_model, "sample_rate", NATIVE_SAMPLE_RATE))
        torch.cuda.synchronize()
        self.load_s = round(time.perf_counter() - t0, 3)
        self._cold_start_pending = True
        v_alloc, v_res = _get_cuda_vram_mib()
        print(
            f"[voxcpm2][ready] gpu={self.gpu_name} ({self.total_vram_gib}GiB) "
            f"sr={self.sample_rate}Hz optimize={VOXCPM2_OPTIMIZE} load={self.load_s:.2f}s "
            f"vram_alloc={v_alloc:.0f}MiB vram_res={v_res:.0f}MiB",
            flush=True,
        )

    def _synthesize_chunks(
        self,
        spec: Dict[str, Any],
        ref_wav_path: Optional[Path],
        tmp_dir: Path,
        stage: Dict[str, str],
    ) -> Tuple[Any, int]:
        return synthesize_voxcpm2_chunks(
            self.model,
            spec,
            ref_wav_path,
            tmp_dir,
            stage,
            sample_rate=int(getattr(self, "sample_rate", NATIVE_SAMPLE_RATE)),
        )

    @modal.method()
    def synthesize_speech_job(
        self,
        job_id: str,
        spec: Dict[str, Any],
        ref_audio_bytes: Optional[bytes] = None,
        ref_audio_ext: Optional[str] = None,
    ) -> Dict[str, Any]:
        import soundfile as sf
        import torch

        rec = jobs_dict.get(job_id)
        if isinstance(rec, dict) and rec.get("status") == "cancelled":
            return rec

        t_wall0 = time.perf_counter()
        stage = {"name": "init"}
        cold_s = float(getattr(self, "load_s", 0.0)) if getattr(self, "_cold_start_pending", False) else 0.0
        self._cold_start_pending = False

        if isinstance(rec, dict):
            rec["status"] = "in_progress"
            rec["started_at"] = int(time.time())
            jobs_dict[job_id] = rec

        if torch.cuda.is_available():
            torch.cuda.reset_peak_memory_stats()

        tmp_root = Path(tempfile.mkdtemp(prefix=f"voxcpm2_{job_id}_"))
        try:
            ref_wav_path: Optional[Path] = None
            if ref_audio_bytes:
                stage["name"] = "prepare_reference"
                raw_ref = tmp_root / f"ref_input{ref_audio_ext or '.wav'}"
                raw_ref.write_bytes(ref_audio_bytes)
                # Normalize any user audio format (mp3/m4a/ogg/flac/wav) to clean mono WAV for VoxCPM2.
                conv_ref = tmp_root / "ref_clean.wav"
                conv = subprocess.run(
                    [
                        "ffmpeg",
                        "-y",
                        "-hide_banner",
                        "-loglevel",
                        "error",
                        "-i",
                        str(raw_ref),
                        "-ac",
                        "1",
                        "-ar",
                        "48000",
                        "-c:a",
                        "pcm_s16le",
                        str(conv_ref),
                    ],
                    capture_output=True,
                    text=True,
                )
                if conv.returncode != 0:
                    raise RuntimeError(f"Failed to decode reference_audio: {(conv.stderr or '')[:200]}")
                ref_wav_path = conv_ref

            with _InferenceWatchdog(
                job_label=job_id,
                stage_getter=lambda: stage["name"],
                timeout_sec=INFERENCE_HARD_TIMEOUT_SEC,
                heartbeat_sec=HEARTBEAT_INTERVAL_SEC,
            ):
                stitched, sr = self._synthesize_chunks(spec, ref_wav_path, tmp_root, stage)
                if torch.cuda.is_available():
                    torch.cuda.synchronize()

                stage["name"] = "encode"
                raw_wav = tmp_root / "raw_stitched.wav"
                sf.write(str(raw_wav), stitched, sr, subtype="PCM_16")

                out_fmt = normalize_audio_format(spec.get("audio_format") or "mp3")
                Path(OUTPUTS_DIR).mkdir(parents=True, exist_ok=True)
                final_out = Path(OUTPUTS_DIR) / f"{job_id}.{out_fmt}"
                finalize_and_encode_audio(
                    raw_wav,
                    final_out,
                    audio_format=out_fmt,
                    speed=float(spec.get("speed", 1.0)),
                    normalize_loudness=bool(spec.get("normalize_loudness", True)),
                    target_lufs=float(spec.get("target_lufs", -16.0)),
                    sample_rate=sr,
                )

                stage["name"] = "probe"
                metrics = probe_audio_metrics(final_out)
                weights_vol.commit()

            wall_s = round(time.perf_counter() - t_wall0, 3)
            peak_vram_mib = round(torch.cuda.max_memory_allocated() / (1024.0 * 1024.0), 1) if torch.cuda.is_available() else 0.0
            rate = compute_true_container_rate_usd_per_sec()
            cost_usd = round(wall_s * rate, 6)

            meta = {
                **build_compliance_metadata(),
                "duration_ms": metrics["duration_ms"],
                "sample_rate": metrics["sample_rate"],
                "channels": metrics["channels"],
                "chunks": len(spec["chunks"]),
                "mode": spec["mode"],
                "true_peak_dbtp": metrics["true_peak_dbtp"],
                "integrated_lufs": metrics["integrated_lufs"],
            }
            if spec.get("seed") is not None:
                meta["seed_used"] = int(spec["seed"])

            done_rec: Dict[str, Any] = {
                "id": job_id,
                "object": "audio.speech",
                "model": PUBLIC_MODEL_ID,
                "status": "completed",
                "progress": 100,
                "created_at": int((rec or {}).get("created_at") or time.time()),
                "completed_at": int(time.time()),
                "audio_format": out_fmt,
                "mime_type": AUDIO_FORMAT_MIME[out_fmt],
                "duration_seconds": metrics["duration_seconds"],
                "duration_ms": metrics["duration_ms"],
                "audio_url": f"/v1/audio/speech/{job_id}/content",
                "metadata": meta,
                "usage": {
                    "calls": 1,
                    "audio_ms": metrics["duration_ms"],
                    "characters": int(spec.get("character_count", len(spec.get("input", "")))),
                    "gpu_seconds": wall_s,
                    "cold_start_seconds": cold_s,
                    "peak_vram_mib": peak_vram_mib,
                    "true_container_cost_usd": cost_usd,
                },
                "error": None,
            }
            jobs_dict[job_id] = done_rec
            print(
                f"[voxcpm2][done] job={job_id} mode={spec['mode']} chunks={len(spec['chunks'])} "
                f"dur={metrics['duration_seconds']}s({metrics['duration_ms']}ms) wall={wall_s}s "
                f"peak_vram={peak_vram_mib}MiB cost=${cost_usd}",
                flush=True,
            )
            return done_rec
        except Exception as exc:
            err_msg = str(exc).strip()[:300] or "Speech synthesis failed"
            fail_rec: Dict[str, Any] = {
                **(rec if isinstance(rec, dict) else {"id": job_id, "object": "audio.speech", "model": PUBLIC_MODEL_ID}),
                "status": "failed",
                "completed_at": int(time.time()),
                "error": {"code": "speech_synthesis_failed", "message": err_msg},
            }
            jobs_dict[job_id] = fail_rec
            print(f"[voxcpm2][failed] job={job_id} stage={stage['name']} err={err_msg}", flush=True)
            raise
        finally:
            shutil.rmtree(tmp_root, ignore_errors=True)
            gc.collect()
            if torch.cuda.is_available():
                torch.cuda.empty_cache()
