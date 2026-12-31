# ---------------------------------------------------------------------------
# Pure-CPU Weight Sync, Multi-Speaker Cam++ Clustering & Sidechain Ducking Mixer
# ---------------------------------------------------------------------------

_PRIVATE_URI_RE = re.compile(r"(?:volume|staged|file)://", re.IGNORECASE)


def assert_prep_weights_prepopulated() -> Dict[str, Any]:
    whisper_root = Path(WHISPER_DIR)
    if not (whisper_root / "model.bin").is_file():
        raise RuntimeError(
            f"faster-whisper weights missing in {whisper_root}. "
            "Run pure-CPU `download_weights` first (downloading on GPU is forbidden)."
        )
    has_bs = (Path(BS_ROFORMER_DIR) / BS_ROFORMER_CKPT).is_file()
    has_demucs = any(Path(TORCH_CACHE_DIR).rglob("*.th"))
    if not has_bs and not has_demucs:
        raise RuntimeError(
            f"Neither BS-RoFormer nor Demucs checkpoints found under {WEIGHTS_DIR}. "
            "Run pure-CPU `download_weights` first."
        )
    has_campplus = (Path(CAMPPLUS_DIR) / "campplus_cn_common.bin").is_file()
    return {
        "whisper_dir": str(whisper_root),
        "separator": "bs_roformer" if has_bs else "htdemucs",
        "has_bs_roformer": has_bs,
        "has_htdemucs": has_demucs,
        "has_campplus": has_campplus,
    }


