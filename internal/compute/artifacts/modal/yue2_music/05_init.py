    def __init__(
        self,
        *,
        job_label: str,
        stage_getter: Callable[[], str],
        timeout_sec: int = SCORE_INFERENCE_HARD_TIMEOUT_SEC,
        heartbeat_sec: float = SCORE_HEARTBEAT_INTERVAL_SEC,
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
            f"SheetSage2 hard fuse triggered after {elapsed:.1f}s "
            f"(limit={self.timeout_sec}s, stage={self.stage_getter()})"
        )

    def _heartbeat_loop(self) -> None:
        while not self._stop_event.wait(self.heartbeat_sec):
            elapsed = time.perf_counter() - self._t0
            vram_alloc, vram_res = score_get_cuda_vram_mib()
            rss_gib = score_get_host_rss_gib()
            print(
                f"[sheetsage2][heartbeat] job={self.job_label} stage={self.stage_getter()} "
                f"elapsed={elapsed:.1f}s vram_alloc={vram_alloc:.0f}MiB "
                f"vram_res={vram_res:.0f}MiB host_rss={rss_gib:.2f}GiB",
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


# ---------------------------------------------------------------------------
# Pure-CPU Weight Downloader (gpu=None; NEVER download weights on GPU!)
# ---------------------------------------------------------------------------


@app.function(
    image=score_cpu_download_image,
    gpu=None,
    secrets=[auth_secret],
    cpu=4.0,
    memory=16384,
    volumes={WEIGHTS_ROOT: weights_vol},
    timeout=300,
    scaledown_window=SCORE_SCALEDOWN_WINDOW,
    min_containers=0,
)
def download_score_weights() -> Dict[str, Any]:
    """Pure-CPU downloader writing SheetSage2 + pinned MERT-v2-FullSong weights to /models/sheetsage2/."""
    from huggingface_hub import snapshot_download

    t0 = time.perf_counter()
    weights_vol.reload()
    root = Path(SCORE_WEIGHTS_DIR)
    ss_dir = Path(SHEETSAGE2_WEIGHTS_DIR)
    mert_dir = Path(MERT2_WEIGHTS_DIR)
    ss_dir.mkdir(parents=True, exist_ok=True)
    mert_dir.mkdir(parents=True, exist_ok=True)
    Path(SCORE_INPUTS_DIR).mkdir(parents=True, exist_ok=True)
    Path(SCORE_OUTPUTS_DIR).mkdir(parents=True, exist_ok=True)

    t_ss0 = time.perf_counter()
    print(f"[sheetsage2][download] Downloading {HF_SHEETSAGE2_REPO} -> {ss_dir}", flush=True)
    snapshot_download(
        repo_id=HF_SHEETSAGE2_REPO,
        local_dir=str(ss_dir),
        ignore_patterns=list(SHEETSAGE2_IGNORE_PATTERNS),
    )
    ss_elapsed = round(time.perf_counter() - t_ss0, 2)
    print(f"[sheetsage2][download] SheetSage2 adapter ready in {ss_elapsed}s", flush=True)

    cfg = json.loads((ss_dir / "config.json").read_text(encoding="utf-8"))
    base_repo = str(cfg.get("base_model_name_or_path") or HF_MERT2_REPO).strip()
    base_rev = str(cfg.get("base_model_revision") or PINNED_MERT2_REVISION).strip()

    t_mert0 = time.perf_counter()
    print(
        f"[sheetsage2][download] Downloading pinned backbone {base_repo}@{base_rev[:12]} -> {mert_dir}",
        flush=True,
    )
    snapshot_download(
        repo_id=base_repo,
        revision=base_rev,
        local_dir=str(mert_dir),
        ignore_patterns=["assets/*", "*.md", ".gitattributes"],
    )
    mert_elapsed = round(time.perf_counter() - t_mert0, 2)
    print(f"[sheetsage2][download] MERT-v2-FullSong ready in {mert_elapsed}s", flush=True)

    verified = score_assert_weights_prepopulated(root, verify_mert_sha256=True)
    weights_vol.commit()
    total_s = round(time.perf_counter() - t0, 2)
    print(
        f"[sheetsage2][download] Both weights verified (SHA-256 OK) & Volume committed in {total_s}s",
        flush=True,
    )
    return {
        "weights_dir": str(root),
        "sheetsage2_elapsed_s": ss_elapsed,
        "mert2_elapsed_s": mert_elapsed,
        "total_elapsed_s": total_s,
        "verified": verified,
        "license": SCORE_MODEL_LICENSE,
        "commercial_use_allowed": SCORE_COMMERCIAL_USE_ALLOWED,
    }


# ---------------------------------------------------------------------------
# Isolated GPU Transcriber Worker (HF_HUB_OFFLINE=1, SIGALRM=90s)
# ---------------------------------------------------------------------------


@app.cls(
    image=score_gpu_image,
    gpu=SCORE_GPU_SPEC,
    cpu=SCORE_WORKER_CPU,
    memory=SCORE_WORKER_MEMORY_MIB,
    volumes={WEIGHTS_ROOT: weights_vol},
    scaledown_window=SCORE_SCALEDOWN_WINDOW,
    min_containers=0,
    max_containers=5,
    timeout=SCORE_WORKER_TIMEOUT,
)
@modal.concurrent(max_inputs=1)
class SheetSage2Worker:
    @modal.enter()
    def start_engine(self) -> None:
        import torch
        import transformers
        from transformers import AutoModel

        t0 = time.perf_counter()
        weights_vol.reload()
        os.makedirs(SCORE_INPUTS_DIR, exist_ok=True)
        os.makedirs(SCORE_OUTPUTS_DIR, exist_ok=True)

        score_assert_real_module(torch, "torch")
        score_assert_real_module(transformers, "transformers")
        if not torch.cuda.is_available():
            raise RuntimeError("CUDA is unavailable in SheetSage2Worker; refusing silent CPU fallback")

        verified = score_assert_weights_prepopulated(SCORE_WEIGHTS_DIR, verify_mert_sha256=False)
        props = torch.cuda.get_device_properties(0)
        self.gpu_name = str(props.name)
        self.sm_capability = f"{props.major}.{props.minor}"
        self.total_vram_gib = round(props.total_memory / (1024.0 ** 3), 2)

        # Load strictly offline pointing base_model_path to local MERT-v2-FullSong directory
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
        vram_alloc, vram_res = score_get_cuda_vram_mib()
        print(
            f"[sheetsage2][ready] gpu={self.gpu_name} (SM {self.sm_capability}, {self.total_vram_gib}GiB) "
            f"load={self.enter_load_s:.2f}s vram_alloc={vram_alloc:.0f}MiB vram_res={vram_res:.0f}MiB "
            f"host_rss={score_get_host_rss_gib():.2f}GiB torch={torch.__version__} transformers={transformers.__version__}",
            flush=True,
        )

    def _run_one(self, case_name: str, spec: Dict[str, Any], root: Path) -> Dict[str, Any]:
        import torch

        stage = {"name": "resolve_audio"}
        torch.cuda.reset_peak_memory_stats()
        t_wall0 = time.perf_counter()
        peak_rss_gib = score_get_peak_host_rss_gib()

        cold_s = float(getattr(self, "enter_load_s", 0.0)) if getattr(self, "_cold_start_pending", False) else 0.0
        self._cold_start_pending = False

        audio_path = resolve_staged_audio_path(spec["staged_audio"], inputs_root=root)
        safe_case = re.sub(r"[^A-Za-z0-9_-]+", "_", str(case_name or "probe"))[:64] or "probe"
        out_dir = root / safe_case
        if out_dir.exists():
            shutil.rmtree(out_dir, ignore_errors=True)
        out_dir.mkdir(parents=True, exist_ok=True)

        with score_InferenceWatchdog(
            job_label=safe_case,
            stage_getter=lambda: stage["name"],
            timeout_sec=SCORE_INFERENCE_HARD_TIMEOUT_SEC,
            heartbeat_sec=SCORE_HEARTBEAT_INTERVAL_SEC,
        ):
            stage["name"] = "transcribe"
            t_inf0 = time.perf_counter()
            result = self.model.transcribe(
                str(audio_path),
                output_dir=out_dir,
                melody_only=bool(spec["melody_only"]),
                dtype=spec["dtype"],
                preset=spec["preset"],
                max_seconds=spec["max_seconds"],
            )
            torch.cuda.synchronize()
            infer_s = time.perf_counter() - t_inf0
            peak_rss_gib = max(peak_rss_gib, score_get_peak_host_rss_gib())

            stage["name"] = "validate_abc"
            if result.get("abc_error") or not result.get("abc"):
                raise RuntimeError(f"SheetSage2 ABC export failed: {result.get('abc_error') or 'empty abc'}")
            abc_text = str(result["abc"]).strip()
            abc_summary = validate_abc_score(abc_text, melody_only=bool(spec["melody_only"]))
            abc_path = out_dir / "score.abc"
            abc_path.write_text(abc_text + "\n", encoding="utf-8")

        wall_s = time.perf_counter() - t_wall0
        peak_vram_alloc_mib = round(torch.cuda.max_memory_allocated() / (1024.0 * 1024.0), 1)
        peak_vram_res_mib = round(torch.cuda.max_memory_reserved() / (1024.0 * 1024.0), 1)
        rate_usd = score_compute_true_container_rate_usd_per_sec()
        true_cost_usd = round(wall_s * rate_usd, 6)

        meta = {
            "case": safe_case,
            "staged_audio": spec["staged_audio"],
            "melody_only": bool(spec["melody_only"]),
            "max_seconds": spec["max_seconds"],
            "preset": spec["preset"],
            "dtype": spec["dtype"],
            "gpu_name": self.gpu_name,
            "gpu_spec": SCORE_GPU_SPEC,
            "container_cpu": SCORE_WORKER_CPU,
            "container_memory_mib": SCORE_WORKER_MEMORY_MIB,
            "container_rate_usd_per_sec": rate_usd,
            "cold_start_s": round(cold_s, 3),
            "wall_s": round(wall_s, 3),
            "infer_s": round(infer_s, 3),
            "true_container_cost_usd": true_cost_usd,
            "true_container_cost_cny": round(true_cost_usd * SCORE_USD_TO_CNY, 5),
            "peak_vram_mib": peak_vram_alloc_mib,
            "peak_vram_reserved_mib": peak_vram_res_mib,
            "peak_host_rss_gib": round(peak_rss_gib, 3),
            "abc_measures": int(result.get("abc_measures") or abc_summary["measure_bars"]),
            "abc_summary": abc_summary,
            "abc_score": abc_text,
            "license": SCORE_MODEL_LICENSE,
            "commercial_use_allowed": SCORE_COMMERCIAL_USE_ALLOWED,
        }
        (out_dir / "result.json").write_text(
            json.dumps({k: v for k, v in meta.items() if k != "abc_score"}, indent=2, ensure_ascii=False) + "\n",
            encoding="utf-8",
        )
        print(
            f"[sheetsage2][done] case={safe_case} melody_only={spec['melody_only']} "
            f"key={abc_summary['key']} meter={abc_summary['meter']} bars={abc_summary['measure_bars']} "
            f"notes={abc_summary['note_count']} chords={abc_summary['chord_count']} "
            f"wall={wall_s:.2f}s (infer={infer_s:.2f}s) vram_peak={peak_vram_alloc_mib:.0f}/{peak_vram_res_mib:.0f}MiB "
            f"rss_peak={peak_rss_gib:.2f}GiB cost=${true_cost_usd:.6f}",
            flush=True,
        )
        return meta

    @modal.method()
    def transcribe_reference(self, audio: bytes, melody_only: bool) -> str:
        import tempfile

        # Per-call scratch space keeps recordings and intermediate scores off the shared volume.
        with tempfile.TemporaryDirectory() as scratch:
            root = Path(scratch)
            (root / "reference").write_bytes(audio)
            spec = normalize_transcribe_spec({
                "staged_audio": "staged://reference",
                "melody_only": melody_only,
                "max_seconds": SCORE_MAX_DURATION_SEC,
            })
            return self._run_one("score", spec, root)["abc_score"]


@app.function(image=cpu_image, timeout=700)
def download_weights():
    # Provision both CPU-only downloaders. No inference is triggered by deployment.
    download_music_weights.remote()
    download_score_weights.remote()
    return "YuE2 and SheetSage2 weights ready"


def decode_reference(body: Dict[str, Any], spec: Dict[str, Any]) -> Optional[bytes]:
    import base64

    if body.get("reference_audio_url"):
        raise ValueError("Send inline reference_audio instead of a URL")
    value = body.get("reference_audio")
    if value is None:
        return None
    if spec["abc"] or spec["cot"] == "off":
        raise ValueError("reference_audio requires melody/full mode and no explicit ABC score")
    if not isinstance(value, str) or not value.strip():
        raise ValueError("Expected non-empty reference_audio")
    value = value.strip()
    if value.startswith("data:"):
        header, sep, value = value.partition(",")
        if not sep or not header.startswith("data:audio/") or not header.endswith(";base64"):
            raise ValueError("Invalid audio data URI")
    audio = base64.b64decode(value, validate=True)
    if not audio or len(audio) > MAX_AUDIO_BYTES:
        raise ValueError("Invalid reference_audio size")
    return audio


@app.function(image=cpu_image, timeout=600)
def transcribe_then_generate(job_id: str, spec: Dict[str, Any], audio: bytes):
    record = jobs_dict[job_id]
    if record["status"] == "cancelled":
        return
    record.update(status="in_progress", progress=1)
    jobs_dict[job_id] = record
    try:
        score = SheetSage2Worker().transcribe_reference.remote(audio, spec["cot"] == "melody")
        if not isinstance(score, str) or not score.strip() or len(score.encode("utf-8")) > MAX_ABC_BYTES:
            raise ValueError("Invalid transcribed score")
        spec["abc"] = score
        YuE2MusicWorker().generate_music_job.spawn(job_id, spec)
    except Exception:
        record.update(status="failed", completed_at=int(time.time()),
                      error={"code": "reference_processing_failed", "message": "Reference transcription or dispatch failed"})
        jobs_dict[job_id] = record
        raise
