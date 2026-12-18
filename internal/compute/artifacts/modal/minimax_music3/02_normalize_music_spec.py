def normalize_music_spec(body: Dict[str, Any]) -> Dict[str, Any]:
    """Validate and normalize a `/v1/audio/music` JSON payload into canonical MiniMax-Music3 worker spec."""
    if not isinstance(body, dict):
        raise ValueError("Request body must be a JSON object")

    prompt = str(body.get("prompt") or body.get("caption") or body.get("instructions") or "").strip()
    raw_lyrics = str(body.get("lyrics") or body.get("input") or "").strip()
    instrumental = bool(body.get("instrumental", False))

    if not prompt and not raw_lyrics:
        raise ValueError("Missing required parameter 'prompt' (or 'lyrics')")
    if len(prompt) > 4000:
        raise ValueError("Parameter 'prompt' exceeds 4000 characters")
    if len(raw_lyrics) > 8192:
        raise ValueError("Parameter 'lyrics' exceeds 8192 characters")

    raw_dur = body.get("duration")
    if raw_dur is None:
        raw_dur = body.get("seconds")
    if raw_dur is None:
        raw_dur = body.get("duration_seconds")
    if raw_dur is None or str(raw_dur).strip() == "":
        duration = DEFAULT_DURATION_SEC
    else:
        try:
            duration = float(raw_dur)
        except Exception as exc:
            raise ValueError(f"Invalid duration '{raw_dur}'") from exc
        if duration < MIN_DURATION_SEC or duration > MAX_DURATION_SEC:
            raise ValueError(f"Duration {duration}s out of supported range [{MIN_DURATION_SEC}, {MAX_DURATION_SEC}]")

    bpm: Optional[int] = None
    if body.get("bpm") is not None and str(body.get("bpm")).strip() != "":
        try:
            bpm_val = int(round(float(body["bpm"])))
        except Exception as exc:
            raise ValueError(f"Invalid bpm '{body.get('bpm')}'") from exc
        if bpm_val < MIN_BPM or bpm_val > MAX_BPM:
            raise ValueError(f"BPM {bpm_val} out of range [{MIN_BPM}, {MAX_BPM}]")
        bpm = bpm_val

    key_scale = normalize_key_scale(body.get("key_scale") or body.get("keyscale"))
    audio_format = normalize_audio_format(body.get("audio_format") or body.get("response_format") or "mp3")

    effective_instrumental = instrumental or (not raw_lyrics)
    if effective_instrumental:
        lyrics_input = "[Intro]\n(instrumental)\n[Outro]\n(instrumental)"
        vocal_language = "unknown"
    else:
        lyrics_input = sanitize_section_tag_lines(raw_lyrics)
        if not lyrics_input:
            lyrics_input = "[Intro]\n(instrumental)\n[Outro]\n(instrumental)"
            effective_instrumental = True
            vocal_language = "unknown"
        else:
            vocal_language = normalize_vocal_language(body.get("vocal_language"))

    instructions = build_music3_instructions(
        prompt,
        instrumental=effective_instrumental,
        bpm=bpm,
        key_scale=key_scale,
        vocal_language=vocal_language,
    )

    seed: int
    if body.get("seed") is not None and str(body.get("seed")).strip() != "":
        try:
            parsed_seed = int(body["seed"])
        except Exception as exc:
            raise ValueError(f"Invalid seed '{body.get('seed')}'") from exc
        if parsed_seed < -1 or parsed_seed >= (1 << 63):
            raise ValueError("Seed out of range [-1, 2^63 - 1]")
        seed = (secrets.randbelow((1 << 31) - 1) + 1) if parsed_seed < 0 else parsed_seed
    else:
        seed = secrets.randbelow((1 << 31) - 1) + 1

    max_new_tokens = max(MIN_AUDIO_FRAMES, min(MAX_AUDIO_FRAMES, int(round(duration * AUDIO_FRAME_RATE))))

    return {
        "prompt": prompt or instructions,
        "instructions": instructions,
        "lyrics": lyrics_input,
        "instrumental": effective_instrumental,
        "duration": round(duration, 2),
        "max_new_tokens": max_new_tokens,
        "bpm": bpm,
        "key_scale": key_scale,
        "vocal_language": vocal_language,
        "audio_format": audio_format,
        "seed": seed,
        "output_upload_urls": body.get("output_upload_urls") if isinstance(body.get("output_upload_urls"), list) else None,
    }


