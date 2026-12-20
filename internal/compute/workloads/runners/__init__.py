"""Static registry of reviewed first-party runner adapters."""
from .lokarts import Lokarts
from .ace_step import AceStep
from .flashvsr import FlashVSR
from .minimax_music3 import MiniMaxMusic3
from .minimax_h3 import MiniMaxH3
from .ming_image import MingImage
from .qwen_layered import QwenLayered
from .seedvr2 import SeedVR2
from .yue2 import YuE2


RUNNERS = {
    "lokarts-cv-onnx": Lokarts,
    "seedvr2-upscale": SeedVR2,
    "qwen-image-layered": QwenLayered,
    "ming-image-design-layer": MingImage,
    "ace-step-1-5": AceStep,
    "minimax-music-3": MiniMaxMusic3,
    "flashvsr-video": FlashVSR,
    "minimax-h3-lite": MiniMaxH3,
    "minimax-h3-highspeed": MiniMaxH3,
    "minimax-h3": MiniMaxH3,
    "yue2": YuE2,
}