@app.function(
    image=cpu_download_image,
    gpu=None,
    secrets=[auth_secret],
    cpu=4.0,
    memory=16384,
    volumes={WEIGHTS_ROOT: weights_vol},
    timeout=900,
    scaledown_window=15,
    min_containers=0,
)
def download_weights() -> Dict[str, Any]:
    """Pure-CPU downloader populating Whisper-Turbo + BS-RoFormer/htdemucs + Apache-2.0 Cam++."""
    from huggingface_hub import hf_hub_download, snapshot_download
    import requests

    t0 = time.perf_counter()
    weights_vol.reload()
    for d in (
        WEIGHTS_DIR, WHISPER_DIR, BS_ROFORMER_DIR, CAMPPLUS_DIR,
        LIPSYNC_DIR, MUSETALK_DIR, SD_VAE_DIR, WHISPER_TINY_DIR, LATENTSYNC_DIR,
        INPUTS_DIR, WORK_DIR, OUTPUTS_DIR,
    ):
        Path(d).mkdir(parents=True, exist_ok=True)
    torch_ckpts = Path(TORCH_CACHE_DIR) / "hub" / "checkpoints"
    torch_ckpts.mkdir(parents=True, exist_ok=True)

    # 1. faster-whisper-large-v3-turbo (MIT)
    if not (Path(WHISPER_DIR) / "model.bin").is_file():
        print(f"[video-dub][download] syncing {HF_WHISPER_REPO} -> {WHISPER_DIR}", flush=True)
        snapshot_download(
            repo_id=HF_WHISPER_REPO,
            local_dir=WHISPER_DIR,
            ignore_patterns=["*.md", ".gitattributes"],
        )

    # 2. Apache-2.0 FunASR Cam++ speaker encoder (zero HF Gated Token!)
    camp_dst = Path(CAMPPLUS_DIR) / "campplus_cn_common.bin"
    if not camp_dst.is_file():
        print(f"[video-dub][download] downloading {HF_CAMPPLUS_REPO}/campplus_cn_common.bin", flush=True)
        src = Path(hf_hub_download(repo_id=HF_CAMPPLUS_REPO, filename="campplus_cn_common.bin"))
        shutil.copy2(src, camp_dst)

    # 3. BS-RoFormer vocal/M&E separator (with htdemucs fallback always pre-cached for resilience)
    bs_ckpt = Path(BS_ROFORMER_DIR) / BS_ROFORMER_CKPT
    bs_yaml = Path(BS_ROFORMER_DIR) / BS_ROFORMER_YAML
    if not bs_ckpt.is_file() or not bs_yaml.is_file():
        try:
            for url, dst in ((BS_ROFORMER_YAML_URL, bs_yaml), (BS_ROFORMER_CKPT_URL, bs_ckpt)):
                if dst.is_file() and dst.stat().st_size > 100:
                    continue
                tmp = dst.with_suffix(dst.suffix + ".tmp")
                with requests.get(url, stream=True, timeout=300) as resp:
                    resp.raise_for_status()
                    with tmp.open("wb") as fh:
                        for chunk in resp.iter_content(chunk_size=1024 * 1024):
                            if chunk:
                                fh.write(chunk)
                os.replace(tmp, dst)
            print("[video-dub][download] BS-RoFormer ready", flush=True)
        except Exception as exc:
            print(f"[video-dub][download] BS-RoFormer fetch skipped ({exc}); using htdemucs fallback", flush=True)

    ht_dst = torch_ckpts / "955717e8-8726e21a.th"
    if not ht_dst.is_file():
        print("[video-dub][download] caching Demucs htdemucs checkpoint...", flush=True)
        resp = requests.get("https://dl.fbaipublicfiles.com/demucs/hybrid_transformer/955717e8-8726e21a.th", timeout=180)
        resp.raise_for_status()
        ht_dst.write_bytes(resp.content)

    # 4. Commercial-safe Lip-Sync Tier-fast weights: MuseTalk 1.5 (MIT) + SD-VAE-ft-mse + Whisper-tiny
    if not (Path(MUSETALK_DIR) / "musetalkV15" / "unet.pth").is_file():
        print(f"[video-dub][download] syncing {HF_MUSETALK_REPO} (v1.5) -> {MUSETALK_DIR}", flush=True)
        snapshot_download(
            repo_id=HF_MUSETALK_REPO,
            local_dir=MUSETALK_DIR,
            allow_patterns=["musetalkV15/*"],
            ignore_patterns=["*.md", ".gitattributes"],
        )
    if not (Path(SD_VAE_DIR) / "config.json").is_file():
        print(f"[video-dub][download] syncing {HF_SD_VAE_REPO} -> {SD_VAE_DIR}", flush=True)
        snapshot_download(
            repo_id=HF_SD_VAE_REPO,
            local_dir=SD_VAE_DIR,
            ignore_patterns=["*.md", ".gitattributes", "*.ckpt"],
        )
    if not (Path(WHISPER_TINY_DIR) / "config.json").is_file():
        print(f"[video-dub][download] syncing {HF_WHISPER_TINY_REPO} -> {WHISPER_TINY_DIR}", flush=True)
        snapshot_download(
            repo_id=HF_WHISPER_TINY_REPO,
            local_dir=WHISPER_TINY_DIR,
            ignore_patterns=["*.md", ".gitattributes", "flax_*", "tf_*"],
        )
    if os.environ.get("VIDEO_DUB_PREWARM_LATENTSYNC", "false").lower() == "true":
        if not (Path(LATENTSYNC_DIR) / "latentsync_unet.pt").is_file():
            print(f"[video-dub][download] syncing {HF_LATENTSYNC_REPO} -> {LATENTSYNC_DIR}", flush=True)
            snapshot_download(
                repo_id=HF_LATENTSYNC_REPO,
                local_dir=LATENTSYNC_DIR,
                ignore_patterns=["*.md", ".gitattributes"],
            )

    verified = assert_prep_weights_prepopulated()
    verified["has_musetalk15"] = (Path(MUSETALK_DIR) / "musetalkV15" / "unet.pth").is_file()
    verified["has_latentsync16"] = (Path(LATENTSYNC_DIR) / "latentsync_unet.pt").is_file()
    weights_vol.commit()
    elapsed = round(time.perf_counter() - t0, 2)
    summary = {"ok": True, "elapsed_s": elapsed, **verified, **build_compliance_metadata()}
    print(f"[video-dub][download] READY: {json.dumps(summary)}", flush=True)
    return summary


# ---------------------------------------------------------------------------
# Multi-Speaker Cosine Clustering & Clean Speaker Reference Selection
# ---------------------------------------------------------------------------


