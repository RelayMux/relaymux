"""Single-frame SeedVR2 through the pinned generation phases."""
from .base import Runner, choice, image_result, number, seed


class SeedVR2(Runner):
    def open_model(self, root):
        from src.core.generation_utils import (load_text_embeddings, prepare_runner,
                                               script_directory, setup_generation_context)
        from src.utils.debug import Debug
        from src.utils.model_registry import DEFAULT_VAE

        dit = "seedvr2_ema_3b_fp16.safetensors"
        if not (root / DEFAULT_VAE).is_file() or not (root / dit).is_file():
            raise ValueError("SeedVR2 checkpoints missing")
        self.debug = Debug(enabled=False)
        self.devices = setup_generation_context(dit_device="cuda:0", vae_device="cuda:0",
                                                dit_offload_device=None, vae_offload_device=None,
                                                tensor_offload_device="cpu", debug=self.debug)
        self.model, self.cache = prepare_runner(
            dit_model=dit, vae_model=DEFAULT_VAE, model_dir=str(root), debug=self.debug, ctx=self.devices,
            dit_cache=True, vae_cache=True, dit_id="portable_dit", vae_id="portable_vae",
            block_swap_config={"blocks_to_swap": 0, "swap_io_components": False, "offload_device": None},
            encode_tiled=True, encode_tile_size=(1024, 1024), encode_tile_overlap=(128, 128),
            decode_tiled=True, decode_tile_size=(1024, 1024), decode_tile_overlap=(128, 128),
            tile_debug="false", attention_mode="sdpa", torch_compile_args_dit=None, torch_compile_args_vae=None)
        self.embedding = load_text_embeddings(script_directory, self.devices["dit_device"],
                                              self.devices["compute_dtype"], self.debug)

    @staticmethod
    def options(image, body):
        mode = choice(body, "upscale_mode", "factor", ("factor", "target"))
        targets = {"720p": 720, "1080p": 1080, "1440p": 1440, "2k": 1440, "2160p": 2160, "4k": 2160}
        if mode == "target":
            short = targets[choice(body, "target_resolution", "2160p", targets)]
        else:
            short = round(min(image.size) * number(body, "upscale_factor", 2, 1, 10))
        fmt = choice(body, "output_format", "png", ("png", "jpeg", "jpg", "webp"))
        return max(256, min(4096, short)), number(body, "noise_scale", 0.1, 0, 1), seed(body), "jpeg" if fmt == "jpg" else fmt

    def run(self, image, body):
        from PIL import Image
        import numpy as np
        import torch
        from src.core.generation_phases import (decode_all_batches, encode_all_batches,
                                                 postprocess_all_batches, upscale_all_batches)
        from src.core.generation_utils import compute_generation_info

        size, noise, job_seed, fmt = self.options(image, body)
        ctx = {key: self.devices[key] for key in ("dit_device", "vae_device", "dit_offload_device",
               "vae_offload_device", "tensor_offload_device", "compute_dtype")}
        ctx.update(cache_context=self.cache, text_embeds=self.embedding)
        frames = torch.from_numpy(np.array(image, dtype=np.float32)[None] / 255).to(torch.float16)
        with torch.inference_mode():
            frames, _ = compute_generation_info(ctx=ctx, images=frames, resolution=size, max_resolution=4096,
                batch_size=1, uniform_batch_size=False, seed=job_seed, prepend_frames=0, temporal_overlap=0, debug=self.debug)
            ctx = encode_all_batches(self.model, ctx=ctx, images=frames, debug=self.debug, batch_size=1,
                uniform_batch_size=False, seed=job_seed, progress_callback=None, temporal_overlap=0,
                resolution=size, max_resolution=4096, input_noise_scale=noise, color_correction="lab")
            ctx = upscale_all_batches(self.model, ctx=ctx, debug=self.debug, progress_callback=None,
                                      seed=job_seed, latent_noise_scale=0, cache_model=True)
            ctx = decode_all_batches(self.model, ctx=ctx, debug=self.debug, progress_callback=None, cache_model=True)
            ctx = postprocess_all_batches(ctx=ctx, debug=self.debug, progress_callback=None,
                                         color_correction="lab", prepend_frames=0, temporal_overlap=0, batch_size=1)
            pixels = ctx["final_video"][0].float().cpu().clamp(0, 1).mul(255).round().byte().numpy()
        asset = image_result(Image.fromarray(pixels), fmt)
        return dict(image=asset, width=asset["width"], height=asset["height"])
