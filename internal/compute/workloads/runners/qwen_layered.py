"""Qwen layer separation using a local pinned Diffusers pipeline."""
from .base import Runner, flag, layer_result, number, prompt, seed

LIGHTNING = "Qwen-Image-Lightning-8steps-V2.0-bf16.safetensors"


class QwenLayered(Runner):
    def open_model(self, root):
        import torch
        from diffusers import QwenImageLayeredPipeline

        self.pipe = QwenImageLayeredPipeline.from_pretrained(str(root), local_files_only=True,
                                                            torch_dtype=torch.bfloat16).to("cuda")
        self.lightning = (root / LIGHTNING).is_file()
        if self.lightning:
            self.pipe.load_lora_weights(str(root), weight_name=LIGHTNING, local_files_only=True)
            self.pipe.disable_lora()

    @staticmethod
    def options(body):
        opts = dict(layers=number(body, "layers", 4, 2, 10, integer=True), resolution=640,
                    negative_prompt=prompt(body, "negative_prompt", " ") or " ",
                    num_inference_steps=number(body, "num_inference_steps", 20, 4, 80, integer=True),
                    true_cfg_scale=number(body, "true_cfg_scale", 2.5, 1, 12),
                    cfg_normalize=flag(body, "cfg_normalize", True), use_en_prompt=flag(body, "use_en_prompt", True),
                    num_images_per_prompt=1)
        if text := prompt(body):
            opts["prompt"] = text
        number(body, "resolution", 640, 256, 2048, integer=True)
        return opts

    def run(self, image, body):
        import torch
        from diffusers.hooks import FirstBlockCacheConfig

        opts = self.options(body)
        tight = flag(body, "tight_crop", True)
        alpha = number(body, "alpha_threshold", 12, 1, 128, integer=True)
        threshold = number(body, "fbc_threshold", 0.05, 0, 0.30)
        lightning = flag(body, "enable_lightning_8steps", False) and self.lightning
        image = image.convert("RGBA")
        image.thumbnail((1280, 1280))
        opts.update(image=image, generator=torch.Generator(device="cuda").manual_seed(seed(body)))
        if lightning:
            if opts["num_inference_steps"] > 12:
                opts["num_inference_steps"] = 8
            if opts["true_cfg_scale"] > 1.5:
                opts["true_cfg_scale"] = 1
            self.pipe.enable_lora()
        cached = threshold > 0 and not lightning
        if cached:
            self.pipe.transformer.enable_cache(FirstBlockCacheConfig(threshold=threshold))
        try:
            with torch.inference_mode():
                images = self.pipe(**opts).images[0]
        finally:
            if cached:
                self.pipe.transformer.disable_cache()
            if lightning:
                self.pipe.disable_lora()
        return layer_result(images, tight=tight, threshold=alpha)
