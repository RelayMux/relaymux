    @modal.enter(snap=ENABLE_GPU_SNAPSHOT)
    def load_model(self) -> None:
        import gc
        import torch
        from PIL import Image

        if MING_CODE_DIR not in sys.path:
            sys.path.insert(0, MING_CODE_DIR)

        torch.backends.cuda.matmul.allow_tf32 = True
        torch.backends.cudnn.allow_tf32 = True

        os.makedirs(MODEL_DIR, exist_ok=True)
        model_path = Path(MODEL_DIR)
        required_markers = (
            model_path / "config.json",
            model_path / "mllm" / "config.json",
            model_path / "mllm" / "tokenizer.json",
            model_path / "transformer" / "config.json",
            model_path / "vae" / "config.json",
        )
        if not all(p.is_file() for p in required_markers):
            from huggingface_hub import snapshot_download

            hf_tok = os.environ.get("HF_TOKEN") or None
            snapshot_download(
                repo_id=MODEL_ID,
                local_dir=MODEL_DIR,
                token=hf_tok,
                ignore_patterns=["*.md", "assets/*"],
            )
            weights_vol.commit()

        # BailingMoeV2 implements flash_attention_2 and eager ONLY (rejects "sdpa" at load time).
        attn_impl = "eager"
        try:
            import flash_attn  # noqa: F401
            from transformers.utils import is_flash_attn_2_available

            if is_flash_attn_2_available():
                attn_impl = "flash_attention_2"
        except Exception as fa_exc:
            print(f"[ming-design-layer] flash_attn unavailable, falling back to eager: {fa_exc}", flush=True)
            attn_impl = "eager"

        from inference_profile import load_checkpoint_capabilities
        from mllm_device_map import build_mllm_device_plan, load_mllm_num_hidden_layers
        from modeling_bailingmm2 import BailingMM2NativeForConditionalGeneration
        from processing_bailingmm2 import load_bailingmm2_processor

        t_load = time.perf_counter()
        self.attn_impl = attn_impl
        self.profile = load_checkpoint_capabilities(model_path)
        self.processor = load_bailingmm2_processor(model_path / "mllm")

        num_hidden_layers = load_mllm_num_hidden_layers(model_path / "mllm")
        device_plan = build_mllm_device_plan(num_hidden_layers, 1)
        self.model = BailingMM2NativeForConditionalGeneration.from_pretrained(
            MODEL_DIR,
            torch_dtype=torch.bfloat16,
            attn_implementation=attn_impl,
            load_image_gen=True,
            image_gen_device="cuda:0",
            device_map=device_plan.device_map,
        )
        self.model.eval()

        diff_loss = getattr(self.model, "diffusion_loss", None)
        if diff_loss is not None and hasattr(getattr(diff_loss, "pipelines", None), "set_progress_bar_config"):
            diff_loss.pipelines.set_progress_bar_config(disable=True)

        self.dit_attn_backend = self._install_accelerations()

        load_s = round(time.perf_counter() - t_load, 2)
        warmup_s = 0.0
        try:
            t_warm = time.perf_counter()
            warm_img = Image.new("RGBA", (256, 256), (128, 128, 128, 255))
            _ = self._run_layer_decompose_in_memory(
                pil_img=warm_img,
                prompt="Decompose this image into 2 layers.",
                resolution=512,
                steps=2,
                cfg=2.0,
                seed=0,
                num_layers=2,
                fbc_threshold=0.0,
            )
            warmup_s = round(time.perf_counter() - t_warm, 2)
        except Exception as warm_exc:
            print(f"[ming-design-layer] WARNING: snapshot micro-warmup skipped: {warm_exc}", flush=True)
        finally:
            self._reset_infer_state()
            gc.collect()
            if torch.cuda.is_available():
                torch.cuda.empty_cache()

        alloc_gb = torch.cuda.memory_allocated(0) / (1024 ** 3) if torch.cuda.is_available() else 0.0
        total_gb = torch.cuda.get_device_properties(0).total_memory / (1024 ** 3) if torch.cuda.is_available() else 0.0
        print(
            f"[ming-design-layer] ready mllm_attn={attn_impl} dit_attn={self.dit_attn_backend} load_s={load_s:.2f}s warmup_s={warmup_s:.2f}s vram_alloc={alloc_gb:.2f}GB/{total_gb:.1f}GB",
            flush=True,
        )

    @modal.method()
    def split_layers(
        self,
        image_bytes: bytes,
        layers: int = 4,
        resolution: int = 1024,
        prompt: str = "",
        tight_crop: bool = True,
        seed: int | None = None,
        num_inference_steps: int = 12,
        cfg_scale: float = 2.0,
        alpha_threshold: int = 12,
        fbc_threshold: float = 0.09,
    ) -> dict[str, Any]:
        if MING_CODE_DIR not in sys.path:
            sys.path.insert(0, MING_CODE_DIR)

        import numpy as np
        from PIL import Image

        t0 = time.perf_counter()
        clean_prompt, effective_layers = _resolve_prompt_and_layers(prompt, layers)
        res_bucket = 512 if int(resolution) <= 512 else 1024
        safe_steps = max(4, min(50, int(num_inference_steps)))
        safe_cfg = max(1.0, min(10.0, float(cfg_scale)))
        safe_alpha = max(1, min(128, int(alpha_threshold)))
        safe_fbc = max(0.0, min(0.30, float(fbc_threshold)))
        effective_seed = int(seed) if seed is not None else int(time.time() * 1000) % 2_147_483_647

        src_img = Image.open(io.BytesIO(image_bytes)).convert("RGBA")
        if max(src_img.width, src_img.height) > 2048:
            src_img.thumbnail((2048, 2048), Image.Resampling.LANCZOS)

        images, skipped_steps = self._run_layer_decompose_in_memory(
            pil_img=src_img,
            prompt=clean_prompt,
            resolution=res_bucket,
            steps=safe_steps,
            cfg=safe_cfg,
            seed=effective_seed,
            num_layers=effective_layers,
            fbc_threshold=safe_fbc,
        )

        if not images or len(images) < 2:
            raise RuntimeError(
                f"Ming-Image layer-decompose returned insufficient outputs ({len(images) if images else 0})"
            )

        # CRITICAL: images[0] is full composite reconstruction -> discard!
        # images[1:] are ordered FRONT-TO-BACK (images[1] = topmost front, images[-1] = background).
        # Reverse images[1:] so ordered_layers[0] is background and ordered_layers[1:] are bottom-to-top foregrounds!
        ordered_layers = list(reversed(images[1:]))
        canvas_w, canvas_h = ordered_layers[0].size
        out_layers: list[dict[str, Any]] = []

        for idx, pil_layer in enumerate(ordered_layers):
            rgba_img = pil_layer.convert("RGBA")
            w, h = rgba_img.size
            role = "background" if idx == 0 else "foreground"
            bounds = {"x": 0.0, "y": 0.0, "w": 1.0, "h": 1.0}
            out_img = rgba_img
            already_cropped = False

            if role == "foreground":
                arr = np.asarray(rgba_img)
                alpha = arr[:, :, 3]
                ys, xs = np.where(alpha >= safe_alpha)
                if ys.size == 0 or xs.size == 0:
                    if tight_crop:
                        continue
                elif tight_crop:
                    min_x, max_x = int(xs.min()), int(xs.max())
                    min_y, max_y = int(ys.min()), int(ys.max())
                    crop_w = max_x - min_x + 1
                    crop_h = max_y - min_y + 1
                    out_img = rgba_img.crop((min_x, min_y, max_x + 1, max_y + 1))
                    bounds = {
                        "x": round(min_x / w, 4),
                        "y": round(min_y / h, 4),
                        "w": round(crop_w / w, 4),
                        "h": round(crop_h / h, 4),
                    }
                    already_cropped = True

            buf = io.BytesIO()
            out_img.save(buf, format="PNG", compress_level=1)
            b64 = base64.b64encode(buf.getvalue()).decode("ascii")
            out_layers.append(
                {
                    "layer_index": len(out_layers),
                    "role": role,
                    "b64_json": b64,
                    "mime_type": "image/png",
                    "width": out_img.width,
                    "height": out_img.height,
                    "bounds": bounds,
                    "already_cropped": already_cropped,
                }
            )

        gpu_seconds = round(time.perf_counter() - t0, 3)
        print(
            f"[ming-design-layer] split done res={res_bucket} layers_req={effective_layers} layers_out={len(out_layers)} steps={safe_steps} fbc={safe_fbc:.2f} skipped={skipped_steps} gpu_s={gpu_seconds:.3f}s",
            flush=True,
        )
        return {
            "canvas": {"width": canvas_w, "height": canvas_h},
            "layers": out_layers,
            "seed": effective_seed,
            "gpu_seconds": gpu_seconds,
        }


