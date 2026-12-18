    @modal.enter(snap=ENABLE_GPU_SNAPSHOT)
    def load_model(self) -> None:
        import torch
        from diffusers import QwenImageLayeredPipeline

        torch.backends.cuda.matmul.allow_tf32 = True
        torch.backends.cudnn.allow_tf32 = True

        os.makedirs(MODEL_DIR, exist_ok=True)
        has_local = os.path.exists(os.path.join(MODEL_DIR, "model_index.json"))
        hf_tok = os.environ.get("HF_TOKEN") or None
        if has_local and (
            not os.path.exists(os.path.join(MODEL_DIR, "tokenizer", "merges.txt"))
            or not os.path.exists(os.path.join(MODEL_DIR, "processor", "merges.txt"))
        ):
            from huggingface_hub import snapshot_download

            snapshot_download(
                repo_id=MODEL_ID,
                local_dir=MODEL_DIR,
                token=hf_tok,
                allow_patterns=["*.txt", "*.json"],
            )
            weights_vol.commit()
        local_source = MODEL_DIR if has_local else MODEL_ID
        self.pipe = QwenImageLayeredPipeline.from_pretrained(
            local_source,
            torch_dtype=torch.bfloat16,
            low_cpu_mem_usage=True,
            token=hf_tok if local_source == MODEL_ID else None,
        )

        # Optional 0s hot-toggleable 8-step Lightning LoRA: load BEFORE FP8 quantization so PEFT wraps clean nn.Linear
        self._lightning_loaded = False
        self._lightning_active = False
        lora_path = os.path.join(LORA_DIR, LORA_FILENAME)
        try:
            if not os.path.exists(lora_path) or os.path.getsize(lora_path) == 0:
                from huggingface_hub import hf_hub_download

                os.makedirs(LORA_DIR, exist_ok=True)
                hf_hub_download(
                    repo_id=LORA_REPO,
                    filename=LORA_FILENAME,
                    local_dir=LORA_DIR,
                    token=hf_tok,
                )
                weights_vol.commit()
            if os.path.exists(lora_path) and os.path.getsize(lora_path) > 0 and hasattr(self.pipe, "load_lora_weights"):
                self.pipe.load_lora_weights(
                    LORA_DIR,
                    weight_name=LORA_FILENAME,
                    adapter_name="lightning_8steps",
                )
                if hasattr(self.pipe, "disable_lora"):
                    self.pipe.disable_lora()
                elif hasattr(self.pipe.transformer, "disable_adapters"):
                    self.pipe.transformer.disable_adapters()
                self.pipe.transformer.to(dtype=torch.bfloat16)
                self._lightning_loaded = True
                print(f"[qwen-layered] preloaded optional LoRA {LORA_FILENAME} (disabled by default)", flush=True)
        except Exception as lora_exc:
            self._lightning_loaded = False
            try:
                if hasattr(self.pipe, "unload_lora_weights"):
                    self.pipe.unload_lora_weights()
            except Exception:
                pass
            print(f"[qwen-layered] optional Lightning LoRA load skipped (base 20-step mode unaffected): {lora_exc}", flush=True)

        # Qwen-Image-Layered BF16 totals 57.7GB (transformer 40.9GB + Qwen2.5-VL text_encoder 16.6GB + VAE 0.25GB)
        total_vram_gb = torch.cuda.get_device_properties(0).total_memory / (1024 ** 3)
        major, minor = torch.cuda.get_device_capability(0)
        sm_str = f"{major}.{minor}"
        self.full_cuda = False

        if total_vram_gb >= 70:
            # H100 / A100-80GB: 100% lossless native BF16 resident on CUDA (~54.6GB loaded, ~58.8GB peak — faster & crisper alpha than eager FP8!)
            self.pipe.to("cuda")
            self.full_cuda = True
            alloc_gb = torch.cuda.memory_allocated(0) / (1024 ** 3)
            print(
                f"[qwen-layered] full_cuda=True mode=bf16_full_cuda sm={sm_str} vram_alloc={alloc_gb:.2f}GB/{total_vram_gb:.1f}GB",
                flush=True,
            )
        elif total_vram_gb >= 44:
            # L40S 48GB: quantize ONLY transformer weights via FP8 weight-only (~20.5GB), keeping activations, Qwen2.5-VL text_encoder (16.6GB) & VAE (0.25GB) in pure BF16 for crisp alpha & zero CPU offload
            quant_started = False
            try:
                import gc
                import torchao.quantization as tao_quant
                from torchao.quantization import quantize_

                if hasattr(tao_quant, "Float8WeightOnlyConfig"):
                    fp8_cfg = tao_quant.Float8WeightOnlyConfig()
                elif hasattr(tao_quant, "float8_weight_only"):
                    fp8_cfg = tao_quant.float8_weight_only()
                else:
                    raise RuntimeError("torchao.quantization missing Float8WeightOnlyConfig / float8_weight_only")

                def _fp8_filter_fn(mod: torch.nn.Module, fqn: str) -> bool:
                    if not isinstance(mod, torch.nn.Linear):
                        return False
                    if "lora_A" in fqn or "lora_B" in fqn:
                        return False
                    if mod.in_features % 16 != 0 or mod.out_features % 16 != 0:
                        return False
                    return True

                self.pipe.transformer.to("cuda")
                quant_started = True
                quantize_(self.pipe.transformer, fp8_cfg, filter_fn=_fp8_filter_fn)
                gc.collect()
                torch.cuda.empty_cache()
                self.pipe.text_encoder.to("cuda")
                self.pipe.vae.to("cuda")
                torch.cuda.empty_cache()
                self.full_cuda = True
                alloc_gb = torch.cuda.memory_allocated(0) / (1024 ** 3)
                print(
                    f"[qwen-layered] full_cuda=True mode=fp8_weight_only_transformer_bf16_te_vae sm={sm_str} vram_alloc={alloc_gb:.2f}GB/{total_vram_gb:.1f}GB",
                    flush=True,
                )
            except Exception as fp8_exc:
                print(
                    f"[qwen-layered] FP8 weight-only transformer quantization failed (sm={sm_str}), falling back to model_cpu_offload: {fp8_exc}",
                    flush=True,
                )
                import gc

                if quant_started:
                    del self.pipe
                    gc.collect()
                    torch.cuda.empty_cache()
                    self.pipe = QwenImageLayeredPipeline.from_pretrained(
                        local_source,
                        torch_dtype=torch.bfloat16,
                        low_cpu_mem_usage=True,
                        token=hf_tok if local_source == MODEL_ID else None,
                    )
                    self._lightning_loaded = False
                    self._lightning_active = False
                else:
                    try:
                        self.pipe.to("cpu")
                    except Exception:
                        pass
                    gc.collect()
                    torch.cuda.empty_cache()
                self.pipe.enable_model_cpu_offload()
                self.full_cuda = False
                print(
                    f"[qwen-layered] full_cuda=False mode=model_cpu_offload sm={sm_str} vram_total={total_vram_gb:.1f}GB",
                    flush=True,
                )
        else:
            # 24GB GPUs (A10G / L4): layer-by-layer offload avoids OOM
            self.pipe.enable_sequential_cpu_offload()
            self.full_cuda = False
            print(
                f"[qwen-layered] full_cuda=False mode=sequential_cpu_offload sm={sm_str} vram_total={total_vram_gb:.1f}GB",
                flush=True,
            )

        if hasattr(self.pipe, "vae") and hasattr(self.pipe.vae, "enable_slicing"):
            self.pipe.vae.enable_slicing()

        # Cap VLM caption generation from 512 -> 96 tokens (~1.5s vs ~15s) and keep offload-safe hook when not full_cuda
        if hasattr(self.pipe, "get_image_caption"):
            _orig_get_caption = self.pipe.get_image_caption

            def _offload_safe_get_caption(*args, **kwargs):
                te = getattr(self.pipe, "text_encoder", None)
                if not getattr(self, "full_cuda", False) and te is not None:
                    hook = getattr(te, "_hf_hook", None)
                    if hook is not None and hasattr(hook, "pre_forward"):
                        hook.pre_forward(te)
                    elif not hasattr(te, "_hf_hook"):
                        te.to("cuda")
                if te is None or not hasattr(te, "generate"):
                    return _orig_get_caption(*args, **kwargs)
                _orig_generate = te.generate

                def _capped_generate(*g_args, **g_kwargs):
                    cur_max = g_kwargs.get("max_new_tokens")
                    g_kwargs["max_new_tokens"] = min(int(cur_max), CAPTION_MAX_NEW_TOKENS) if cur_max is not None else CAPTION_MAX_NEW_TOKENS
                    return _orig_generate(*g_args, **g_kwargs)

                te.generate = _capped_generate
                try:
                    return _orig_get_caption(*args, **kwargs)
                finally:
                    te.generate = _orig_generate

            self.pipe.get_image_caption = _offload_safe_get_caption
        self.pipe.set_progress_bar_config(disable=True)

        # Tiered attention backend (_flash_3_hub -> flash_hub -> native) + 1-step 64x64 snapshot micro-warmup
        self._attn_backend, warmup_s = self._configure_attention_and_warmup(major, minor)
        if self._attn_backend in ("_flash_3_hub", "flash_hub"):
            try:
                weights_vol.commit()
            except Exception:
                pass

        # Diffusers native FirstBlockCache (0s hot-tunable threshold per request)
        self._fbc_enabled = False
        self._fbc_leader_hooks = []
        self._fbc_default_threshold = 0.05
        self._fbc_active_threshold = -1.0
        try:
            from diffusers.hooks import FirstBlockCacheConfig, HookRegistry, apply_first_block_cache

            apply_first_block_cache(
                self.pipe.transformer,
                FirstBlockCacheConfig(threshold=self._fbc_default_threshold),
            )
            reg = HookRegistry.check_if_exists_or_initialize(self.pipe.transformer)
            if hasattr(reg, "invalidate_child_registries_cache"):
                reg.invalidate_child_registries_cache()
            elif hasattr(reg, "_child_registries_cache"):
                reg._child_registries_cache = None
            self._fbc_leader_hooks = self._discover_fbc_leader_hooks()
            self._fbc_enabled = bool(self._fbc_leader_hooks)
            self._fbc_active_threshold = self._fbc_default_threshold if self._fbc_enabled else -1.0
            self._reset_fbc_cache()
            if not self._fbc_enabled:
                print(
                    "[qwen-layered] WARNING: apply_first_block_cache succeeded but no FBC leader hook found",
                    flush=True,
                )
        except Exception as fbc_exc:
            self._fbc_enabled = False
            self._fbc_leader_hooks = []
            print(
                f"[qwen-layered] WARNING: FirstBlockCache unavailable (continuing without FBC): {fbc_exc}",
                flush=True,
            )

        if torch.cuda.is_available():
            torch.cuda.empty_cache()
        print(
            f"[qwen-layered] attn_backend={self._attn_backend} fbc_threshold={self._fbc_default_threshold if self._fbc_enabled else 0.0:.2f} fbc_enabled={self._fbc_enabled} warmup_s={warmup_s:.2f}s",
            flush=True,
        )

    @modal.method()
    def split_layers(
        self,
        image_bytes: bytes,
        layers: int = 4,
        resolution: int = 640,
        prompt: str = "",
        negative_prompt: str = " ",
        tight_crop: bool = True,
        seed: int | None = None,
        num_inference_steps: int = 20,
        true_cfg_scale: float = 2.5,
        cfg_normalize: bool = True,
        use_en_prompt: bool = True,
        alpha_threshold: int = 12,
        enable_lightning_8steps: bool = False,
        fbc_threshold: float = 0.05,
    ) -> dict[str, Any]:
        import numpy as np
        import torch
        from PIL import Image

        t0 = time.perf_counter()
        src_img = Image.open(io.BytesIO(image_bytes)).convert("RGBA")
        if max(src_img.width, src_img.height) > 1280:
            src_img.thumbnail((1280, 1280), Image.Resampling.LANCZOS)

        want_lightning = bool(enable_lightning_8steps)
        lora_loaded = getattr(self, "_lightning_loaded", False)
        use_lightning = want_lightning and lora_loaded
        if want_lightning and not lora_loaded:
            print("[qwen-layered] enable_lightning_8steps requested but LoRA not loaded; running base mode", flush=True)
        if use_lightning and not getattr(self, "_lightning_active", False):
            if hasattr(self.pipe, "enable_lora"):
                self.pipe.enable_lora()
            elif hasattr(self.pipe.transformer, "enable_adapters"):
                self.pipe.transformer.enable_adapters()
            self._lightning_active = True
        elif not use_lightning and getattr(self, "_lightning_active", False):
            if hasattr(self.pipe, "disable_lora"):
                self.pipe.disable_lora()
            elif hasattr(self.pipe.transformer, "disable_adapters"):
                self.pipe.transformer.disable_adapters()
            self._lightning_active = False

        effective_seed = int(seed) if seed is not None else int(time.time() * 1000) % 2_147_483_647
        gen_device = "cuda" if getattr(self, "full_cuda", False) else "cpu"
        generator = torch.Generator(device=gen_device).manual_seed(effective_seed)
        res_bucket = 640
        safe_layers = max(2, min(10, int(layers)))
        safe_alpha = max(1, min(128, int(alpha_threshold)))
        safe_steps = max(4, min(80, int(num_inference_steps)))
        safe_cfg = max(1.0, min(12.0, float(true_cfg_scale)))
        if use_lightning:
            # When Lightning LoRA is toggled on without explicit low-step/low-CFG tuning, auto-apply 8 steps / CFG 1.0
            if safe_steps > 12:
                safe_steps = 8
            if safe_cfg > 1.5:
                safe_cfg = 1.0

        pipe_kwargs: dict[str, Any] = {
            "image": src_img,
            "generator": generator,
            "true_cfg_scale": safe_cfg,
            "negative_prompt": negative_prompt or " ",
            "num_inference_steps": safe_steps,
            "num_images_per_prompt": 1,
            "layers": safe_layers,
            "resolution": res_bucket,
            "cfg_normalize": bool(cfg_normalize),
            "use_en_prompt": bool(use_en_prompt),
        }
        if prompt:
            pipe_kwargs["prompt"] = prompt

        self._set_fbc_threshold(fbc_threshold, disable_for_lightning=want_lightning)
        self._reset_fbc_cache()
        try:
            with torch.inference_mode():
                output = self.pipe(**pipe_kwargs)
        finally:
            self._reset_fbc_cache()

        raw_layers = output.images[0]
        if not raw_layers:
            raise RuntimeError("QwenImageLayeredPipeline returned no layers")

        canvas_w, canvas_h = raw_layers[0].size
        out_layers: list[dict[str, Any]] = []

        for idx, pil_layer in enumerate(raw_layers):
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
        return {
            "canvas": {"width": canvas_w, "height": canvas_h},
            "layers": out_layers,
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
            "model": "qwen-image-layered",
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
            image_bytes = base64.b64decode(raw_b64, validate=False)
        if not image_bytes:
            raise HTTPException(status_code=400, detail="Missing image_base64")
        if len(image_bytes) > MAX_INPUT_BYTES:
            raise HTTPException(status_code=413, detail=f"Input image exceeds {MAX_INPUT_BYTES} bytes limit")

        raw_lightning = body.get("enable_lightning_8steps", False)
        enable_lightning = (
            raw_lightning.strip().lower() in ("1", "true", "yes", "on")
            if isinstance(raw_lightning, str)
            else bool(raw_lightning)
        )

        worker = QwenImageLayeredWorker()
        call = await worker.split_layers.spawn.aio(
            image_bytes=image_bytes,
            layers=int(body.get("layers") or 4),
            resolution=640,
            prompt=str(body.get("prompt") or ""),
            negative_prompt=str(body.get("negative_prompt") or " "),
            tight_crop=bool(body.get("tight_crop", True)),
            seed=int(body["seed"]) if body.get("seed") is not None else None,
            num_inference_steps=int(body.get("num_inference_steps") or 20),
            true_cfg_scale=float(body.get("true_cfg_scale") if body.get("true_cfg_scale") is not None else 2.5),
            cfg_normalize=bool(body.get("cfg_normalize", True)),
            use_en_prompt=bool(body.get("use_en_prompt", True)),
            alpha_threshold=int(body.get("alpha_threshold") if body.get("alpha_threshold") is not None else 12),
            enable_lightning_8steps=enable_lightning,
            fbc_threshold=float(body.get("fbc_threshold") if body.get("fbc_threshold") is not None else 0.05),
        )
        return await queue_image(call)

    queue_image = install_image_tasks(api)
    return api