def extract_required_qwen_audio_shards(index_data: Dict[str, Any]) -> List[str]:
    """Match sglang_omni.models.minimax_music3.checkpoint.load_audio_state exact shard selection."""
    weight_map = index_data.get("weight_map")
    if not isinstance(weight_map, dict) or not weight_map:
        raise RuntimeError("Invalid qwen_7B/qwen_7B/model.safetensors.index.json: missing weight_map")
    selected = sorted(
        {
            str(filename)
            for key, filename in weight_map.items()
            if any(str(key).startswith(prefix) for prefix in AUDIO_SHARD_PREFIXES)
        }
    )
    if not selected:
        raise RuntimeError("No audio embedding / RVQ decoder shards found in qwen_7B index")
    return selected


def assert_weights_prepopulated(weights_dir: Union[Path, str] = WEIGHTS_DIR) -> None:
    """Verify the minimal SGLang-Omni MiniMax-Music3 checkpoint set exists on shared Volume (never download on GPU)."""
    root = Path(weights_dir)
    missing: List[str] = []
    for rel in REQUIRED_STATIC_FILES:
        p = root / rel
        if not p.is_file() or p.stat().st_size <= 0:
            missing.append(rel)

    lm_index = root / "language_model" / "model.safetensors.index.json"
    if lm_index.is_file():
        try:
            lm_data = json.loads(lm_index.read_text(encoding="utf-8"))
            for shard in sorted(set((lm_data.get("weight_map") or {}).values())):
                sp = root / "language_model" / shard
                if not sp.is_file() or sp.stat().st_size <= 0:
                    missing.append(f"language_model/{shard}")
        except Exception:
            missing.append("language_model/model.safetensors.index.json(corrupt)")

    qwen_index = root / "qwen_7B" / "qwen_7B" / "model.safetensors.index.json"
    if qwen_index.is_file():
        try:
            q_data = json.loads(qwen_index.read_text(encoding="utf-8"))
            for shard in extract_required_qwen_audio_shards(q_data):
                sp = root / "qwen_7B" / "qwen_7B" / shard
                if not sp.is_file() or sp.stat().st_size <= 0:
                    missing.append(f"qwen_7B/qwen_7B/{shard}")
        except Exception:
            missing.append("qwen_7B/qwen_7B/model.safetensors.index.json(corrupt)")

    if missing:
        raise RuntimeError(
            f"Missing pre-downloaded MiniMax-Music3 weights in {root}: {missing[:10]} "
            f"(total missing={len(missing)}). Run pure-CPU `download_weights` first (downloading on GPU is forbidden)."
        )


def assert_real_module(mod: Any, name: str) -> str:
    if mod is None:
        raise RuntimeError(f"Required module '{name}' is None")
    mod_file = getattr(mod, "__file__", None)
    mod_path = getattr(mod, "__path__", None)
    if not mod_file and not mod_path:
        raise RuntimeError(f"Detected fake/stub module '{name}' without __file__ or __path__")
    resolved = str(mod_file or (list(mod_path)[0] if mod_path else ""))
    if not resolved:
        raise RuntimeError(f"Module '{name}' resolved to empty path")
    return resolved