def cluster_speaker_embeddings(
    embeddings: List[List[float]],
    *,
    similarity_threshold: float = 0.62,
    max_speakers: int = 6,
) -> List[str]:
    """Deterministic agglomerative cosine clustering returning stable SPK_00..SPK_NN labels."""
    if not embeddings:
        return []
    max_spk = max(1, min(MAX_SPEAKERS_LIMIT, int(max_speakers)))

    def _norm(vec: List[float]) -> List[float]:
        mag = math.sqrt(sum(float(x) * float(x) for x in vec))
        if mag <= 1e-12:
            return [0.0 for _ in vec]
        return [float(x) / mag for x in vec]

    def _dot(a: List[float], b: List[float]) -> float:
        return sum(x * y for x, y in zip(a, b))

    normed = [_norm(v) for v in embeddings]
    centroids: List[List[float]] = []
    counts: List[int] = []
    labels: List[str] = []

    for vec in normed:
        if not centroids:
            centroids.append(list(vec))
            counts.append(1)
            labels.append("SPK_00")
            continue
        sims = [_dot(vec, c) for c in centroids]
        best_idx = max(range(len(sims)), key=lambda i: sims[i])
        if sims[best_idx] >= similarity_threshold or len(centroids) >= max_spk:
            n_prev = counts[best_idx]
            updated = [
                (centroids[best_idx][d] * n_prev + vec[d]) / float(n_prev + 1)
                for d in range(len(vec))
            ]
            centroids[best_idx] = _norm(updated)
            counts[best_idx] = n_prev + 1
            labels.append(f"SPK_{best_idx:02d}")
        else:
            new_idx = len(centroids)
            centroids.append(list(vec))
            counts.append(1)
            labels.append(f"SPK_{new_idx:02d}")
    return labels


def select_best_speaker_refs(segments: List[Dict[str, Any]]) -> Dict[str, Dict[str, Any]]:
    """Pick the cleanest 4-8s utterance per speaker as zero-shot voice clone anchor."""
    by_spk: Dict[str, List[Dict[str, Any]]] = {}
    for seg in segments:
        spk = str(seg.get("speaker_id") or "SPK_00")
        by_spk.setdefault(spk, []).append(seg)

    selected: Dict[str, Dict[str, Any]] = {}
    for spk, items in sorted(by_spk.items()):
        # Prefer utterances closest to 6.0s inside [3.0, 10.0], falling back to longest utterance.
        def _score(s: Dict[str, Any]) -> Tuple[int, float]:
            dur = max(0.0, float(s["end_s"]) - float(s["start_s"]))
            in_sweet = 1 if (3.0 <= dur <= 10.0) else 0
            return (in_sweet, -abs(dur - 6.0) if in_sweet else dur)

        best = max(items, key=_score)
        selected[spk] = best
    return selected


# ---------------------------------------------------------------------------
# Pure-CPU Broadcast Sidechain-Ducking Mixer, Collision Guard & SRT Builder
# ---------------------------------------------------------------------------


def _format_srt_timestamp(seconds: float) -> str:
    ms_total = max(0, int(round(float(seconds) * 1000.0)))
    hrs = ms_total // 3_600_000
    mins = (ms_total % 3_600_000) // 60_000
    secs = (ms_total % 60_000) // 1000
    ms = ms_total % 1000
    return f"{hrs:02d}:{mins:02d}:{secs:02d},{ms:03d}"


def build_srt_subtitles(segments: List[Dict[str, Any]]) -> str:
    lines: List[str] = []
    for i, seg in enumerate(segments, 1):
        txt = str(seg.get("text") or "").strip()
        if not txt:
            continue
        lines.append(str(i))
        lines.append(f"{_format_srt_timestamp(seg['start_s'])} --> {_format_srt_timestamp(seg['end_s'])}")
        lines.append(txt)
        lines.append("")
    return "\n".join(lines).strip() + ("\n" if lines else "")


def compute_sidechain_gain_envelope(
    voice_mono: Any,
    sample_rate: int,
    *,
    ducking_db: float = -3.5,
    attack_ms: float = 60.0,
    release_ms: float = 250.0,
    threshold: float = 0.015,
) -> Any:
    """Compute smooth per-sample linear gain curve that ducks BGM cleanly during dialogue."""
    import numpy as np

    n = int(voice_mono.shape[0])
    if n == 0 or ducking_db >= -0.05:
        return np.ones(n, dtype=np.float32)

    # Downsample activity envelope to 100 Hz control rate for fast pure-numpy smoothing.
    hop = max(1, int(sample_rate / 100))
    pad = (hop - (n % hop)) % hop
    abs_v = np.abs(voice_mono)
    if pad:
        abs_v = np.pad(abs_v, (0, pad))
    rms = np.sqrt(np.mean(abs_v.reshape(-1, hop) ** 2, axis=1) + 1e-12)
    active = (rms >= threshold).astype(np.float32)

    a_step = min(1.0, 10.0 / max(1.0, attack_ms))
    r_step = min(1.0, 10.0 / max(1.0, release_ms))
    env = np.zeros_like(active)
    cur = 0.0
    for i in range(active.shape[0]):
        target = float(active[i])
        cur += (target - cur) * (a_step if target > cur else r_step)
        env[i] = cur

    duck_lin = float(10.0 ** (ducking_db / 20.0))
    gain_ctrl = 1.0 - env * (1.0 - duck_lin)
    gain_full = np.repeat(gain_ctrl, hop)[:n].astype(np.float32)
    return gain_full


