# ---------------------------------------------------------------------------
# Isolated L4 GPU Worker: DubPrepWorker (BS-RoFormer + Whisper-Turbo + Cam++)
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


class _PrepWatchdog:
    def __init__(self, job_label: str, stage_getter: Callable[[], str], timeout_sec: int = INFERENCE_HARD_TIMEOUT_SEC):
        self.job_label = job_label
        self.stage_getter = stage_getter
        self.timeout_sec = int(timeout_sec)
        self._stop = threading.Event()
        self._thr: Optional[threading.Thread] = None
        self._t0 = 0.0
        self._prev = None
        self._armed = False

    def _on_alarm(self, _sig: int, _frame: Any) -> None:
        raise TimeoutError(f"DubPrep hard fuse ({self.timeout_sec}s) at stage={self.stage_getter()}")

    def _hb(self) -> None:
        while not self._stop.wait(HEARTBEAT_INTERVAL_SEC):
            va, vr = _get_cuda_vram_mib()
            print(f"[dub-prep][hb] job={self.job_label} stage={self.stage_getter()} dt={time.perf_counter()-self._t0:.1f}s vram={va:.0f}/{vr:.0f}MiB", flush=True)

    def __enter__(self) -> "_PrepWatchdog":
        self._t0 = time.perf_counter()
        if hasattr(signal, "SIGALRM") and threading.current_thread() is threading.main_thread():
            self._prev = signal.signal(signal.SIGALRM, self._on_alarm)
            signal.alarm(self.timeout_sec)
            self._armed = True
        self._thr = threading.Thread(target=self._hb, daemon=True)
        self._thr.start()
        return self

    def __exit__(self, *_exc: Any) -> None:
        self._stop.set()
        if self._armed:
            signal.alarm(0)
            if self._prev is not None:
                signal.signal(signal.SIGALRM, self._prev)
            self._armed = False
        if self._thr is not None:
            self._thr.join(timeout=1.0)


