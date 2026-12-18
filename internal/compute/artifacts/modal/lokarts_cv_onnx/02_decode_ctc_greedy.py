def _decode_ctc_greedy(logits_2d: Any, charset: list[str]) -> tuple[str, float]:
    indices = logits_2d.argmax(axis=-1)
    scores = logits_2d.max(axis=-1)
    chars: list[str] = []
    confs: list[float] = []
    prev_idx = -1
    charset_len = len(charset)
    for idx_val, sc in zip(indices.tolist(), scores.tolist()):
        if idx_val > 0 and idx_val != prev_idx and idx_val < charset_len:
            chars.append(charset[idx_val])
            confs.append(float(sc))
        prev_idx = idx_val
    text = "".join(chars).strip()
    avg_conf = (sum(confs) / len(confs)) if confs else 0.0
    return text, avg_conf


app = modal.App(APP_NAME)
weights_vol = modal.Volume.from_name(VOLUME_NAME, create_if_missing=True)
auth_secret = modal.Secret.from_name(AUTH_SECRET_NAME)

cpu_image = modal.Image.debian_slim(python_version="3.11").pip_install(
    "fastapi[standard]==0.115.12",
    "httpx==0.28.1",
)
if PROXY_AUTH:
    cpu_image = cpu_image.env({"RELAYMUX_PROXY_AUTH": "true"})

gpu_image = (
    modal.Image.debian_slim(python_version="3.11")
    .pip_install(
        "onnxruntime-gpu==1.21.0",
        "nvidia-cublas-cu12>=12.4,<13",
        "nvidia-cuda-nvrtc-cu12>=12.4,<13",
        "nvidia-cuda-runtime-cu12>=12.4,<13",
        "nvidia-cudnn-cu12>=9.0,<10",
        "nvidia-cufft-cu12>=11.0,<12",
        "nvidia-curand-cu12>=10.3,<11",
        "numpy==2.2.4",
        "pillow==11.1.0",
        "opencv-python-headless==4.11.0.86",
        "pyclipper==1.3.0.post6",
        "httpx==0.28.1",
    )
    .run_commands(
        "python -c 'import glob, pathlib; "
        "dirs = sorted({str(pathlib.Path(p).parent) for p in glob.glob(\"/usr/local/lib/python3.11/site-packages/nvidia/*/lib/*.so*\")}); "
        "pathlib.Path(\"/etc/ld.so.conf.d/nvidia-pip.conf\").write_text(\"\\n\".join(dirs) + \"\\n\")' && ldconfig"
    )
)


@app.function(
    image=cpu_image,
    cpu=2.0,
    memory=1024,
    volumes={WEIGHTS_ROOT: weights_vol},
    secrets=[auth_secret],
    timeout=900,
)
def download_weights() -> str:
    """Populate `/models/lokarts-cv` on CPU (0 GPU seconds billed) with SHA-256 verification."""
    report = ensure_cv_weights(weights_dir=WEIGHTS_DIR)
    weights_vol.commit()
    return json.dumps(report, ensure_ascii=False)


