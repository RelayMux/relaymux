def detect_best_h264_encoder() -> str:
    """Probe whether h264_nvenc actually initializes on this GPU container, else libx264."""
    try:
        proc = subprocess.run(
            [
                "ffmpeg",
                "-y",
                "-v",
                "error",
                "-f",
                "lavfi",
                "-i",
                "color=c=black:s=256x256:d=0.1:r=24",
                "-c:v",
                "h264_nvenc",
                "-preset",
                "p6",
                "-rc",
                "vbr",
                "-cq",
                "18",
                "-b:v",
                "0",
                "-pix_fmt",
                "yuv420p",
                "-f",
                "null",
                "-",
            ],
            capture_output=True,
            timeout=15,
        )
        if proc.returncode == 0:
            return "h264_nvenc"
    except Exception:
        pass
    return "libx264"


class StreamingMp4MuxWriter:
    """Pipes raw RGB24 frames to FFmpeg (NVENC/libx264) while losslessly remuxing source audio."""

    def __init__(
        self,
        out_mp4: Path,
        width: int,
        height: int,
        fps_expr: str,
        src_video_path: Optional[Path],
        has_audio: bool,
        audio_codec: Optional[str],
        encoder: str = "h264_nvenc",
    ) -> None:
        self.out_mp4 = out_mp4
        self.tmp_mp4 = out_mp4.with_suffix(f".enc.{os.getpid()}.mp4")
        self.encoder = encoder
        self.frames_written = 0

        even_w = max(2, (int(width) // 2) * 2)
        even_h = max(2, (int(height) // 2) * 2)
        self.target_w = even_w
        self.target_h = even_h

        cmd: List[str] = [
            "ffmpeg",
            "-y",
            "-v",
            "error",
            "-f",
            "rawvideo",
            "-vcodec",
            "rawvideo",
            "-s",
            f"{width}x{height}",
            "-pix_fmt",
            "rgb24",
            "-r",
            str(fps_expr),
            "-i",
            "pipe:0",
        ]
        if has_audio and src_video_path is not None:
            cmd += ["-i", str(src_video_path), "-map", "0:v:0", "-map", "1:a:0"]
        else:
            cmd += ["-map", "0:v:0", "-an"]

        if width != even_w or height != even_h:
            cmd += ["-vf", f"scale={even_w}:{even_h}:flags=lanczos"]

        if encoder == "h264_nvenc":
            cmd += [
                "-c:v",
                "h264_nvenc",
                "-preset",
                "p6",
                "-rc",
                "vbr",
                "-cq",
                "18",
                "-b:v",
                "0",
                "-pix_fmt",
                "yuv420p",
            ]
        else:
            cmd += [
                "-c:v",
                "libx264",
                "-preset",
                "fast",
                "-crf",
                "17",
                "-pix_fmt",
                "yuv420p",
            ]

        if has_audio and src_video_path is not None:
            if (audio_codec or "").lower() == "aac":
                cmd += ["-c:a", "copy"]
            else:
                cmd += ["-c:a", "aac", "-b:a", "192k", "-ar", "48000"]
            cmd += ["-shortest"]

        cmd += ["-movflags", "+faststart", str(self.tmp_mp4)]
        self.out_mp4.parent.mkdir(parents=True, exist_ok=True)
        self._proc = subprocess.Popen(cmd, stdin=subprocess.PIPE, stderr=subprocess.PIPE)

    def write_rgb_uint8(self, frames_uint8: Any) -> None:
        if self._proc.stdin is None:
            raise RuntimeError("FFmpeg encoder stdin closed unexpectedly")
        self._proc.stdin.write(frames_uint8.tobytes())
        self.frames_written += int(frames_uint8.shape[0])

    def abort(self) -> None:
        try:
            if self._proc.stdin is not None:
                self._proc.stdin.close()
        except Exception:
            pass
        try:
            self._proc.kill()
            self._proc.wait(timeout=10)
        except Exception:
            pass
        self.tmp_mp4.unlink(missing_ok=True)

    def finalize(self) -> Path:
        try:
            if self._proc.stdin is not None:
                self._proc.stdin.close()
            stderr_bytes = self._proc.stderr.read() if self._proc.stderr is not None else b""
            rc = self._proc.wait(timeout=180)
            if rc != 0:
                err = stderr_bytes.decode("utf-8", errors="replace").strip()
                raise RuntimeError(f"FFmpeg ({self.encoder}) exited rc={rc}: {err[:400]}")
            if not self.tmp_mp4.is_file() or self.tmp_mp4.stat().st_size == 0:
                raise RuntimeError("FFmpeg produced empty MP4 output")
            os.replace(self.tmp_mp4, self.out_mp4)
            return self.out_mp4
        except Exception:
            self.tmp_mp4.unlink(missing_ok=True)
            raise


def _upload_to_presigned_url(mp4_path: Path, upload_slot: Any) -> Optional[str]:
    if not upload_slot:
        return None
    put_url = ""
    public_url = ""
    headers: Dict[str, str] = {"Content-Type": "video/mp4"}
    if isinstance(upload_slot, str):
        put_url = upload_slot.strip()
    elif isinstance(upload_slot, dict):
        put_url = str(upload_slot.get("put_url") or upload_slot.get("upload_url") or upload_slot.get("url") or "").strip()
        public_url = str(upload_slot.get("public_url") or upload_slot.get("read_url") or "").strip()
        if isinstance(upload_slot.get("headers"), dict):
            for k, v in upload_slot["headers"].items():
                headers[str(k)] = str(v)
    if not put_url:
        return None
    try:
        validate_remote_url(put_url)
        data = mp4_path.read_bytes()
        headers["Content-Length"] = str(len(data))
        req = urllib.request.Request(put_url, data=data, headers=headers, method="PUT")
        with urllib.request.urlopen(req, timeout=120) as resp:
            if 200 <= resp.status < 300:
                return public_url or put_url.split("?", 1)[0]
    except Exception as exc:
        print(f"[flashvsr-video] Presigned upload skipped ({type(exc).__name__})", flush=True)
    return None


# ---------------------------------------------------------------------------
# Weight Bootstrap Function (CPU/Network only, zero GPU cost)
# ---------------------------------------------------------------------------


@app.function(
    image=gpu_image,
    volumes={WEIGHTS_ROOT: weights_vol},
    timeout=1800,
)
def download_weights(modes_csv: str = "turbo,base") -> Dict[str, Any]:
    """Download FlashVSR+ turbo/base DiT, LQ projection, and TCDecoder weights into shared Volume."""
    from huggingface_hub import hf_hub_download

    requested = [m.strip().lower() for m in str(modes_csv or "turbo,base").split(",") if m.strip()]
    wanted_keys = ["TCDecoder.ckpt"]
    for m in requested:
        canon = MODE_ALIASES.get(m, m)
        if canon in ("turbo", "base"):
            wanted_keys.extend([f"{canon}/dit.safetensors", f"{canon}/lq_proj_in.safetensors"])

    root = Path(WEIGHTS_DIR)
    root.mkdir(parents=True, exist_ok=True)
    results: Dict[str, Any] = {}
    for rel_dst in wanted_keys:
        repo_id, hf_path = HF_WEIGHT_FILES[rel_dst]
        dst = root / rel_dst
        if dst.is_file() and dst.stat().st_size > 1_000_000:
            results[rel_dst] = {"status": "cached", "size_mb": round(dst.stat().st_size / (1024 * 1024), 1)}
            continue
        dst.parent.mkdir(parents=True, exist_ok=True)
        cached = Path(hf_hub_download(repo_id=repo_id, filename=hf_path))
        shutil.copy2(cached, dst)
        results[rel_dst] = {"status": "downloaded", "size_mb": round(dst.stat().st_size / (1024 * 1024), 1)}

    weights_vol.commit()
    return {"weights_dir": WEIGHTS_DIR, "files": results}


# ---------------------------------------------------------------------------
# Streaming GPU Wavelet Color Corrector + Direct NVENC Segment Writer
# ---------------------------------------------------------------------------

_GAUSSIAN_3X3 = (
    (0.0625, 0.125, 0.0625),
    (0.125, 0.25, 0.125),
    (0.0625, 0.125, 0.0625),
)


class _RefFrameQueue:
    """Bounded FIFO storing BF16 LQ frames until the matching decoded segment is written to NVENC."""

    def __init__(self) -> None:
        self._chunks: deque = deque()
        self._total_frames = 0

    def push(self, chunk: Any) -> None:
        n = int(chunk.shape[2])
        if n > 0:
            self._chunks.append(chunk)
            self._total_frames += n

    def pop(self, count: int) -> Any:
        import torch

        if count <= 0:
            raise ValueError("pop count must be positive")
        if count > self._total_frames:
            raise RuntimeError(
                f"Reference frame queue underflow: requested {count}, available {self._total_frames}"
            )
        pieces = []
        remaining = count
        while remaining > 0:
            head = self._chunks[0]
            avail = int(head.shape[2])
            if avail <= remaining:
                pieces.append(self._chunks.popleft())
                remaining -= avail
            else:
                pieces.append(head[:, :, :remaining])
                self._chunks[0] = head[:, :, remaining:]
                remaining = 0
        self._total_frames -= count
        return pieces[0] if len(pieces) == 1 else torch.cat(pieces, dim=2)

    def clear(self) -> None:
        self._chunks.clear()
        self._total_frames = 0


def _gpu_wavelet_low_frequency(x: Any, levels: int, weight: Any) -> Any:
    import torch.nn.functional as F

    low = x
    for level in range(levels):
        r = 1 << level
        padded = F.pad(low, (r, r, r, r), mode="replicate")
        low = F.conv2d(padded, weight, stride=1, padding=0, dilation=r, groups=3)
    return low


class _GpuWaveletNvencSegmentWriter:
    """Consumes StreamRunner decoded segments, runs GPU wavelet color matching + crop + uint8 -> NVENC."""

    def __init__(
        self,
        mux_writer: StreamingMp4MuxWriter,
        ref_queue: _RefFrameQueue,
        *,
        out_w: int,
        out_h: int,
        device: Any,
        color_correction: str = "wavelet",
        wavelet_levels: int = 5,
        gpu_chunk_size: int = 16,
        total_source_frames: int = 1,
        on_progress: Optional[Callable[[int], None]] = None,
    ) -> None:
        import torch

        self.mux_writer = mux_writer
        self.ref_queue = ref_queue
        self.out_w = int(out_w)
        self.out_h = int(out_h)
        self.device = device
        self.color_correction = color_correction
        self.wavelet_levels = int(wavelet_levels)
        self.gpu_chunk_size = int(gpu_chunk_size)
        self.total_source_frames = max(1, int(total_source_frames))
        self.on_progress = on_progress
        self.frames_written = 0
        self.color_and_pack_s = 0.0
        self.nvenc_write_s = 0.0
        self._kernel = (
            torch.tensor(_GAUSSIAN_3X3, device=device, dtype=torch.float32)
            .view(1, 1, 3, 3)
            .expand(3, 1, 3, 3)
            .contiguous()
        )

    def append(self, segment_video: Any) -> None:
        import torch

        n_frames = int(segment_video.shape[2])
        if n_frames <= 0:
            return
        ref_seg = self.ref_queue.pop(n_frames)
        with torch.inference_mode():
            for start in range(0, n_frames, self.gpu_chunk_size):
                stop = min(start + self.gpu_chunk_size, n_frames)
                t0 = time.perf_counter()
                gen = segment_video[0, :, start:stop].permute(1, 0, 2, 3).to(device=self.device, dtype=torch.float32)
                if self.color_correction == "wavelet":
                    ref = ref_seg[0, :, start:stop].permute(1, 0, 2, 3).to(device=self.device, dtype=torch.float32)
                    gen_low = _gpu_wavelet_low_frequency(gen, self.wavelet_levels, self._kernel)
                    ref_low = _gpu_wavelet_low_frequency(ref, self.wavelet_levels, self._kernel)
                    gen = (gen - gen_low + ref_low).clamp_(-1.0, 1.0)
                    del ref, gen_low, ref_low
                else:
                    gen = gen.clamp_(-1.0, 1.0)
                cropped = gen[:, :, : self.out_h, : self.out_w]
                uint8_gpu = ((cropped + 1.0) * 127.5).clamp_(0.0, 255.0).round_().to(torch.uint8)
                rgb_cpu = uint8_gpu.permute(0, 2, 3, 1).contiguous().cpu().numpy()
                del gen, cropped, uint8_gpu
                self.color_and_pack_s += time.perf_counter() - t0

                t1 = time.perf_counter()
                self.mux_writer.write_rgb_uint8(rgb_cpu)
                self.nvenc_write_s += time.perf_counter() - t1
                del rgb_cpu
        del ref_seg
        self.frames_written += n_frames
        if self.on_progress:
            pct = 15 + int((self.frames_written / float(self.total_source_frames)) * 78)
            self.on_progress(min(94, pct))


def _iter_resized_padded_chunks(
    src_mp4: Path,
    src_w: int,
    src_h: int,
    out_w: int,
    out_h: int,
    pad_w: int,
    pad_h: int,
    *,
    chunk_frames: int,
    first_chunk_frames: int,
    device: Any,
    ref_queue: _RefFrameQueue,
    max_frames: int = MAX_FRAMES_HARD,
) -> Iterator[Any]:
    """Stream raw RGB24 frames from FFmpeg, GPU bicubic-resize + reflect-pad to /128, yield BF16 CPU chunks."""
    import numpy as np
    import torch
    import torch.nn.functional as F

    frame_bytes = src_w * src_h * 3
    if frame_bytes <= 0:
        raise ValueError("Invalid video dimensions")

    proc = subprocess.Popen(
        [
            "ffmpeg",
            "-v",
            "error",
            "-i",
            str(src_mp4),
            "-vsync",
            "0",
            "-f",
            "rawvideo",
            "-pix_fmt",
            "rgb24",
            "-",
        ],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
    )
    assert proc.stdout is not None
    pad_r = pad_w - out_w
    pad_b = pad_h - out_h
    window_target = first_chunk_frames
    frames_read = 0
    buf: List[bytes] = []

    def _convert_batch(raw_frames: List[bytes]) -> Any:
        arr = np.frombuffer(b"".join(raw_frames), dtype=np.uint8).reshape((len(raw_frames), src_h, src_w, 3))
        with torch.inference_mode():
            t = torch.from_numpy(arr.copy()).permute(0, 3, 1, 2).to(device=device, dtype=torch.float16)
            t = t.div_(127.5).sub_(1.0)
            t = F.interpolate(t, size=(out_h, out_w), mode="bicubic", align_corners=False).clamp_(-1.0, 1.0)
            if pad_r > 0 or pad_b > 0:
                t = F.pad(t, (0, pad_r, 0, pad_b), mode="reflect")
            cpu_bf16 = t.permute(1, 0, 2, 3).unsqueeze(0).to(device="cpu", dtype=torch.bfloat16).contiguous()
            del t
        return cpu_bf16

    try:
        while frames_read < max_frames:
            raw = proc.stdout.read(frame_bytes)
            if len(raw) < frame_bytes:
                break
            buf.append(raw)
            frames_read += 1
            if len(buf) >= window_target:
                chunk = _convert_batch(buf)
                buf.clear()
                ref_queue.push(chunk)
                yield chunk
                window_target = chunk_frames
        if buf:
            chunk = _convert_batch(buf)
            buf.clear()
            ref_queue.push(chunk)
            yield chunk
        if frames_read == 0:
            raise RuntimeError("Failed to decode frames from input video")
    finally:
        try:
            proc.stdout.close()
        except Exception:
            pass
        try:
            stderr_out = proc.stderr.read() if proc.stderr is not None else b""
            rc = proc.wait(timeout=30)
            if rc != 0 and frames_read == 0:
                raise RuntimeError(f"FFmpeg decode failed rc={rc}: {stderr_out.decode('utf-8', errors='replace')[:300]}")
        except Exception:
            proc.kill()


# ---------------------------------------------------------------------------
# FlashVSR+ Engine Wrapper
# ---------------------------------------------------------------------------


class _FlashVSREngine:
    def __init__(self, initial_mode: str = DEFAULT_MODE) -> None:
        if FLASHVSR_CODE_DIR not in sys.path:
            sys.path.insert(0, FLASHVSR_CODE_DIR)

        import torch
        from inference.hardware import detect_hardware
        import operators.flashvsr_attn as flashvsr_attn_mod

        torch.backends.cudnn.benchmark = True
        self.device = torch.device("cuda:0")
        self.hw = detect_hardware("cuda:0")
        self.attn_kernel = resolve_attention_kernel(
            triton_block_sparse=bool(self.hw.triton_block_sparse),
            block_sparse=bool(self.hw.block_sparse),
            attn_module=flashvsr_attn_mod,
            allow_sdpa_fallback=ALLOW_SDPA_FALLBACK,
        )
        self.gpu_name = str(self.hw.device_name)
        self.total_vram_gib = round(float(self.hw.total_memory_gib), 2)
        self.video_encoder = detect_best_h264_encoder()
        self.active_mode: Optional[str] = None
        self.pipeline: Any = None
        self._load_mode(initial_mode, decode_every=DEFAULT_DECODE_EVERY)

    def _ensure_mode_weights(self, mode: str) -> None:
        root = Path(WEIGHTS_DIR)
        required = [f"{mode}/dit.safetensors", f"{mode}/lq_proj_in.safetensors", "TCDecoder.ckpt"]
        missing = [k for k in required if not (root / k).is_file()]
        if not missing:
            return
        from huggingface_hub import hf_hub_download

        root.mkdir(parents=True, exist_ok=True)
        for rel_dst in missing:
            repo_id, hf_path = HF_WEIGHT_FILES[rel_dst]
            dst = root / rel_dst
            dst.parent.mkdir(parents=True, exist_ok=True)
            cached = Path(hf_hub_download(repo_id=repo_id, filename=hf_path))
            shutil.copy2(cached, dst)
        weights_vol.commit()

    def _load_mode(self, mode: str, *, decode_every: int = DEFAULT_DECODE_EVERY, seed: int = 1) -> None:
        import torch
        from inference import build_inference_pipeline
        from inference.loading import ModelPaths
        from inference.presets import stream_config_for_mode

        if self.pipeline is not None and self.active_mode == mode:
            self.pipeline.config.decoder.decode_every = decode_every
            self.pipeline.config.seed = int(seed)
            return

        if self.pipeline is not None:
            del self.pipeline
            self.pipeline = None
            self.active_mode = None
            gc.collect()
            torch.cuda.empty_cache()

        self._ensure_mode_weights(mode)
        config = stream_config_for_mode(
            mode,
            device="cuda:0",
            seed=int(seed),
            decode_every=decode_every,
            tiny_decoder_mode="auto",
            tiny_decoder_channels_last=True,
            attn_kernel=self.attn_kernel,
            # Color correction is executed on GPU inside _GpuWaveletNvencSegmentWriter (identical 5-level wavelet math).
            color_correction=False,
        )
        paths = ModelPaths(
            dit=str(Path(WEIGHTS_DIR) / mode / "dit.safetensors"),
            lq_projection=str(Path(WEIGHTS_DIR) / mode / "lq_proj_in.safetensors"),
            context=str(Path(FLASHVSR_CODE_DIR) / "prompt_tensor" / "posi_prompt.pth"),
            tiny_decoder=str(Path(WEIGHTS_DIR) / "TCDecoder.ckpt"),
        )
        self.pipeline = build_inference_pipeline(config, paths)
        self.active_mode = mode
        torch.cuda.synchronize()

    def warmup_triton_shapes(self, shapes: Tuple[Tuple[int, int], ...] = ((1152, 1920), (1536, 2560))) -> float:
        """Pre-compile Triton block-sparse kernels for 1080p & 2K shapes inside GPU Snapshot."""
        import torch
        from inference.preprocessing import TemporalVideoStream

        t0 = time.perf_counter()
        self.pipeline.config.decoder.decode_every = 8
        with torch.inference_mode():
            for h, w in shapes:
                dummy = torch.zeros((1, 3, 5, h, w), dtype=torch.bfloat16)
                stream = TemporalVideoStream(iter([dummy]), compression=4, model_compression=4)
                try:
                    self.pipeline.runner.run(stream, None)
                finally:
                    stream.close()
                    del dummy
        self.pipeline.config.decoder.decode_every = DEFAULT_DECODE_EVERY
        gc.collect()
        torch.cuda.empty_cache()
        torch.cuda.synchronize()
        return round(time.perf_counter() - t0, 2)