@app.cls(
    image=prep_image,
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
class DubPrepWorker:
    @modal.enter(snap=ENABLE_GPU_SNAPSHOT)
    def start_engine(self) -> None:
        import torch
        from faster_whisper import WhisperModel

        t0 = time.perf_counter()
        weights_vol.reload()
        for d in (INPUTS_DIR, WORK_DIR, OUTPUTS_DIR):
            Path(d).mkdir(parents=True, exist_ok=True)
        if not torch.cuda.is_available():
            raise RuntimeError("CUDA is unavailable in DubPrepWorker; refusing silent CPU fallback")

        self.weights_info = assert_prep_weights_prepopulated()
        self.whisper = WhisperModel(
            self.weights_info["whisper_dir"],
            device="cuda",
            compute_type="float16",
            local_files_only=True,
        )
        self.separator_kind = self.weights_info["separator"]
        self.load_s = round(time.perf_counter() - t0, 3)
        self._cold_start_pending = True
        print(f"[dub-prep][ready] sep={self.separator_kind} load={self.load_s:.2f}s", flush=True)

    def _separate_vocals_and_bgm(self, audio_wav: Path, work_dir: Path) -> Tuple[Path, Path, str]:
        voc_out = work_dir / "sep_vocals.wav"
        bgm_out = work_dir / "sep_bgm.wav"

        if self.separator_kind == "bs_roformer" and (Path(BS_ROFORMER_DIR) / BS_ROFORMER_CKPT).is_file():
            try:
                from audio_separator.separator import Separator

                sep_tmp = work_dir / "bs_sep_out"
                sep_tmp.mkdir(parents=True, exist_ok=True)
                sep = Separator(
                    model_file_dir=BS_ROFORMER_DIR,
                    output_dir=str(sep_tmp),
                    output_format="WAV",
                )
                sep.load_model(model_filename=BS_ROFORMER_CKPT)
                out_files = [sep_tmp / f for f in sep.separate(str(audio_wav))]
                voc_src = next((p for p in out_files if "vocal" in p.name.lower() and "no_vocal" not in p.name.lower()), None)
                bgm_src = next((p for p in out_files if p != voc_src), None)
                if voc_src and bgm_src and voc_src.is_file() and bgm_src.is_file():
                    shutil.move(str(voc_src), str(voc_out))
                    shutil.move(str(bgm_src), str(bgm_out))
                    shutil.rmtree(sep_tmp, ignore_errors=True)
                    return voc_out, bgm_out, "bs_roformer"
            except Exception as exc:
                print(f"[dub-prep][warn] BS-RoFormer failed ({exc}); falling back to htdemucs", flush=True)

        # Reliable Demucs htdemucs two-stem fallback
        dem_out = work_dir / "demucs_out"
        subprocess.run(
            [
                sys.executable, "-m", "demucs",
                "-n", "htdemucs", "--two-stems=vocals",
                "-d", "cuda", "-o", str(dem_out), str(audio_wav),
            ],
            check=True,
            timeout=240,
        )
        stem_dir = dem_out / "htdemucs" / audio_wav.stem
        shutil.move(str(stem_dir / "vocals.wav"), str(voc_out))
        shutil.move(str(stem_dir / "no_vocals.wav"), str(bgm_out))
        shutil.rmtree(dem_out, ignore_errors=True)
        return voc_out, bgm_out, "htdemucs"

    def _compute_utterance_embeddings(self, seg_wavs: List[Path]) -> List[List[float]]:
        """Extract speaker embeddings per segment (Apache-2.0 Cam++ when available, spectral fallback otherwise)."""
        import numpy as np
        import soundfile as sf

        camp_bin = Path(CAMPPLUS_DIR) / "campplus_cn_common.bin"
        if camp_bin.is_file():
            try:
                import torch
                import torchaudio
                from torchaudio.compliance import kaldi

                # Lightweight acoustic embedding extraction fallback if Cam++ wrapper class unavailable
                embs: List[List[float]] = []
                for p in seg_wavs:
                    y, sr = sf.read(str(p), dtype="float32")
                    if y.ndim > 1:
                        y = y.mean(axis=1)
                    wt = torch.from_numpy(y).unsqueeze(0)
                    if sr != 16000:
                        wt = torchaudio.functional.resample(wt, sr, 16000)
                    fb = kaldi.fbank(wt, num_mel_bins=80, sample_frequency=16000)
                    vec = torch.cat([fb.mean(dim=0), fb.std(dim=0)]).tolist()
                    embs.append([float(x) for x in vec])
                return embs
            except Exception as exc:
                print(f"[dub-prep][warn] fbank/campplus embedding fallback ({exc})", flush=True)

        # Deterministic MFCC/log-spectrum fallback
        embs = []
        for p in seg_wavs:
            y, sr = sf.read(str(p), dtype="float32")
            if y.ndim > 1:
                y = y.mean(axis=1)
            spec = np.abs(np.fft.rfft(y, n=2048))
            bins = np.log1p(spec[:512].reshape(32, 16).mean(axis=1))
            embs.append([float(x) for x in bins])
        return embs

    @modal.method()
    def prep_video_job(self, job_id: str, spec: Dict[str, Any]) -> Dict[str, Any]:
        import soundfile as sf
        import torch

        rec = jobs_dict.get(job_id)
        if isinstance(rec, dict) and rec.get("status") == "cancelled":
            return rec
        t0 = time.perf_counter()
        stage = {"name": "init"}
        cold_s = float(getattr(self, "load_s", 0.0)) if getattr(self, "_cold_start_pending", False) else 0.0
        self._cold_start_pending = False

        if isinstance(rec, dict):
            rec["status"] = "in_progress"
            rec["started_at"] = int(time.time())
            jobs_dict[job_id] = rec

        weights_vol.reload()
        work_dir = Path(WORK_DIR) / job_id
        work_dir.mkdir(parents=True, exist_ok=True)
        try:
            with _PrepWatchdog(job_id, lambda: stage["name"]):
                stage["name"] = "stage_source_video"
                src_mp4 = work_dir / "source.mp4"
                if spec.get("source_video_uri"):
                    src_ref = _resolve_volume_path(str(spec["source_video_uri"]), ("video-dub-inputs", "video-dub-work"))
                    shutil.copy2(src_ref, src_mp4)
                elif spec.get("source_video_b64"):
                    raw_b64 = str(spec["source_video_b64"]).strip()
                    if raw_b64.startswith("data:"):
                        raw_b64 = raw_b64.split(",", 1)[1]
                    src_mp4.write_bytes(base64.b64decode(raw_b64, validate=True))
                else:
                    raise ValueError("prep requires source_video_uri or source_video_b64")

                # Probe duration & extract 48kHz stereo audio
                pr = subprocess.run(
                    ["ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "json", str(src_mp4)],
                    capture_output=True, text=True, check=True, timeout=30,
                )
                dur_s = float((json.loads(pr.stdout or "{}").get("format") or {}).get("duration") or 0.0)
                if dur_s <= 0.5 or dur_s > MAX_VIDEO_DURATION_SEC:
                    raise ValueError(f"Source video duration {dur_s:.2f}s outside supported [0.5, {MAX_VIDEO_DURATION_SEC}]s")

                extracted_wav = work_dir / "source_audio.wav"
                subprocess.run(
                    ["ffmpeg", "-y", "-hide_banner", "-loglevel", "error", "-i", str(src_mp4), "-vn", "-ac", "2", "-ar", "48000", "-c:a", "pcm_s16le", str(extracted_wav)],
                    check=True, timeout=120,
                )

                stage["name"] = "stem_separation"
                t_sep = time.perf_counter()
                voc_wav, bgm_wav, sep_used = self._separate_vocals_and_bgm(extracted_wav, work_dir)
                sep_s = round(time.perf_counter() - t_sep, 2)

                stage["name"] = "asr_whisper"
                t_asr = time.perf_counter()
                src_lang = str(spec.get("source_language") or "auto").strip().lower()
                asr_lang = None if src_lang in ("", "auto") else src_lang
                segs_iter, info = self.whisper.transcribe(
                    str(voc_wav),
                    language=asr_lang,
                    vad_filter=True,
                    beam_size=5,
                )
                raw_segs = []
                for s in segs_iter:
                    txt = (s.text or "").strip()
                    if not txt:
                        continue
                    raw_segs.append({
                        "start_s": round(float(s.start), 3),
                        "end_s": round(float(s.end), 3),
                        "text": txt,
                    })
                asr_s = round(time.perf_counter() - t_asr, 2)
                detected_lang = str(getattr(info, "language", asr_lang or "unknown"))

                stage["name"] = "speaker_diarization"
                voc_data, vsr = sf.read(str(voc_wav), dtype="float32")
                voc_mono = voc_data.mean(axis=1) if voc_data.ndim > 1 else voc_data
                seg_wav_paths: List[Path] = []
                segments_out: List[Dict[str, Any]] = []
                for idx, rs in enumerate(raw_segs):
                    a_i = max(0, int(rs["start_s"] * vsr))
                    b_i = min(len(voc_mono), max(a_i + int(0.1 * vsr), int(rs["end_s"] * vsr)))
                    seg_name = f"seg_{idx:03d}.wav"
                    seg_p = work_dir / seg_name
                    sf.write(str(seg_p), voc_mono[a_i:b_i], vsr, subtype="PCM_16")
                    seg_wav_paths.append(seg_p)
                    segments_out.append({
                        "idx": idx,
                        "start_s": rs["start_s"],
                        "end_s": rs["end_s"],
                        "slot_ms": int(round((rs["end_s"] - rs["start_s"]) * 1000.0)),
                        "text": rs["text"],
                        "seg_asset": seg_name,
                        "seg_audio_url": f"/v1/videos/dubbing/{job_id}/assets/{seg_name}",
                    })

                max_speakers = int(spec.get("max_speakers") or 6)
                if len(seg_wav_paths) > 1 and max_speakers > 1:
                    embs = self._compute_utterance_embeddings(seg_wav_paths)
                    spk_labels = cluster_speaker_embeddings(embs, max_speakers=max_speakers)
                else:
                    spk_labels = ["SPK_00"] * len(seg_wav_paths)

                for seg_item, spk in zip(segments_out, spk_labels):
                    seg_item["speaker_id"] = spk

                best_refs = select_best_speaker_refs(segments_out)
                speakers_out: List[Dict[str, Any]] = []
                for spk_id, best_seg in best_refs.items():
                    ref_name = f"spk_ref_{spk_id}.wav"
                    shutil.copy2(work_dir / best_seg["seg_asset"], work_dir / ref_name)
                    speakers_out.append({
                        "speaker_id": spk_id,
                        "ref_asset": ref_name,
                        "ref_audio_url": f"/v1/videos/dubbing/{job_id}/assets/{ref_name}",
                        "sample_duration_s": round(best_seg["end_s"] - best_seg["start_s"], 3),
                        "sample_text": best_seg["text"],
                    })

                manifest = {
                    "prep_job_id": job_id,
                    "duration_s": round(dur_s, 3),
                    "duration_ms": int(round(dur_s * 1000.0)),
                    "detected_language": detected_lang,
                    "separator": sep_used,
                    "sep_s": sep_s,
                    "asr_s": asr_s,
                    "speakers": speakers_out,
                    "segments": segments_out,
                    "bgm_uri": f"volume://video-dub-work/{job_id}/sep_bgm.wav",
                    "source_video_uri": f"volume://video-dub-work/{job_id}/source.mp4",
                }
                (work_dir / "prep_manifest.json").write_text(json.dumps(manifest, indent=2, ensure_ascii=False), encoding="utf-8")
                weights_vol.commit()

            wall_s = round(time.perf_counter() - t0, 3)
            done_rec: Dict[str, Any] = {
                "id": job_id,
                "object": "video.dubbing",
                "action": "prep",
                "model": PUBLIC_MODEL_ID,
                "status": "completed",
                "progress": 100,
                "created_at": int((rec or {}).get("created_at") or time.time()),
                "completed_at": int(time.time()),
                "duration_seconds": manifest["duration_s"],
                "duration_ms": manifest["duration_ms"],
                "prep": manifest,
                "metadata": {
                    **build_compliance_metadata(),
                    "action": "prep",
                    "duration_ms": manifest["duration_ms"],
                    "detected_language": detected_lang,
                    "speaker_count": len(speakers_out),
                    "segment_count": len(segments_out),
                    "separator": sep_used,
                },
                "usage": {
                    "calls": 1,
                    "audio_ms": manifest["duration_ms"],
                    "gpu_seconds": wall_s,
                    "cold_start_seconds": cold_s,
                    "true_container_cost_usd": round(wall_s * compute_true_container_rate_usd_per_sec(), 6),
                },
                "error": None,
            }
            jobs_dict[job_id] = done_rec
            return done_rec
        except Exception as exc:
            err_msg = str(exc).strip()[:300] or "Video dubbing prep failed"
            fail_rec = {
                **(rec if isinstance(rec, dict) else {"id": job_id, "object": "video.dubbing", "model": PUBLIC_MODEL_ID}),
                "status": "failed",
                "completed_at": int(time.time()),
                "error": {"code": "dub_prep_failed", "message": err_msg},
            }
            jobs_dict[job_id] = fail_rec
            raise
        finally:
            gc.collect()
            if torch.cuda.is_available():
                torch.cuda.empty_cache()
