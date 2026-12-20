"""Ming layer decomposition with request-scoped first-block caching."""
from contextlib import contextmanager
import re

from .base import Runner, flag, layer_result, number, prompt, seed


@contextmanager
def first_block_cache(blocks, threshold, steps):
    if not threshold:
        yield
        return
    if len(blocks) < 2:
        raise ValueError("unsupported layer transformer")
    originals = [block.forward for block in blocks]
    state = {"step": 0, "skips": 0, "anchor": None, "tail": None}

    def first(value, *args, **kwargs):
        result = originals[0](value, *args, **kwargs)
        residual = (result - value).detach()
        state.update(first=result, residual=residual, skip=False)
        anchor = state["anchor"]
        if 3 <= state["step"] < steps - 1 and state["skips"] < 2 and anchor is not None and anchor.shape == residual.shape:
            delta = (residual - anchor).float().abs().mean(dim=(1, 2))
            baseline = anchor.float().abs().mean(dim=(1, 2)).clamp_min(1e-6)
            state["skip"] = bool((delta / baseline).max().item() < threshold)
        return result

    def tail(index):
        def forward(value, *args, **kwargs):
            final = index == len(originals) - 1
            if state["skip"]:
                result = value + state["tail"] if final else value
                if final:
                    state["skips"] += 1
            else:
                result = originals[index](value, *args, **kwargs)
                if final:
                    state.update(anchor=state["residual"], tail=(result - state["first"]).detach(), skips=0)
            if final:
                state["step"] += 1
            return result
        return forward

    blocks[0].forward = first
    for index in range(1, len(blocks)):
        blocks[index].forward = tail(index)
    try:
        yield
    finally:
        for block, original in zip(blocks, originals, strict=True):
            block.forward = original


class MingImage(Runner):
    def open_model(self, root):
        import torch
        from inference_profile import load_checkpoint_capabilities
        from mllm_device_map import build_mllm_device_plan, load_mllm_num_hidden_layers
        from modeling_bailingmm2 import BailingMM2NativeForConditionalGeneration
        from processing_bailingmm2 import load_bailingmm2_processor

        self.channels = load_checkpoint_capabilities(root).vae_input_channels
        self.processor = load_bailingmm2_processor(root / "mllm")
        plan = build_mllm_device_plan(load_mllm_num_hidden_layers(root / "mllm"), 1)
        self.model = BailingMM2NativeForConditionalGeneration.from_pretrained(
            str(root), torch_dtype=torch.bfloat16, attn_implementation="eager",
            load_image_gen=True, image_gen_device="cuda:0", device_map=plan.device_map).eval()

    @staticmethod
    def options(body):
        count = number(body, "layers", 4, 2, 6, integer=True)
        text = prompt(body).strip()
        count_from_text = re.search(r"decompose this image into\s+(\d{1,4})\s+layers?|^number of layers:\s*(\d{1,4})\s*$", text, re.I | re.M)
        if count_from_text:
            count = max(2, min(6, int(count_from_text[1] or count_from_text[2])))
        resolution = number(body, "resolution", 1024, 256, 2048, integer=True)
        steps = number(body, "num_inference_steps" if "num_inference_steps" in body else "steps", 12, 4, 50, integer=True)
        cfg = number(body, "cfg_scale" if "cfg_scale" in body else "true_cfg_scale", 2, 1, 10)
        return count, text or f"Decompose this image into {count} layers.", 512 if resolution <= 512 else 1024, steps, cfg

    def run(self, image, body):
        import torch
        from infer import _model_input_device, _normalize_outputs, resolve_t2i_size

        count, text, resolution, steps, cfg = self.options(body)
        threshold = number(body, "fbc_threshold", .09, 0, .30)
        tight = flag(body, "tight_crop", True)
        alpha = number(body, "alpha_threshold", 12, 1, 128, integer=True)
        image = image.convert("RGBA")
        image.thumbnail((2048, 2048))
        message = [{"role": "HUMAN", "content": [{"type": "image", "image": image}, {"type": "text", "text": text}]}]
        template = self.processor.apply_chat_template(message, add_generation_prompt=True)
        images, videos, _ = self.processor.process_vision_info(message)
        _, _, resolution = resolve_t2i_size("layer-decompose", resolution, None, None)
        inputs = self.processor(text=[template], images=images, videos=videos, return_tensors="pt",
                                image_gen_highres=resolution, image_gen_aspect_ratio=None,
                                image_gen_ref_images=image.convert("RGB" if self.channels == 3 else "RGBA"),
                                image_gen_input_channels=self.channels).to(_model_input_device(self.model))
        for name, value in inputs.items():
            if isinstance(value, torch.Tensor) and value.is_floating_point():
                inputs[name] = value.to(dtype=torch.bfloat16)
        blocks = self.model.diffusion_loss.pipelines.transformer.transformer.layers
        with torch.inference_mode(), first_block_cache(blocks, threshold, steps):
            output = self.model.generate(**inputs, image_gen=True, image_gen_task="layer-decompose",
                                         image_gen_seed=seed(body), image_gen_steps=steps,
                                         image_gen_cfg=cfg, num_frames_per_prompt=count + 1)
        images = _normalize_outputs(output)
        if len(images) < 2:
            raise ValueError("missing design layers")
        # Frame zero is the composite. The remaining frames arrive front first.
        return layer_result(list(reversed(images[1:])), tight=tight, threshold=alpha)