def assert_no_silent_cpu_downgrade(
    *,
    cuda_available: bool,
    ar_device: str,
    acoustic_device: str,
    serial_offload_enabled: bool = False,
) -> None:
    """Fail fast if MiniMax-Music3 downgraded to CPU or accidentally activated slow serial offload on L40S."""
    if not cuda_available:
        raise RuntimeError("CUDA device unavailable; refusing silent CPU downgrade")
    if not str(ar_device or "").startswith("cuda"):
        raise RuntimeError(f"MiniMax-Music3 AR resolved to non-CUDA device '{ar_device}'; refusing silent CPU downgrade")
    if not str(acoustic_device or "").startswith("cuda"):
        raise RuntimeError(
            f"MiniMax-Music3 DIT/DAV resolved to non-CUDA device '{acoustic_device}'; refusing silent CPU downgrade"
        )
    if serial_offload_enabled:
        raise RuntimeError("Unexpected serial weight offload enabled on 48GB GPU; refusing slow offload path")


# ---------------------------------------------------------------------------
# Resource Monitors & Watchdog (SIGALRM=180s + 15s NVML/RSS Heartbeat)
# ---------------------------------------------------------------------------


def _query_nvidia_smi_vram_mib() -> Tuple[float, float]:
    """Return (used_mib, total_mib) for GPU 0 across ALL processes (including sgl-omni child workers)."""
    try:
        out = subprocess.check_output(
            ["nvidia-smi", "--query-gpu=memory.used,memory.total", "--format=csv,noheader,nounits"],
            text=True,
            timeout=5,
        ).strip()
        first_line = out.splitlines()[0]
        used_s, total_s = [x.strip() for x in first_line.split(",")[:2]]
        return float(used_s), float(total_s)
    except Exception:
        return 0.0, 0.0


def _read_proc_mem_bytes(pid: int) -> Tuple[int, int, int]:
    """Return (rss_anon_bytes, pss_bytes, rss_total_bytes) for a Linux PID from /proc."""
    anon = 0
    rss = 0
    pss = 0
    status_path = Path(f"/proc/{pid}/status")
    if status_path.is_file():
        try:
            for line in status_path.read_text(encoding="utf-8", errors="ignore").splitlines():
                if line.startswith("RssAnon:"):
                    anon = int(line.split()[1]) * 1024
                elif line.startswith("VmRSS:"):
                    rss = int(line.split()[1]) * 1024
        except Exception:
            pass
    smaps_path = Path(f"/proc/{pid}/smaps_rollup")
    if smaps_path.is_file():
        try:
            for line in smaps_path.read_text(encoding="utf-8", errors="ignore").splitlines():
                if line.startswith("Pss:"):
                    pss = int(line.split()[1]) * 1024
                    break
        except Exception:
            pass
    return anon, (pss or anon or rss), rss


def _get_process_tree_mem_gib(root_pid: Optional[int] = None) -> Tuple[float, float]:
    """Return (anon_rss_gib, pss_gib) summed across worker + sgl-omni child processes without mmap double-counting."""
    try:
        import psutil

        seen: Set[int] = set()
        total_anon = 0
        total_pss = 0
        pids = [os.getpid()]
        if root_pid and root_pid > 0:
            pids.append(root_pid)
        for pid in pids:
            try:
                proc = psutil.Process(pid)
                for p in [proc, *proc.children(recursive=True)]:
                    if p.pid in seen:
                        continue
                    seen.add(p.pid)
                    anon, pss, rss = _read_proc_mem_bytes(p.pid)
                    if anon == 0 and pss == 0:
                        try:
                            rss = int(p.memory_info().rss)
                            anon = rss
                            pss = rss
                        except (psutil.NoSuchProcess, psutil.AccessDenied):
                            pass
                    total_anon += anon
                    total_pss += pss
            except (psutil.NoSuchProcess, psutil.AccessDenied):
                pass
        return total_anon / (1024.0 ** 3), total_pss / (1024.0 ** 3)
    except Exception:
        return 0.0, 0.0


def _get_process_tree_rss_gib(root_pid: Optional[int] = None) -> float:
    """Return true private host RAM (GiB), preferring /proc RssAnon and falling back to Linux cgroup memory."""
    anon_gib, _ = _get_process_tree_mem_gib(root_pid)
    if anon_gib > 0.05:
        return anon_gib
    cg_cur, _ = _get_cgroup_memory_gib()
    return cg_cur