@app.cls(
    image=gpu_image,
    gpu=GPU_SPEC,
    cpu=WORKER_CPU,
    memory=WORKER_MEMORY_MIB,
    volumes={WEIGHTS_ROOT: weights_vol},
    secrets=[auth_secret],
    scaledown_window=SCALEDOWN_WINDOW,
    max_containers=MAX_CONTAINERS,
    timeout=120,
    enable_memory_snapshot=ENABLE_GPU_SNAPSHOT,
    experimental_options={"enable_gpu_snapshot": ENABLE_GPU_SNAPSHOT},
)
@modal.concurrent(max_inputs=2)
class LokartsCvOnnxWorker:
    def _warmup_sessions(self) -> None:
        """Run one lightweight dummy pass on all 4 models so GPU Snapshot captures every CUDA graph."""
        import numpy as np

        if "ben2" in self.sessions:
            sess = self.sessions["ben2"]
            sess.run(None, {sess.get_inputs()[0].name: np.zeros((1, 3, 1024, 1024), dtype=np.float32)})

        if "sam2_enc" in self.sessions and "sam2_dec" in self.sessions:
            enc = self.sessions["sam2_enc"]
            dec = self.sessions["sam2_dec"]
            enc_outs = enc.run(None, {enc.get_inputs()[0].name: np.zeros((1, 3, 1024, 1024), dtype=np.float32)})
            enc_map = {out.name: val for out, val in zip(enc.get_outputs(), enc_outs)}
            dec_feeds: dict[str, Any] = {}
            for dec_in in dec.get_inputs():
                if dec_in.name in enc_map:
                    dec_feeds[dec_in.name] = enc_map[dec_in.name]
                elif dec_in.name == "input_points":
                    dec_feeds[dec_in.name] = np.array([[[[512.0, 512.0]]]], dtype=np.float32)
                elif dec_in.name == "input_labels":
                    dec_feeds[dec_in.name] = np.array([[[1]]], dtype=np.int64)
                elif dec_in.name == "input_boxes":
                    dec_feeds[dec_in.name] = np.zeros((1, 0, 4), dtype=np.float32)
            dec.run(None, dec_feeds)

        if "depth" in self.sessions:
            sess = self.sessions["depth"]
            sess.run(None, {sess.get_inputs()[0].name: np.zeros((1, 3, 518, 518), dtype=np.float32)})

        if "ocr_det" in self.sessions:
            sess = self.sessions["ocr_det"]
            sess.run(None, {sess.get_inputs()[0].name: np.zeros((1, 3, 640, 640), dtype=np.float32)})

        if "ocr_rec" in self.sessions:
            sess = self.sessions["ocr_rec"]
            sess.run(None, {sess.get_inputs()[0].name: np.zeros((1, 3, OCR_REC_HEIGHT, 320), dtype=np.float32)})

    @modal.enter(snap=ENABLE_GPU_SNAPSHOT)
    def load_sessions(self) -> None:
        import onnxruntime as ort

        if hasattr(ort, "preload_dlls"):
            try:
                ort.preload_dlls(cuda=True, cudnn=True)
            except Exception:
                pass

        providers = [
            ("CUDAExecutionProvider", {"arena_extend_strategy": "kSameAsRequested"}),
            "CPUExecutionProvider",
        ]
        opts = ort.SessionOptions()
        opts.graph_optimization_level = ort.GraphOptimizationLevel.ORT_ENABLE_ALL
        base = Path(WEIGHTS_DIR)
        if not (base / "ben2/ben2_base.onnx").is_file() or not (
            (base / "sam2.1_hiera_tiny/vision_encoder_fp16.onnx").is_file()
            or (base / "web-fp16/sam2_vision_encoder_fp16.onnx").is_file()
            or (base / "sam2.1_hiera_tiny/vision_encoder_int8.onnx").is_file()
        ):
            ensure_cv_weights(weights_dir=base)
            weights_vol.commit()

        def _first_existing(*rels: str) -> Path | None:
            for rel in rels:
                cand = base / rel
                if cand.is_file():
                    return cand
            return None

        self.sessions: dict[str, Any] = {}
        candidates = {
            "ben2": _first_existing("ben2/ben2_base.onnx"),
            "sam2_enc": _first_existing(
                "sam2.1_hiera_tiny/vision_encoder_fp16.onnx",
                "web-fp16/sam2_vision_encoder_fp16.onnx",
                "sam2.1_hiera_tiny/vision_encoder_int8.onnx",
            ),
            "sam2_dec": _first_existing("sam2.1_hiera_tiny/prompt_encoder_mask_decoder_fp16.onnx"),
            "depth": _first_existing("depth-anything-v2/depth_anything_v2_small_fp16.onnx"),
            "ocr_det": _first_existing("ppocrv5/ppocrv5_det.onnx", "ppocrv5/det_mobile.onnx"),
            "ocr_rec": _first_existing("ppocrv5/ppocrv5_rec.onnx", "ppocrv5/rec_mobile.onnx"),
        }
        for key, path in candidates.items():
            if path is not None and path.is_file():
                sess_providers = ["CPUExecutionProvider"] if "_int8" in path.name else providers
                self.sessions[key] = ort.InferenceSession(str(path), opts, providers=sess_providers)
        keys_path = _first_existing("ppocrv5/ppocrv5_dict.txt", "ppocrv5/ppocr_keys_v5.txt")
        self.ocr_charset: list[str] = (
            ["", *keys_path.read_text(encoding="utf-8").splitlines(), " "]
            if keys_path is not None and keys_path.is_file()
            else [""]
        )

        self._warmup_sessions()
        print(
            "[lokarts-cv] ready providers:",
            {k: s.get_providers()[0] for k, s in self.sessions.items()},
            flush=True,
        )

    @modal.method()
    def run_ben2(self, image_bytes: bytes) -> dict[str, Any]:
        import numpy as np
        from PIL import Image

        if "ben2" not in self.sessions:
            raise RuntimeError("BEN2 ONNX weight missing in shared volume")
        t0 = time.perf_counter()
        img = Image.open(io.BytesIO(image_bytes)).convert("RGB")
        orig_w, orig_h = img.size
        arr = np.asarray(img.resize((1024, 1024), Image.Resampling.BILINEAR), dtype=np.float32) / 255.0
        mean = np.array([0.485, 0.456, 0.406], dtype=np.float32)
        std = np.array([0.229, 0.224, 0.225], dtype=np.float32)
        inp = np.transpose((arr - mean) / std, (2, 0, 1))[None, :, :, :].astype(np.float32)

        sess = self.sessions["ben2"]
        raw = sess.run(None, {sess.get_inputs()[0].name: inp})[0].astype(np.float32).reshape(1024, 1024)
        if raw.min() < -0.05 or raw.max() > 1.05:
            probs = 1.0 / (1.0 + np.exp(-np.clip(raw, -20.0, 20.0)))
        else:
            probs = np.clip(raw, 0.0, 1.0)
        alpha = Image.fromarray(np.round(probs * 255.0).astype(np.uint8), mode="L").resize(
            (orig_w, orig_h), Image.Resampling.BILINEAR
        )
        buf = io.BytesIO()
        alpha.save(buf, format="PNG", compress_level=1)
        png_bytes = buf.getvalue()
        return {
            "alpha_png_b64": base64.b64encode(png_bytes).decode("ascii"),
            "sha256": hashlib.sha256(png_bytes).hexdigest(),
            "width": orig_w,
            "height": orig_h,
            "gpu_seconds": round(time.perf_counter() - t0, 3),
        }

    @modal.method()
    def run_depth(self, image_bytes: bytes, depth_encoding: str = "u16rg") -> dict[str, Any]:
        import cv2
        import numpy as np
        from PIL import Image

        if "depth" not in self.sessions:
            raise RuntimeError("Depth-Anything-V2 ONNX weight missing in shared volume")
        t0 = time.perf_counter()
        enc_mode = "u8" if str(depth_encoding or "u16rg").strip().lower() == "u8" else "u16rg"
        img = Image.open(io.BytesIO(image_bytes)).convert("RGB")
        orig_w, orig_h = img.size
        arr = np.asarray(img.resize((518, 518), Image.Resampling.BILINEAR), dtype=np.float32) / 255.0
        mean = np.array([0.485, 0.456, 0.406], dtype=np.float32)
        std = np.array([0.229, 0.224, 0.225], dtype=np.float32)
        inp = np.transpose((arr - mean) / std, (2, 0, 1))[None, :, :, :].astype(np.float32)

        sess = self.sessions["depth"]
        raw = sess.run(None, {sess.get_inputs()[0].name: inp})[0].astype(np.float32).squeeze()
        lo, hi = float(np.percentile(raw, 1)), float(np.percentile(raw, 99))
        norm = np.clip((raw - lo) / max(hi - lo, 1e-6), 0.0, 1.0).astype(np.float32)
        # Upsample continuous float32 depth BEFORE quantization so u16rg high/low bytes stay exact
        norm_full = cv2.resize(norm, (orig_w, orig_h), interpolation=cv2.INTER_LINEAR)
        norm_full = np.clip(norm_full, 0.0, 1.0)

        if enc_mode == "u8":
            depth_img = Image.fromarray(np.round(norm_full * 255.0).astype(np.uint8), mode="L")
        else:
            u16 = np.clip(np.round(norm_full * 65535.0), 0, 65535).astype(np.uint16)
            r_hi = (u16 >> 8).astype(np.uint8)
            g_lo = (u16 & 0xFF).astype(np.uint8)
            b_zero = np.zeros_like(r_hi)
            depth_img = Image.fromarray(np.stack([r_hi, g_lo, b_zero], axis=-1), mode="RGB")

        buf = io.BytesIO()
        depth_img.save(buf, format="PNG", compress_level=1)
        png_bytes = buf.getvalue()
        return {
            "depth_png_b64": base64.b64encode(png_bytes).decode("ascii"),
            "encoding": enc_mode,
            "width": orig_w,
            "height": orig_h,
            "gpu_seconds": round(time.perf_counter() - t0, 3),
        }

    @modal.method()
    def run_sam2(
        self,
        image_bytes: bytes,
        points: list[dict[str, Any]] | None = None,
        box: dict[str, Any] | list[float] | None = None,
    ) -> dict[str, Any]:
        import cv2
        import numpy as np
        from PIL import Image

        if "sam2_enc" not in self.sessions or "sam2_dec" not in self.sessions:
            raise RuntimeError("SAM 2.1 FP16 ONNX weights missing in shared volume")
        t0 = time.perf_counter()
        img = Image.open(io.BytesIO(image_bytes)).convert("RGB")
        orig_w, orig_h = img.size
        arr = np.asarray(img.resize((1024, 1024), Image.Resampling.BILINEAR), dtype=np.float32) / 255.0
        mean = np.array([0.485, 0.456, 0.406], dtype=np.float32)
        std = np.array([0.229, 0.224, 0.225], dtype=np.float32)
        inp = np.transpose((arr - mean) / std, (2, 0, 1))[None, :, :, :].astype(np.float32)

        enc = self.sessions["sam2_enc"]
        enc_outs = enc.run(None, {enc.get_inputs()[0].name: inp})
        enc_map = {out.name: val for out, val in zip(enc.get_outputs(), enc_outs)}

        input_points, input_labels, input_boxes = _build_sam2_prompt_tensors(points, box, orig_w, orig_h)

        dec = self.sessions["sam2_dec"]
        dec_feeds: dict[str, Any] = {}
        for dec_in in dec.get_inputs():
            if dec_in.name in enc_map:
                dec_feeds[dec_in.name] = enc_map[dec_in.name]
            elif dec_in.name == "input_points":
                dec_feeds[dec_in.name] = input_points
            elif dec_in.name == "input_labels":
                dec_feeds[dec_in.name] = input_labels
            elif dec_in.name == "input_boxes":
                dec_feeds[dec_in.name] = input_boxes
            elif "mask_input" in dec_in.name:
                dec_feeds[dec_in.name] = np.zeros((1, 1, 256, 256), dtype=np.float32)
            elif "has_mask" in dec_in.name:
                dec_feeds[dec_in.name] = np.zeros((1,), dtype=np.float32)

        dec_outs = dec.run(None, dec_feeds)
        out_map = {out.name: val for out, val in zip(dec.get_outputs(), dec_outs)}
        iou_scores = np.asarray(out_map.get("iou_scores", dec_outs[0]), dtype=np.float32)
        pred_masks = np.asarray(out_map.get("pred_masks", dec_outs[1]), dtype=np.float32)

        # iou_scores: [1, K, num_masks], pred_masks: [1, K, num_masks, H, W]
        scores_0 = iou_scores[0] if iou_scores.ndim >= 2 else iou_scores.reshape(1, -1)
        flat_idx = int(np.argmax(scores_0))
        k_idx, m_idx = divmod(flat_idx, scores_0.shape[-1])
        best_iou = float(scores_0[k_idx, m_idx])
        mask_logits = pred_masks[0, k_idx, m_idx]
        upsampled_logits = cv2.resize(mask_logits, (orig_w, orig_h), interpolation=cv2.INTER_LINEAR)
        bin_mask = ((upsampled_logits > 0.0).astype(np.uint8) * 255)
        mask_img = Image.fromarray(bin_mask, mode="L")
        buf = io.BytesIO()
        mask_img.save(buf, format="PNG", compress_level=1)
        png_bytes = buf.getvalue()
        return {
            "mask_png_b64": base64.b64encode(png_bytes).decode("ascii"),
            "sha256": hashlib.sha256(png_bytes).hexdigest(),
            "iou_score": round(best_iou, 4),
            "width": orig_w,
            "height": orig_h,
            "gpu_seconds": round(time.perf_counter() - t0, 3),
        }

    @modal.method()
    def run_ocr(self, image_bytes: bytes) -> dict[str, Any]:
        import cv2
        import numpy as np
        from PIL import Image

        if "ocr_det" not in self.sessions or "ocr_rec" not in self.sessions:
            raise RuntimeError("PP-OCRv5 Mobile ONNX weights missing in shared volume")
        t0 = time.perf_counter()
        rgb = np.asarray(Image.open(io.BytesIO(image_bytes)).convert("RGB"))
        orig_h, orig_w = rgb.shape[:2]
        bgr = cv2.cvtColor(rgb, cv2.COLOR_RGB2BGR)

        max_side = max(orig_h, orig_w)
        scale = (OCR_DET_MAX_SIDE / float(max_side)) if max_side > OCR_DET_MAX_SIDE else 1.0
        det_w = max(32, int(round((orig_w * scale) / 32.0)) * 32)
        det_h = max(32, int(round((orig_h * scale) / 32.0)) * 32)
        det_resized = cv2.resize(bgr, (det_w, det_h), interpolation=cv2.INTER_LINEAR)
        mean = np.array([0.485, 0.456, 0.406], dtype=np.float32)
        std = np.array([0.229, 0.224, 0.225], dtype=np.float32)
        det_inp = np.transpose((det_resized.astype(np.float32) / 255.0 - mean) / std, (2, 0, 1))[
            None, :, :, :
        ].astype(np.float32)

        det_sess = self.sessions["ocr_det"]
        prob = np.asarray(det_sess.run(None, {det_sess.get_inputs()[0].name: det_inp})[0], dtype=np.float32)
        prob_2d = prob[0, 0] if prob.ndim == 4 else prob.squeeze()
        quads = _detect_dbnet_quads(prob_2d, orig_w, orig_h)[:OCR_REC_MAX_BOXES]

        prepared: list[tuple[int, Any, Any, int]] = []
        for idx, quad in enumerate(quads):
            crop = _warp_ocr_crop(bgr, quad)
            if crop is None:
                continue
            ch, cw = crop.shape[:2]
            target_w = max(16, min(OCR_REC_MAX_WIDTH, int(math.ceil((cw / float(max(ch, 1))) * OCR_REC_HEIGHT))))
            rec_resized = cv2.resize(crop, (target_w, OCR_REC_HEIGHT), interpolation=cv2.INTER_LINEAR)
            rec_norm = (rec_resized.astype(np.float32) / 255.0 - 0.5) / 0.5
            rec_chw = np.transpose(rec_norm, (2, 0, 1)).astype(np.float32)
            prepared.append((idx, quad, rec_chw, target_w))

        rec_sess = self.sessions["ocr_rec"]
        rec_in_name = rec_sess.get_inputs()[0].name
        decoded_by_idx: dict[int, tuple[Any, str, float]] = {}

        # Sort by width for tight mini-batching (minimal right zero-padding), then restore reading order
        width_sorted = sorted(prepared, key=lambda item: item[3])
        for start in range(0, len(width_sorted), OCR_REC_BATCH_SIZE):
            batch = width_sorted[start : start + OCR_REC_BATCH_SIZE]
            # Official PP-OCRv5 rec_image_shape=[3,48,320] requires batch width >= 320 to prevent stroke artifacts
            max_w = max(OCR_REC_MIN_WIDTH, max(item[3] for item in batch))
            batch_tensor = np.zeros((len(batch), 3, OCR_REC_HEIGHT, max_w), dtype=np.float32)
            for b_i, (_orig_i, _q, rec_chw, tw) in enumerate(batch):
                batch_tensor[b_i, :, :, :tw] = rec_chw
            logits_batch = np.asarray(rec_sess.run(None, {rec_in_name: batch_tensor})[0], dtype=np.float32)
            for b_i, (orig_i, quad, _rec_chw, _tw) in enumerate(batch):
                text, avg_conf = _decode_ctc_greedy(logits_batch[b_i], self.ocr_charset)
                if text and avg_conf >= OCR_REC_DROP_SCORE:
                    decoded_by_idx[orig_i] = (quad, text, avg_conf)

        items: list[dict[str, Any]] = []
        for idx in sorted(decoded_by_idx.keys()):
            quad, text, avg_conf = decoded_by_idx[idx]
            min_x = float(quad[:, 0].min())
            min_y = float(quad[:, 1].min())
            max_x = float(quad[:, 0].max())
            max_y = float(quad[:, 1].max())
            items.append({
                "text": text,
                "confidence": round(avg_conf, 4),
                "region": {
                    "x": round(min_x / float(orig_w), 6),
                    "y": round(min_y / float(orig_h), 6),
                    "w": round((max_x - min_x) / float(orig_w), 6),
                    "h": round((max_y - min_y) / float(orig_h), 6),
                },
                "quad": [
                    [round(float(px) / float(orig_w), 6), round(float(py) / float(orig_h), 6)]
                    for px, py in quad.tolist()
                ],
            })

        return {
            "width": orig_w,
            "height": orig_h,
            "items": items,
            "gpu_seconds": round(time.perf_counter() - t0, 3),
        }