def mix_dubbed_timeline(
    *,
    source_mp4: Path,
    bgm_wav: Path,
    dubbed_segments: List[Dict[str, Any]],
    out_mp4: Path,
    out_srt: Optional[Path] = None,
    ducking_db: float = -3.5,
    target_lufs: float = -14.0,
    max_atempo: float = 1.15,
) -> Dict[str, Any]:
    """Place dubbed segments with collision guard, sidechain-duck original BGM, loudnorm, and remux MP4."""
    import numpy as np
    import soundfile as sf

    bgm, sr = sf.read(str(bgm_wav), dtype="float32", always_2d=True)
    if bgm.shape[1] == 1:
        bgm = np.repeat(bgm, 2, axis=1)
    total_len = bgm.shape[0]
    voice_track = np.zeros((total_len, 2), dtype=np.float32)

    ordered = sorted(dubbed_segments, key=lambda s: float(s["start_s"]))
    slot_reports: List[Dict[str, Any]] = []
    tmp_dir = out_mp4.parent / f".mix_{out_mp4.stem}"
    tmp_dir.mkdir(parents=True, exist_ok=True)
    try:
        for pos, seg in enumerate(ordered):
            start_s = max(0.0, float(seg["start_s"]))
            end_s = max(start_s + 0.1, float(seg["end_s"]))
            target_dur = end_s - start_s
            next_start = float(ordered[pos + 1]["start_s"]) - 0.05 if pos + 1 < len(ordered) else (total_len / float(sr))
            hard_cap = max(target_dur, next_start - start_s)

            seg_in = Path(seg["wav_path"])
            norm_wav = tmp_dir / f"seg_{pos:03d}_sr.wav"
            subprocess.run(
                ["ffmpeg", "-y", "-hide_banner", "-loglevel", "error", "-i", str(seg_in), "-ar", str(sr), "-ac", "2", "-c:a", "pcm_f32le", str(norm_wav)],
                check=True,
                timeout=60,
            )
            seg_data, _ = sf.read(str(norm_wav), dtype="float32", always_2d=True)
            dub_dur = seg_data.shape[0] / float(sr)
            atempo_applied = 1.0

            # Bounded collision guard: gently tighten if segment would collide with next utterance.
            if dub_dur > hard_cap and hard_cap > 0.25:
                needed = min(float(max_atempo), dub_dur / hard_cap)
                if needed > 1.02:
                    atempo_applied = round(needed, 3)
                    sped_wav = tmp_dir / f"seg_{pos:03d}_atempo.wav"
                    subprocess.run(
                        ["ffmpeg", "-y", "-hide_banner", "-loglevel", "error", "-i", str(norm_wav), "-af", f"atempo={atempo_applied:.4f}", "-ar", str(sr), "-ac", "2", "-c:a", "pcm_f32le", str(sped_wav)],
                        check=True,
                        timeout=60,
                    )
                    seg_data, _ = sf.read(str(sped_wav), dtype="float32", always_2d=True)
                    dub_dur = seg_data.shape[0] / float(sr)

            start_i = int(round(start_s * sr))
            max_frames = max(0, min(total_len - start_i, int(round(hard_cap * sr))))
            if max_frames > 0 and seg_data.shape[0] > 0:
                clipped = seg_data[:max_frames].copy()
                fade_n = min(int(sr * 0.02), clipped.shape[0] // 4)
                if fade_n > 1:
                    ramp = np.linspace(0.0, 1.0, fade_n, dtype=np.float32)[:, None]
                    clipped[:fade_n] *= ramp
                    clipped[-fade_n:] *= ramp[::-1]
                voice_track[start_i : start_i + clipped.shape[0]] += clipped

            drift_ms = int(round((dub_dur - target_dur) * 1000.0))
            slot_reports.append({
                "idx": int(seg.get("idx", pos)),
                "slot_start_s": round(start_s, 3),
                "slot_end_s": round(end_s, 3),
                "target_dur_s": round(target_dur, 3),
                "dub_dur_s": round(dub_dur, 3),
                "drift_ms": drift_ms,
                "atempo_applied": atempo_applied,
                "fits_slot": dub_dur <= hard_cap + 0.08,
            })

        voice_mono = voice_track.mean(axis=1)
        duck_env = compute_sidechain_gain_envelope(voice_mono, sr, ducking_db=ducking_db)
        mixed = bgm * duck_env[:, None] + voice_track
        peak = float(np.max(np.abs(mixed))) + 1e-9
        if peak > 0.96:
            mixed = mixed * (0.96 / peak)

        raw_mix = tmp_dir / "mixed_raw.wav"
        sf.write(str(raw_mix), mixed, sr, subtype="PCM_16")

        mastered_mix = tmp_dir / "mixed_master.wav"
        subprocess.run(
            [
                "ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
                "-i", str(raw_mix),
                "-af", f"loudnorm=I={float(target_lufs):.1f}:TP=-1.0:LRA=11",
                "-ar", "48000", "-ac", "2", "-c:a", "pcm_s16le",
                str(mastered_mix),
            ],
            check=True,
            timeout=120,
        )

        # Lossless video stream copy + AAC stereo remux!
        tmp_mp4 = out_mp4.with_suffix(".tmp.mp4")
        subprocess.run(
            [
                "ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
                "-i", str(source_mp4),
                "-i", str(mastered_mix),
                "-map", "0:v:0",
                "-map", "1:a:0",
                "-c:v", "copy",
                "-c:a", "aac",
                "-b:a", "192k",
                "-shortest",
                "-movflags", "+faststart",
                str(tmp_mp4),
            ],
            check=True,
            timeout=180,
        )
        os.replace(tmp_mp4, out_mp4)

        if out_srt is not None:
            srt_text = build_srt_subtitles(ordered)
            out_srt.write_text(srt_text, encoding="utf-8")
    finally:
        shutil.rmtree(tmp_dir, ignore_errors=True)

    max_abs_drift = max((abs(r["drift_ms"]) for r in slot_reports), default=0)
    return {
        "slots": slot_reports,
        "max_abs_drift_ms": max_abs_drift,
        "all_fit_slot": all(r["fits_slot"] for r in slot_reports),
        "duration_s": round(total_len / float(sr), 3),
        "duration_ms": int(round(total_len * 1000.0 / float(sr))),
        "size_bytes": int(out_mp4.stat().st_size),
    }


def _resolve_volume_path(uri: str, allowed_roots: Tuple[str, ...]) -> Path:
    if not isinstance(uri, str) or not uri.startswith("volume://"):
        raise ValueError(f"Expected volume:// URI, got {uri!r}")
    rel = uri[len("volume://") :].lstrip("/")
    root = Path(WEIGHTS_ROOT).resolve()
    target = (root / rel).resolve()
    if not target.is_relative_to(root):
        raise ValueError("Path escapes weights root")
    top = rel.split("/", 1)[0]
    if top not in allowed_roots:
        raise ValueError(f"Disallowed volume root: {top}")
    if not target.is_file():
        raise FileNotFoundError(f"Volume asset missing: {uri}")
    return target


@app.function(
    image=cpu_image,
    gpu=None,
    secrets=[auth_secret],
    cpu=2.0,
    memory=4096,
    volumes={WEIGHTS_ROOT: weights_vol},
    timeout=300,
    scaledown_window=30,
    min_containers=0,
)
def mix_dubbed_video_job(job_id: str, spec: Dict[str, Any]) -> Dict[str, Any]:
    """Pure-CPU sidechain-ducking mixer + lossless MP4 remuxer (zero GPU billing!)."""
    t0 = time.perf_counter()
    rec = jobs_dict.get(job_id)
    if isinstance(rec, dict) and rec.get("status") == "cancelled":
        return rec
    if isinstance(rec, dict):
        rec["status"] = "in_progress"
        rec["started_at"] = int(time.time())
        jobs_dict[job_id] = rec

    weights_vol.reload()
    tmp_root = Path(tempfile.mkdtemp(prefix=f"dubmix_{job_id}_"))
    try:
        prep_job_id = str(spec.get("prep_job_id") or "").strip()
        if prep_job_id:
            work_dir = Path(WORK_DIR) / prep_job_id
            source_mp4 = work_dir / "source.mp4"
            bgm_wav = work_dir / "sep_bgm.wav"
            if not source_mp4.is_file() or not bgm_wav.is_file():
                raise FileNotFoundError(f"Prep workspace missing for prep_job_id={prep_job_id}")
        else:
            source_mp4 = _resolve_volume_path(str(spec["source_video_uri"]), ("video-dub-inputs", "video-dub-work"))
            bgm_wav = _resolve_volume_path(str(spec["bgm_uri"]), ("video-dub-work",))

        dub_segs: List[Dict[str, Any]] = []
        for idx, item in enumerate(spec["dubbed_segments"]):
            if item.get("audio_b64"):
                raw_b64 = str(item["audio_b64"]).strip()
                if raw_b64.startswith("data:"):
                    raw_b64 = raw_b64.split(",", 1)[1]
                wav_p = tmp_root / f"dub_{idx:03d}.bin"
                wav_p.write_bytes(base64.b64decode(raw_b64, validate=True))
            elif item.get("audio_uri"):
                wav_p = _resolve_volume_path(str(item["audio_uri"]), ("video-dub-work", "video-dub-inputs"))
            else:
                raise ValueError(f"dubbed_segments[{idx}] requires audio_b64 or audio_uri")
            dub_segs.append({
                "idx": int(item.get("idx", idx)),
                "start_s": float(item["start_s"]),
                "end_s": float(item["end_s"]),
                "text": str(item.get("text") or ""),
                "wav_path": str(wav_p),
            })

        Path(OUTPUTS_DIR).mkdir(parents=True, exist_ok=True)
        out_mp4 = Path(OUTPUTS_DIR) / f"{job_id}.mp4"
        out_srt = (Path(OUTPUTS_DIR) / f"{job_id}.srt") if spec.get("emit_srt", True) else None

        res = mix_dubbed_timeline(
            source_mp4=source_mp4,
            bgm_wav=bgm_wav,
            dubbed_segments=dub_segs,
            out_mp4=out_mp4,
            out_srt=out_srt,
            ducking_db=float(spec.get("ducking_db", -3.5)),
            target_lufs=float(spec.get("target_lufs", -14.0)),
            max_atempo=float(spec.get("max_atempo", 1.15)),
        )
        weights_vol.commit()

        wall_s = round(time.perf_counter() - t0, 3)
        done_rec: Dict[str, Any] = {
            "id": job_id,
            "object": "video.dubbing",
            "action": "mix",
            "model": PUBLIC_MODEL_ID,
            "status": "completed",
            "progress": 100,
            "created_at": int((rec or {}).get("created_at") or time.time()),
            "completed_at": int(time.time()),
            "video_url": f"/v1/videos/dubbing/{job_id}/content",
            "subtitles_url": f"/v1/videos/dubbing/{job_id}/subtitles" if out_srt and out_srt.is_file() else None,
            "duration_seconds": res["duration_s"],
            "duration_ms": res["duration_ms"],
            "mix": {
                "max_abs_drift_ms": res["max_abs_drift_ms"],
                "all_fit_slot": res["all_fit_slot"],
                "slots": res["slots"],
            },
            "metadata": {
                **build_compliance_metadata(),
                "action": "mix",
                "duration_ms": res["duration_ms"],
                "max_abs_drift_ms": res["max_abs_drift_ms"],
                "all_fit_slot": res["all_fit_slot"],
                "slots": res["slots"],
            },
            "usage": {
                "calls": 1,
                "output_video_ms": res["duration_ms"],
                "cpu_seconds": wall_s,
                "gpu_seconds": 0.0,
                "true_container_cost_usd": round(wall_s * compute_true_container_rate_usd_per_sec(None, 2.0, 4096), 6),
            },
            "error": None,
        }
        jobs_dict[job_id] = done_rec
        return done_rec
    except Exception as exc:
        err_msg = str(exc).strip()[:300] or "Video dubbing mix failed"
        fail_rec = {
            **(rec if isinstance(rec, dict) else {"id": job_id, "object": "video.dubbing", "model": PUBLIC_MODEL_ID}),
            "status": "failed",
            "completed_at": int(time.time()),
            "error": {"code": "dub_mix_failed", "message": err_msg},
        }
        jobs_dict[job_id] = fail_rec
        raise
    finally:
        shutil.rmtree(tmp_root, ignore_errors=True)