def _get_cgroup_memory_gib() -> Tuple[float, float]:
    """Return (current_gib, peak_gib) from Linux cgroup v2 or v1 when available."""
    cur_gib = 0.0
    peak_gib = 0.0
    for cur_path, peak_path in (
        ("/sys/fs/cgroup/memory.current", "/sys/fs/cgroup/memory.peak"),
        ("/sys/fs/cgroup/memory/memory.usage_in_bytes", "/sys/fs/cgroup/memory/memory.max_usage_in_bytes"),
    ):
        cp = Path(cur_path)
        if cp.is_file():
            try:
                cur_gib = int(cp.read_text(encoding="utf-8").strip()) / (1024.0 ** 3)
            except Exception:
                pass
        pp = Path(peak_path)
        if pp.is_file():
            try:
                peak_gib = int(pp.read_text(encoding="utf-8").strip()) / (1024.0 ** 3)
            except Exception:
                pass
        if cur_gib > 0.0 or peak_gib > 0.0:
            break
    return cur_gib, max(cur_gib, peak_gib)


class _InferenceWatchdog:
    """Enforces single-inference SIGALRM hard fuse (<=180s), 0.5s peak sampler, and 15s flush=True heartbeat."""

    def __init__(
        self,
        *,
        job_label: str,
        stage_getter: Callable[[], str],
        server_pid_getter: Callable[[], Optional[int]],
        timeout_sec: int = INFERENCE_HARD_TIMEOUT_SEC,
        heartbeat_sec: float = HEARTBEAT_INTERVAL_SEC,
    ) -> None:
        self.job_label = job_label
        self.stage_getter = stage_getter
        self.server_pid_getter = server_pid_getter
        self.timeout_sec = int(timeout_sec)
        self.heartbeat_sec = float(heartbeat_sec)
        self._stop_event = threading.Event()
        self._thread: Optional[threading.Thread] = None
        self._t0 = 0.0
        self._prev_handler = None
        self._alarm_armed = False
        self.peak_vram_mib = 0.0
        self.peak_rss_gib = 0.0
        self.peak_cgroup_gib = 0.0

    def _on_alarm(self, _signum: int, _frame: Any) -> None:
        elapsed = time.perf_counter() - self._t0
        raise TimeoutError(
            f"MiniMax-Music3 hard fuse triggered after {elapsed:.1f}s "
            f"(limit={self.timeout_sec}s, stage={self.stage_getter()})"
        )

    def _monitor_loop(self) -> None:
        next_hb = self._t0 + self.heartbeat_sec
        while not self._stop_event.wait(0.5):
            now = time.perf_counter()
            vram_used, _ = _query_nvidia_smi_vram_mib()
            rss_gib = _get_process_tree_rss_gib(self.server_pid_getter())
            cg_cur, cg_peak = _get_cgroup_memory_gib()
            if vram_used > self.peak_vram_mib:
                self.peak_vram_mib = vram_used
            if rss_gib > self.peak_rss_gib:
                self.peak_rss_gib = rss_gib
            if cg_peak > self.peak_cgroup_gib:
                self.peak_cgroup_gib = cg_peak
            if now >= next_hb:
                elapsed = now - self._t0
                print(
                    f"[minimax-music-3][heartbeat] job={self.job_label} stage={self.stage_getter()} "
                    f"elapsed={elapsed:.1f}s vram={vram_used:.0f}MiB (peak={self.peak_vram_mib:.0f}MiB) "
                    f"rss={rss_gib:.2f}GiB (peak={self.peak_rss_gib:.2f}GiB) cgroup={cg_cur:.2f}GiB",
                    flush=True,
                )
                next_hb = now + self.heartbeat_sec

    def __enter__(self) -> "_InferenceWatchdog":
        self._t0 = time.perf_counter()
        vram_used, _ = _query_nvidia_smi_vram_mib()
        self.peak_vram_mib = vram_used
        self.peak_rss_gib = _get_process_tree_rss_gib(self.server_pid_getter())
        _, self.peak_cgroup_gib = _get_cgroup_memory_gib()
        if hasattr(signal, "SIGALRM") and threading.current_thread() is threading.main_thread():
            self._prev_handler = signal.signal(signal.SIGALRM, self._on_alarm)
            signal.alarm(self.timeout_sec)
            self._alarm_armed = True
        self._thread = threading.Thread(target=self._monitor_loop, daemon=True)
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
            self._thread.join(timeout=1.5)