@app.function(
    image=cpu_image,
    cpu=1.0,
    memory=512,
    volumes={WEIGHTS_ROOT: weights_vol},
    secrets=[auth_secret],
    scaledown_window=60,
)
@modal.asgi_app(requires_proxy_auth=PROXY_AUTH)
def web_app():
    import asyncio
    from fastapi import FastAPI, Header, HTTPException, Request, Response
    from fastapi.responses import JSONResponse

    api = FastAPI(title="Lokarts CV ONNX Worker API")

    @api.get("/health")
    async def health(authorization: str | None = Header(default=None)):
        return {
            "ok": True,
            "service": APP_NAME,
            "gpu_spec": GPU_SPEC,
            "max_containers": MAX_CONTAINERS,
            "gpu_awakened": False,
            "one_way_inputs_upload": True,
            "models": sorted(EXPECTED_MODEL_FILES.keys()),
            "endpoints": [
                "/v1/cv/infer",
                "/v1/cv/ben2",
                "/v1/cv/sam2",
                "/v1/cv/depth",
                "/v1/cv/ocr",
                "/v1/inputs",
            ],
        }

    @api.post("/v1/inputs")
    async def upload_input(
        request: Request,
        authorization: str | None = Header(default=None),
        content_type: str | None = Header(default=None),
        x_filename: str | None = Header(default=None),
        content_length: str | None = Header(default=None),
    ):
        global _LAST_INPUT_SWEEP_TS

        if content_length and content_length.isdigit() and int(content_length) > MAX_INPUT_BYTES:
            raise HTTPException(status_code=413, detail=f"Input exceeds {MAX_INPUT_BYTES} bytes")
        mime = (content_type or "application/octet-stream").split(";", 1)[0].strip().lower()
        ext = _pick_upload_ext(mime, x_filename or "")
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
                    if total > MAX_INPUT_BYTES:
                        raise HTTPException(status_code=413, detail=f"Input exceeds {MAX_INPUT_BYTES} bytes")
                    fh.write(chunk)
            if total == 0:
                raise HTTPException(status_code=400, detail="Uploaded input body is empty")
            os.replace(tmp_path, final_path)
        except Exception:
            tmp_path.unlink(missing_ok=True)
            raise

        now_ts = time.time()
        if now_ts - _LAST_INPUT_SWEEP_TS >= INPUT_SWEEP_INTERVAL_SEC:
            _LAST_INPUT_SWEEP_TS = now_ts
            await asyncio.to_thread(sweep_expired_uploaded_inputs)
        await asyncio.to_thread(weights_vol.commit)
        rel = final_path.resolve().relative_to(Path(WEIGHTS_ROOT).resolve()).as_posix()
        return JSONResponse(status_code=201, content={"uri": f"volume://{rel}", "size_bytes": total, "mime_type": mime})

    async def _resolve_image_bytes(body: dict[str, Any]) -> bytes:
        if isinstance(body.get("image_base64"), str) and body["image_base64"].strip():
            raw = body["image_base64"].strip()
            if "," in raw and raw.lower().startswith("data:"):
                raw = raw.split(",", 1)[1]
            data = base64.b64decode(raw, validate=False)
        elif isinstance(body.get("image_url"), str) and body["image_url"].strip().startswith("volume://"):
            try:
                data = await asyncio.to_thread(
                    consume_volume_input_bytes,
                    body["image_url"].strip(),
                    weights_root=WEIGHTS_ROOT,
                    inputs_root=INPUTS_DIR,
                    max_bytes=MAX_INPUT_BYTES,
                    vol=weights_vol,
                )
            except ValueError as exc:
                raise HTTPException(status_code=400, detail=str(exc)) from exc
        else:
            raise HTTPException(status_code=400, detail="Expected image_base64 or volume:// image_url")
        if not data or len(data) > MAX_INPUT_BYTES:
            raise HTTPException(status_code=413, detail="Invalid input image size")
        return data

    async def _dispatch_cv(task: str, body: dict[str, Any]) -> dict[str, Any]:
        clean_task = str(task or "").strip().lower()
        if clean_task not in SUPPORTED_CV_TASKS:
            raise HTTPException(
                status_code=400,
                detail=f"Unsupported CV task '{task}'. Expected one of: {', '.join(SUPPORTED_CV_TASKS)}",
            )
        data = await _resolve_image_bytes(body)
        worker = LokartsCvOnnxWorker()
        if clean_task == "ben2":
            call = await worker.run_ben2.spawn.aio(data)
        elif clean_task == "depth":
            enc = str(body.get("depth_encoding") or "u16rg").strip().lower()
            call = await worker.run_depth.spawn.aio(data, enc)
        elif clean_task == "sam2":
            points = body.get("points") if isinstance(body.get("points"), list) else None
            raw_box = body.get("box")
            box = raw_box if isinstance(raw_box, (dict, list)) else None
            call = await worker.run_sam2.spawn.aio(data, points, box)
        else:
            call = await worker.run_ocr.spawn.aio(data)
        return await queue_image(call, clean_task)

    @api.post("/v1/cv/infer")
    async def cv_infer(request: Request, authorization: str | None = Header(default=None)):
        body = await request.json()
        if not isinstance(body, dict):
            raise HTTPException(status_code=400, detail="JSON object body required")
        result = await _dispatch_cv(str(body.get("task") or ""), body)
        return result

    queue_image = install_image_tasks(api)
    return api