@app.function(
    image=cpu_image,
    cpu=1.0,
    memory=1024,
    volumes={WEIGHTS_ROOT: weights_vol},
    secrets=[auth_secret],
    scaledown_window=60,
)
@modal.asgi_app(requires_proxy_auth=PROXY_AUTH)
def web_app():
    import asyncio
    from fastapi import FastAPI, Header, HTTPException, Request, Response
    from fastapi.responses import JSONResponse

    api = FastAPI(title="Model Worker API")

    @api.get("/health")
    async def health(authorization: str | None = Header(default=None)):
        return {
            "ok": True,
            "service": APP_NAME,
            "model": "ming-image-design-layer",
            "gpu_awakened": False,
            "one_way_inputs_upload": True,
            "max_input_upload_bytes": MAX_INPUT_BYTES,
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

        if content_length:
            try:
                if int(content_length) > MAX_INPUT_BYTES:
                    raise HTTPException(
                        status_code=413,
                        detail=f"Input file exceeds max limit ({MAX_INPUT_BYTES} bytes)",
                    )
            except ValueError:
                pass

        mime = (content_type or "application/octet-stream").split(";", 1)[0].strip().lower() or "application/octet-stream"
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
                        raise HTTPException(
                            status_code=413,
                            detail=f"Input file exceeds max limit ({MAX_INPUT_BYTES} bytes)",
                        )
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
        return JSONResponse(
            status_code=201,
            content={
                "uri": f"volume://{rel}",
                "size_bytes": total,
                "mime_type": mime,
                "expires_in_sec": INPUT_UPLOAD_TTL_SEC,
            },
        )

    @api.post("/v1/images/layer-split")
    async def split_image(request: Request, authorization: str | None = Header(default=None)):
        body = await request.json()

        image_bytes: bytes | None = None
        if isinstance(body.get("image_base64"), str) and body["image_base64"].strip():
            raw_b64 = body["image_base64"].strip()
            if "," in raw_b64 and raw_b64.lower().startswith("data:"):
                raw_b64 = raw_b64.split(",", 1)[1]
            try:
                image_bytes = base64.b64decode(raw_b64, validate=False)
            except Exception as exc:
                raise HTTPException(status_code=400, detail=f"Invalid image_base64: {exc}") from exc
        if not image_bytes:
            raise HTTPException(status_code=400, detail="Missing image_base64")
        if len(image_bytes) > MAX_INPUT_BYTES:
            raise HTTPException(status_code=413, detail=f"Input image exceeds {MAX_INPUT_BYTES} bytes limit")

        raw_res = body.get("resolution")
        res_val = int(str(raw_res).strip()) if raw_res is not None and str(raw_res).strip().isdigit() else 1024

        raw_steps = body.get("num_inference_steps") if body.get("num_inference_steps") is not None else body.get("steps")
        steps_val = int(raw_steps) if raw_steps is not None else 12

        raw_cfg = body.get("cfg_scale") if body.get("cfg_scale") is not None else body.get("true_cfg_scale")
        cfg_val = float(raw_cfg) if raw_cfg is not None else 2.0

        raw_fbc = body.get("fbc_threshold")
        fbc_val = float(raw_fbc) if raw_fbc is not None else 0.09

        raw_tc = body.get("tight_crop", True)
        tight_crop = (
            raw_tc.strip().lower() not in ("0", "false", "no", "off")
            if isinstance(raw_tc, str)
            else bool(raw_tc)
        )

        raw_seed = body.get("seed")
        seed_val = int(raw_seed) if raw_seed is not None and str(raw_seed).strip() != "" else None

        worker = MingDesignLayerWorker()
        call = await worker.split_layers.spawn.aio(
            image_bytes=image_bytes,
            layers=int(body.get("layers") if body.get("layers") is not None else 4),
            resolution=res_val,
            prompt=str(body.get("prompt") or ""),
            tight_crop=tight_crop,
            seed=seed_val,
            num_inference_steps=steps_val,
            cfg_scale=cfg_val,
            alpha_threshold=int(body.get("alpha_threshold") if body.get("alpha_threshold") is not None else 12),
            fbc_threshold=fbc_val,
        )
        return await queue_image(call)

    queue_image = install_image_tasks(api)
    return api