# ---------------------------------------------------------------------------
# Audio Encoding (32kHz Stereo + MiniMax-Music3 Attribution Tags) & ffprobe
# ---------------------------------------------------------------------------


def encode_wav_bytes_to_file(wav_bytes: bytes, out_path: Path, audio_format: str) -> Path:
    """Convert 32kHz stereo WAV bytes from SGLang-Omni to MP3 (320kbps) / WAV / FLAC with attribution tags."""
    if not wav_bytes or len(wav_bytes) < 44 or wav_bytes[:4] != b"RIFF":
        raise RuntimeError(f"Invalid WAV payload from SGLang-Omni (bytes={len(wav_bytes) if wav_bytes else 0})")
    fmt = normalize_audio_format(audio_format)
    out_path.parent.mkdir(parents=True, exist_ok=True)

    meta_args = [
        "-metadata", f"artist={UPSTREAM_MODEL_NAME}",
        "-metadata", f"comment={AI_GENERATED_DISCLOSURE}",
        "-metadata", f"encoder={UPSTREAM_MODEL_NAME}",
    ]
    if fmt == "wav":
        cmd = [
            "ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
            "-f", "wav", "-i", "pipe:0",
            "-c:a", "pcm_s16le", "-ar", str(SAMPLE_RATE), "-ac", "2",
            *meta_args,
            str(out_path),
        ]
    elif fmt == "flac":
        cmd = [
            "ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
            "-f", "wav", "-i", "pipe:0",
            "-c:a", "flac", "-ar", str(SAMPLE_RATE), "-ac", "2",
            *meta_args,
            str(out_path),
        ]
    else:
        cmd = [
            "ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
            "-f", "wav", "-i", "pipe:0",
            "-c:a", "libmp3lame", "-ar", str(SAMPLE_RATE), "-ac", "2",
            "-b:a", "320k", "-q:a", "0",
            *meta_args,
            str(out_path),
        ]

    proc = subprocess.Popen(cmd, stdin=subprocess.PIPE, stderr=subprocess.PIPE)
    assert proc.stdin is not None
    try:
        proc.stdin.write(wav_bytes)
        proc.stdin.close()
    except BrokenPipeError:
        pass
    stderr_bytes = proc.stderr.read() if proc.stderr else b""
    rc = proc.wait(timeout=60)
    if rc != 0 or not out_path.is_file() or out_path.stat().st_size <= 0:
        raise RuntimeError(f"ffmpeg {fmt} encode failed (rc={rc}): {stderr_bytes.decode('utf-8', 'replace')[:300]}")
    return out_path


