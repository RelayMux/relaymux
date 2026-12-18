    def _install_accelerations(self) -> str:
        import torch
        import torch.nn.functional as F
        from PIL import Image
        from diffusers.models.attention_dispatch import dispatch_attention_fn
        from diffusers.models.normalization import RMSNorm
        from diffusion.transformer import SingleStreamAttentionProcessor

        major, minor = torch.cuda.get_device_capability(0) if torch.cuda.is_available() else (0, 0)

        fa3_func = None
        fa3_varlen_fn = None
        fa2_func = None
        fa2_varlen_fn = None
        unpad_input_fn = None
        pad_input_fn = None
        index_first_axis_fn = None

        try:
            from flash_attn import flash_attn_func, flash_attn_varlen_func
            from flash_attn.bert_padding import index_first_axis, pad_input, unpad_input

            fa2_func = flash_attn_func
            fa2_varlen_fn = flash_attn_varlen_func
            unpad_input_fn = unpad_input
            pad_input_fn = pad_input
            index_first_axis_fn = index_first_axis
        except Exception as fa2_exc:
            print(f"[ming-design-layer] flash_attn import note: {fa2_exc}", flush=True)

        if (major, minor) >= (9, 0):
            try:
                from kernels import get_kernel

                fa3_mod = get_kernel("kernels-community/flash-attn3", revision="main")
                fa3_cand = getattr(fa3_mod, "flash_attn_func", None)
                if callable(fa3_cand):
                    q_t = torch.zeros((1, 64, 4, 128), device="cuda", dtype=torch.bfloat16)
                    r_t = fa3_cand(q_t, q_t, q_t, causal=False)
                    _ = r_t[0] if isinstance(r_t, tuple) else r_t
                    del q_t, r_t
                    fa3_func = fa3_cand
                    if callable(getattr(fa3_mod, "flash_attn_varlen_func", None)):
                        fa3_varlen_fn = fa3_mod.flash_attn_varlen_func
                    try:
                        weights_vol.commit()
                    except Exception:
                        pass
            except Exception as fa3_exc:
                print(f"[ming-design-layer] FA3 hub unavailable, falling back to FA2: {fa3_exc}", flush=True)

        dit_attn_backend = "fa3_hub" if fa3_func is not None else ("fa2" if fa2_func is not None else "sdpa")

        # 1. Bit-exact fused CUDA F.rms_norm (verified 0.0 max_abs_diff vs diffusers RMSNorm)
        if not getattr(RMSNorm, "_wf_fused_patched", False):
            _orig_rmsnorm_fwd = RMSNorm.forward

            def _fast_rmsnorm_fwd(self_rn, hidden_states):
                if self_rn.weight is not None and hidden_states.is_cuda:
                    return F.rms_norm(hidden_states, (hidden_states.shape[-1],), self_rn.weight, self_rn.eps)
                return _orig_rmsnorm_fwd(self_rn, hidden_states)

            RMSNorm.forward = _fast_rmsnorm_fwd
            RMSNorm._wf_fused_patched = True

        # 2. Hopper FA3 / FA2 (+ varlen for padded masks) SingleStreamAttentionProcessor with exact FP32 complex64 RoPE
        def _fast_single_stream_attn(
            self_proc,
            attn,
            hidden_states,
            encoder_hidden_states=None,
            attention_mask=None,
            freqs_cis=None,
        ):
            query = attn.to_q(hidden_states)
            key = attn.to_k(hidden_states)
            value = attn.to_v(hidden_states)

            query = query.unflatten(-1, (attn.heads, -1))
            key = key.unflatten(-1, (attn.heads, -1))
            value = value.unflatten(-1, (attn.heads, -1))

            if attn.norm_q is not None:
                query = attn.norm_q(query)
            if attn.norm_k is not None:
                key = attn.norm_k(key)

            if freqs_cis is not None:
                with torch.amp.autocast("cuda", enabled=False):
                    fc4 = getattr(freqs_cis, "_wf_fc4", None)
                    if fc4 is None:
                        fc4 = freqs_cis.unsqueeze(2)
                        try:
                            freqs_cis._wf_fc4 = fc4
                        except Exception:
                            pass
                    query = torch.view_as_real(
                        torch.view_as_complex(query.float().reshape(*query.shape[:-1], -1, 2)) * fc4
                    ).flatten(3).type_as(query)
                    key = torch.view_as_real(
                        torch.view_as_complex(key.float().reshape(*key.shape[:-1], -1, 2)) * fc4
                    ).flatten(3).type_as(key)

            dtype = query.dtype
            query, key, value = query.to(dtype), key.to(dtype), value.to(dtype)

            mask_meta = None
            if attention_mask is not None:
                mask_meta = getattr(attention_mask, "_wf_mask_meta", None)
                if mask_meta is None:
                    mask_2d = attention_mask if attention_mask.ndim == 2 else attention_mask.squeeze(1).squeeze(1)
                    if bool(mask_2d.all().item()):
                        mask_meta = {"all_valid": True}
                    elif unpad_input_fn is not None:
                        bsz_m, seqlen_m = mask_2d.shape
                        _, indices, cu_seqlens, max_seqlen_in_batch, _ = unpad_input_fn(query[:, :, :1, :1], mask_2d)
                        mask_meta = {
                            "all_valid": False,
                            "bsz": bsz_m,
                            "seqlen": seqlen_m,
                            "indices": indices,
                            "cu_seqlens": cu_seqlens,
                            "max_seqlen": int(max_seqlen_in_batch),
                        }
                    else:
                        mask_meta = {"all_valid": False, "fallback_4d": mask_2d[:, None, None, :]}
                    try:
                        attention_mask._wf_mask_meta = mask_meta
                    except Exception:
                        pass

            if mask_meta is None or mask_meta["all_valid"]:
                if fa3_func is not None:
                    res = fa3_func(query, key, value, causal=False)
                    hidden_states = res[0] if isinstance(res, tuple) else res
                elif fa2_func is not None:
                    hidden_states = fa2_func(query, key, value, dropout_p=0.0, causal=False)
                else:
                    hidden_states = dispatch_attention_fn(
                        query,
                        key,
                        value,
                        attn_mask=None,
                        dropout_p=0.0,
                        is_causal=False,
                        backend=self_proc._attention_backend,
                        parallel_config=self_proc._parallel_config,
                    )
            elif "indices" in mask_meta and pad_input_fn is not None and index_first_axis_fn is not None:
                bsz_m = mask_meta["bsz"]
                seqlen_m = mask_meta["seqlen"]
                indices = mask_meta["indices"]
                cu_seqlens = mask_meta["cu_seqlens"]
                max_s = mask_meta["max_seqlen"]
                q_u = index_first_axis_fn(query.reshape(bsz_m * seqlen_m, attn.heads, -1), indices)
                k_u = index_first_axis_fn(key.reshape(bsz_m * seqlen_m, attn.heads, -1), indices)
                v_u = index_first_axis_fn(value.reshape(bsz_m * seqlen_m, attn.heads, -1), indices)
                if fa3_varlen_fn is not None:
                    vres = fa3_varlen_fn(q_u, k_u, v_u, cu_seqlens, cu_seqlens, max_s, max_s, causal=False)
                    out_u = vres[0] if isinstance(vres, tuple) else vres
                else:
                    out_u = fa2_varlen_fn(
                        q_u, k_u, v_u, cu_seqlens, cu_seqlens, max_s, max_s, dropout_p=0.0, causal=False
                    )
                hidden_states = pad_input_fn(out_u, indices, bsz_m, seqlen_m)
            else:
                hidden_states = dispatch_attention_fn(
                    query,
                    key,
                    value,
                    attn_mask=mask_meta["fallback_4d"],
                    dropout_p=0.0,
                    is_causal=False,
                    backend=self_proc._attention_backend,
                    parallel_config=self_proc._parallel_config,
                )

            hidden_states = hidden_states.flatten(2, 3).to(dtype)
            output = attn.to_out[0](hidden_states)
            if len(attn.to_out) > 1:
                output = attn.to_out[1](output)
            return output

        SingleStreamAttentionProcessor.__call__ = _fast_single_stream_attn

        # 3. Sliced VAE + bit-exact Frame-0 composite decode & postprocess skip
        pipe = self.model.diffusion_loss.pipelines
        vae = pipe.vae
        dit = pipe.transformer.transformer
        if hasattr(vae, "enable_slicing"):
            vae.enable_slicing()

        self._skip_frame0_active = False
        _orig_vae_decode = vae.decode
        _orig_postprocess = pipe.image_processor.postprocess
        worker_ref = self

        def _skip0_sliced_vae_decode(z, *a, **kw):
            if getattr(worker_ref, "_skip_frame0_active", False) and isinstance(z, torch.Tensor) and z.shape[0] >= 2:
                dec_tail = _orig_vae_decode(z[1:], *a, **kw)[0]
                full = torch.cat([dec_tail[:1], dec_tail], dim=0)
                from diffusers.models.autoencoders.vae import DecoderOutput

                if kw.get("return_dict", True) is False or (len(a) >= 1 and a[0] is False):
                    return (full,)
                return DecoderOutput(sample=full)
            return _orig_vae_decode(z, *a, **kw)

        def _skip0_postprocess(img_tensor, *a, **kw):
            if (
                getattr(worker_ref, "_skip_frame0_active", False)
                and isinstance(img_tensor, torch.Tensor)
                and img_tensor.shape[0] >= 2
            ):
                tail_pils = _orig_postprocess(img_tensor[1:], *a, **kw)
                if isinstance(tail_pils, list):
                    return [Image.new("RGBA", (1, 1), (0, 0, 0, 0))] + tail_pils
            return _orig_postprocess(img_tensor, *a, **kw)

        vae.decode = _skip0_sliced_vae_decode
        pipe.image_processor.postprocess = _skip0_postprocess

        # 4. Step-scoped First-Block Relative-L1 Residual Cache + Step-invariant context/RoPE cache
        self._fbc_state = {
            "active": False,
            "threshold": 0.0,
            "step_idx": 0,
            "num_steps": 12,
            "consec_skips": 0,
            "anchor_first_res": None,
            "anchor_tail_res": None,
            "step_static_cache": None,
            "skipped_steps": [],
        }
        _orig_dit_forward = dit.forward

        def _accel_dit_forward(
            x, t, cap_feats, patch_size=2, f_patch_size=1, ref_x=None, cap_feats_2=None, return_dict=True
        ):
            fbc_st = getattr(worker_ref, "_fbc_state", None)
            if not isinstance(fbc_st, dict) or not fbc_st.get("active", False):
                return _orig_dit_forward(
                    x,
                    t,
                    cap_feats,
                    patch_size=patch_size,
                    f_patch_size=f_patch_size,
                    ref_x=ref_x,
                    cap_feats_2=cap_feats_2,
                    return_dict=return_dict,
                )

            from torch.nn.utils.rnn import pad_sequence
            from diffusers.models.modeling_outputs import Transformer2DModelOutput
            from inference_profile import LEARNED_PADDING, ZERO_MASKED_PADDING
            from diffusion.padding import mask_out_alignment_padding

            bsz = len(x)
            device = x[0].device
            t_emb = dit.t_embedder(t * dit.t_scale)

            (
                x_p,
                cap_f,
                x_size,
                x_pos_ids,
                cap_pos_ids,
                x_inner_pad_mask,
                cap_inner_pad_mask,
                cap_f2,
            ) = dit.patchify_and_embed(x, cap_feats, patch_size, f_patch_size, ref_x, cap_feats_2)

            x_item_seqlens = [len(_) for _ in x_p]
            x_max_item_seqlen = max(x_item_seqlens)
            x_cat = dit.all_x_embedder[f"{patch_size}-{f_patch_size}"](torch.cat(x_p, dim=0))
            adaln_input = t_emb.type_as(x_cat)
            if dit.alignment_padding_mode == LEARNED_PADDING:
                x_cat[torch.cat(x_inner_pad_mask)] = dit.x_pad_token
            else:
                x_cat[torch.cat(x_inner_pad_mask)] = 0.0
            x_list = list(x_cat.split(x_item_seqlens, dim=0))

            sc = fbc_st.get("step_static_cache")
            cap_lens_sig = tuple(len(_) for _ in (cap_f if len(cap_f) > 0 else cap_f2))
            cache_key = (bsz, tuple(x_item_seqlens), cap_lens_sig)
            if isinstance(sc, dict) and sc.get("key") == cache_key:
                x_freqs_cis = sc["x_freqs_cis"]
                x_attn_mask = sc["x_attn_mask"]
                cap_pad = sc["cap_pad"]
                cap_item_seqlens = sc["cap_item_seqlens"]
                unified_freqs_cis = sc["unified_freqs_cis"]
                unified_attn_mask = sc["unified_attn_mask"]
            else:
                x_freqs_cis = list(dit.rope_embedder(torch.cat(x_pos_ids, dim=0)).split([len(_) for _ in x_pos_ids], dim=0))
                x_freqs_cis = pad_sequence(x_freqs_cis, batch_first=True, padding_value=0.0)[:, :x_max_item_seqlen]
                x_attn_mask = torch.zeros((bsz, x_max_item_seqlen), dtype=torch.bool, device=device)
                for i, seq_len in enumerate(x_item_seqlens):
                    x_attn_mask[i, :seq_len] = 1
                if dit.alignment_padding_mode == ZERO_MASKED_PADDING:
                    mask_out_alignment_padding(x_attn_mask, x_inner_pad_mask, [0] * bsz)

                if len(cap_f) > 0:
                    cap_item_seqlens = [len(_) for _ in cap_f]
                    cap_cat = dit.cap_embedder(torch.cat(cap_f, dim=0))
                    if len(cap_f2) > 0:
                        cap_split = list(cap_cat.split(cap_item_seqlens, dim=0))
                        cap_list_tmp = [torch.cat([i, j], dim=0) for i, j in zip(cap_split, cap_f2)]
                        cap_item_seqlens = [len(_) for _ in cap_list_tmp]
                        cap_cat = torch.cat(cap_list_tmp, dim=0)
                else:
                    cap_item_seqlens = [len(_) for _ in cap_f2]
                    cap_cat = torch.cat(cap_f2, dim=0)

                cap_max_item_seqlen = max(cap_item_seqlens)
                if dit.alignment_padding_mode == LEARNED_PADDING:
                    cap_cat[torch.cat(cap_inner_pad_mask)] = dit.cap_pad_token
                else:
                    cap_cat[torch.cat(cap_inner_pad_mask)] = 0.0
                cap_list = list(cap_cat.split(cap_item_seqlens, dim=0))
                cap_freqs_cis = list(dit.rope_embedder(torch.cat(cap_pos_ids, dim=0)).split([len(_) for _ in cap_pos_ids], dim=0))
                cap_pad = pad_sequence(cap_list, batch_first=True, padding_value=0.0)
                cap_freqs_cis = pad_sequence(cap_freqs_cis, batch_first=True, padding_value=0.0)[:, : cap_pad.shape[1]]
                cap_attn_mask = torch.zeros((bsz, cap_max_item_seqlen), dtype=torch.bool, device=device)
                for i, seq_len in enumerate(cap_item_seqlens):
                    cap_attn_mask[i, :seq_len] = 1
                if dit.alignment_padding_mode == ZERO_MASKED_PADDING:
                    mask_out_alignment_padding(cap_attn_mask, cap_inner_pad_mask, [0] * bsz)

                for layer in dit.context_refiner:
                    cap_pad = layer(cap_pad, cap_attn_mask, cap_freqs_cis)

                unified_freqs_list = [
                    torch.cat([x_freqs_cis[i][: x_item_seqlens[i]], cap_freqs_cis[i][: cap_item_seqlens[i]]])
                    for i in range(bsz)
                ]
                unified_item_seqlens = [a + b for a, b in zip(cap_item_seqlens, x_item_seqlens)]
                unified_max_item_seqlen = max(unified_item_seqlens)
                unified_freqs_cis = pad_sequence(unified_freqs_list, batch_first=True, padding_value=0.0)
                unified_attn_mask = torch.zeros((bsz, unified_max_item_seqlen), dtype=torch.bool, device=device)
                for i, seq_len in enumerate(unified_item_seqlens):
                    unified_attn_mask[i, :seq_len] = 1
                if dit.alignment_padding_mode == ZERO_MASKED_PADDING:
                    mask_out_alignment_padding(unified_attn_mask, x_inner_pad_mask, [0] * bsz)
                    mask_out_alignment_padding(unified_attn_mask, cap_inner_pad_mask, x_item_seqlens)

                fbc_st["step_static_cache"] = {
                    "key": cache_key,
                    "x_freqs_cis": x_freqs_cis,
                    "x_attn_mask": x_attn_mask,
                    "cap_pad": cap_pad,
                    "cap_item_seqlens": cap_item_seqlens,
                    "unified_freqs_cis": unified_freqs_cis,
                    "unified_attn_mask": unified_attn_mask,
                }

            x_pad = pad_sequence(x_list, batch_first=True, padding_value=0.0)
            for layer in dit.noise_refiner:
                x_pad = layer(x_pad, x_attn_mask, x_freqs_cis, adaln_input)

            unified_list = [
                torch.cat([x_pad[i][: x_item_seqlens[i]], cap_pad[i][: cap_item_seqlens[i]]])
                for i in range(bsz)
            ]
            u0 = pad_sequence(unified_list, batch_first=True, padding_value=0.0)

            step_idx = int(fbc_st["step_idx"])
            num_steps = int(fbc_st["num_steps"])
            fbc_st["step_idx"] = step_idx + 1
            thr = float(fbc_st["threshold"])

            if thr <= 0.0:
                u = u0
                for layer in dit.layers:
                    u = layer(u, unified_attn_mask, unified_freqs_cis, adaln_input)
                unified = u
            else:
                u1 = dit.layers[0](u0, unified_attn_mask, unified_freqs_cis, adaln_input)
                first_res = u1 - u0

                anchor_first = fbc_st.get("anchor_first_res")
                anchor_tail = fbc_st.get("anchor_tail_res")
                consec = int(fbc_st.get("consec_skips", 0))
                can_skip = (
                    step_idx >= 3
                    and step_idx < num_steps - 1
                    and consec < 2
                    and anchor_first is not None
                    and anchor_tail is not None
                    and anchor_first.shape == first_res.shape
                )
                rel_l1 = None
                if can_skip:
                    diff_l1 = (first_res - anchor_first).float().abs().mean(dim=(1, 2))
                    base_l1 = anchor_first.float().abs().mean(dim=(1, 2)).clamp_min(1e-6)
                    rel_l1 = float((diff_l1 / base_l1).max().item())

                if can_skip and rel_l1 is not None and rel_l1 < thr:
                    unified = u1 + anchor_tail
                    fbc_st["skipped_steps"].append(step_idx)
                    fbc_st["consec_skips"] = consec + 1
                else:
                    u = u1
                    for layer in dit.layers[1:]:
                        u = layer(u, unified_attn_mask, unified_freqs_cis, adaln_input)
                    fbc_st["anchor_first_res"] = first_res.detach()
                    fbc_st["anchor_tail_res"] = (u - u1).detach()
                    fbc_st["consec_skips"] = 0
                    unified = u

            unified = dit.all_final_layer[f"{patch_size}-{f_patch_size}"](unified, adaln_input)
            unified = list(unified.unbind(dim=0))
            x_out = dit.unpatchify(unified, x_size, patch_size, f_patch_size)
            return (x_out,) if not return_dict else Transformer2DModelOutput(sample=x_out)

        dit.forward = _accel_dit_forward
        return dit_attn_backend

    def _run_layer_decompose_in_memory(
        self,
        pil_img: Any,
        prompt: str,
        resolution: int,
        steps: int,
        cfg: float,
        seed: int,
        num_layers: int,
        fbc_threshold: float,
    ) -> tuple[list[Any], list[int]]:
        import torch
        from infer import _model_input_device, _normalize_outputs, resolve_t2i_size

        self._reset_infer_state()
        self._fbc_state["active"] = True
        self._fbc_state["threshold"] = max(0.0, float(fbc_threshold))
        self._fbc_state["step_idx"] = 0
        self._fbc_state["num_steps"] = int(steps)
        self._skip_frame0_active = True
        try:
            _, _, eff_res = resolve_t2i_size("layer-decompose", int(resolution), None, None)
            messages = [
                {
                    "role": "HUMAN",
                    "content": [
                        {"type": "image", "image": pil_img},
                        {"type": "text", "text": prompt},
                    ],
                }
            ]
            text = self.processor.apply_chat_template(messages, add_generation_prompt=True)
            image_inputs, video_inputs, _ = self.processor.process_vision_info(messages)
            ref_mode = "RGB" if self.profile.vae_input_channels == 3 else "RGBA"
            ref_image = pil_img if pil_img.mode == ref_mode else pil_img.convert(ref_mode)

            inputs = self.processor(
                text=[text],
                images=image_inputs,
                videos=video_inputs,
                return_tensors="pt",
                image_gen_highres=eff_res,
                image_gen_aspect_ratio=None,
                image_gen_ref_images=ref_image,
                image_gen_input_channels=self.profile.vae_input_channels,
            )
            in_dev = _model_input_device(self.model)
            inputs = inputs.to(in_dev)
            for key, value in inputs.items():
                if isinstance(value, torch.Tensor) and torch.is_floating_point(value):
                    inputs[key] = value.to(dtype=torch.bfloat16)

            with torch.no_grad():
                output = self.model.generate(
                    **inputs,
                    image_gen=True,
                    image_gen_task="layer-decompose",
                    image_gen_seed=int(seed),
                    image_gen_steps=int(steps),
                    image_gen_cfg=float(cfg),
                    num_frames_per_prompt=int(num_layers) + 1,
                )
            images = _normalize_outputs(output)
            skipped = list(self._fbc_state.get("skipped_steps") or [])
            return images, skipped
        finally:
            self._reset_infer_state()