def probe_audio_metrics(audio_path: Path) -> Dict[str, Any]:
    ffprobe_cmd = [
        "ffprobe", "-v", "error",
        "-show_entries", "format=duration,bit_rate,size:stream=codec_name,sample_rate,channels,channel_layout",
        "-of", "json",
        str(audio_path),
    ]
    pr = subprocess.run(ffprobe_cmd, capture_output=True, text=True, timeout=30)
    if pr.returncode != 0:
        raise RuntimeError(f"ffprobe failed: {pr.stderr[:300]}")
    info = json.loads(pr.stdout or "{}")
    streams = [s for s in (info.get("streams") or []) if s.get("sample_rate")]
    stream = streams[0] if streams else {}
    fmt_info = info.get("format") or {}

    ebur_cmd = [
        "ffmpeg", "-hide_banner", "-nostats",
        "-i", str(audio_path),
        "-af", "ebur128=peak=true",
        "-f", "null", "-",
    ]
    er = subprocess.run(ebur_cmd, capture_output=True, text=True, timeout=30)
    ebur_out = (er.stderr or "") + "\n" + (er.stdout or "")
    true_peak_dbtp: Optional[float] = None
    integrated_lufs: Optional[float] = None
    m_peak = re.findall(r"Peak:\s*(-?\d+(?:\.\d+)?)\s*dBFS", ebur_out)
    if m_peak:
        true_peak_dbtp = float(m_peak[-1])
    m_lufs = re.findall(r"I:\s*(-?\d+(?:\.\d+)?)\s*LUFS", ebur_out)
    if m_lufs:
        integrated_lufs = float(m_lufs[-1])

    bit_rate_raw = fmt_info.get("bit_rate")
    bitrate_kbps = round(float(bit_rate_raw) / 1000.0, 1) if bit_rate_raw else None
    return {
        "codec": str(stream.get("codec_name") or ""),
        "sample_rate": int(stream.get("sample_rate") or 0),
        "channels": int(stream.get("channels") or 0),
        "duration_seconds": round(float(fmt_info.get("duration") or 0.0), 3),
        "bitrate_kbps": bitrate_kbps,
        "size_bytes": int(fmt_info.get("size") or audio_path.stat().st_size),
        "true_peak_dbtp": true_peak_dbtp,
        "integrated_lufs": integrated_lufs,
    }


def _upload_to_presigned_url(file_path: Path, upload_slot: Any, content_type: str) -> Optional[Dict[str, Any]]:
    if not isinstance(upload_slot, dict):
        return None
    put_url = str(upload_slot.get("put_url") or upload_slot.get("upload_url") or "").strip()
    if not put_url.startswith("http"):
        return None
    payload = file_path.read_bytes()
    req = urllib.request.Request(
        put_url,
        data=payload,
        method="PUT",
        headers={"Content-Type": content_type, "Content-Length": str(len(payload))},
    )
    with urllib.request.urlopen(req, timeout=120) as resp:
        if resp.status < 200 or resp.status >= 300:
            raise RuntimeError(f"Presigned audio upload failed with HTTP {resp.status}")
    return {
        "storage_key": str(upload_slot.get("storage_key") or ""),
        "storage_backend": str(upload_slot.get("storage_backend") or "s3"),
        "url": str(upload_slot.get("public_url") or upload_slot.get("url") or ""),
        "size_bytes": len(payload),
    }


# ---------------------------------------------------------------------------
# Pure-CPU Weight Downloader (gpu=None; NEVER run downloads on GPU!)
# ---------------------------------------------------------------------------


def _download_file_idempotent(
    hf_hub_download: Callable[..., str],
    repo_id: str,
    rel_path: str,
    dst_root: Path,
    expected_sizes: Dict[str, int],
    tmp_stage: Path,
) -> Tuple[int, bool]:
    dst = dst_root / rel_path
    exp = int(expected_sizes.get(rel_path) or 0)
    if dst.is_file() and dst.stat().st_size > 0 and (exp == 0 or dst.stat().st_size == exp):
        return dst.stat().st_size, False

    t0 = time.perf_counter()
    print(f"[minimax-music-3][download] fetching {rel_path} ({exp / 1024**3:.2f} GiB)...", flush=True)
    local_path = Path(hf_hub_download(repo_id=repo_id, filename=rel_path, local_dir=str(tmp_stage)))
    dst.parent.mkdir(parents=True, exist_ok=True)
    tmp_dst = dst.with_suffix(dst.suffix + ".part")
    shutil.copy2(local_path, tmp_dst)
    tmp_dst.replace(dst)
    try:
        local_path.unlink(missing_ok=True)
    except Exception:
        pass
    sz = dst.stat().st_size
    dt = max(0.01, time.perf_counter() - t0)
    print(
        f"[minimax-music-3][download] done {rel_path} ({sz / 1024**3:.2f} GiB in {dt:.1f}s, {sz / (1024**2 * dt):.1f} MiB/s)",
        flush=True,
    )
    return sz, True
