"""RelayMux Managed Serverless Worker: Lokarts 4-in-1 ONNX CV Engine (Two-Tier Modal App).

Shared Volume: `relaymux-shared-models` (`/models/lokarts-cv`).
Hosts BEN2 (~213 MiB), SAM 2.1 Hiera-Tiny (~61 MiB), Depth-Anything-V2 Small (~26-48 MiB),
and PP-OCRv5 (~21 MiB) inside ONE NVIDIA L4 (2c/8G) container (~330 MiB total weights)
with full 4-model GPU Memory Snapshot warmup, `scaledown_window=30s`, `max_containers=5` cost cap,
unified `POST /v1/cv/infer` (+ `/v1/cv/{ben2,sam2,depth,ocr}` aliases), and
RelayMux one-way `volume://` input egress isolation.
"""

import base64
import hashlib
import hmac
import io
import json
import math
import mimetypes
import os
from pathlib import Path
import re
import secrets
import time
from typing import Any

import modal

APP_NAME = os.environ["RELAYMUX_APP_NAME"]
VOLUME_NAME = os.environ.get("RELAYMUX_SHARED_VOLUME", "relaymux-shared-models")
AUTH_SECRET_NAME = os.environ["RELAYMUX_AUTH_SECRET_NAME"]
LOKARTS_MODELS_BASE_URL = os.environ.get("LOKARTS_MODELS_BASE_URL", "https://dl.lokarts.com/models").rstrip("/")
LOKARTS_DEPTH_MODEL_URL = os.environ.get("LOKARTS_DEPTH_MODEL_URL", "").strip()
LOKARTS_SAM2_ENC_FP16_BASE_URL = os.environ.get(
    "LOKARTS_SAM2_ENC_FP16_BASE_URL",
    "https://huggingface.co/onnx-community/sam2.1-hiera-tiny-ONNX/resolve/main/onnx",
).rstrip("/")
WEIGHTS_ROOT = "/models"
WEIGHTS_DIR = "/models/lokarts-cv"
INPUTS_DIR = "/models/lokarts-cv-inputs"
ALLOWED_VOLUME_INPUT_ROOTS = ("lokarts-cv-inputs",)
GPU_SPEC = os.environ.get("RELAYMUX_GPU", "L4")
WORKER_CPU = float(os.environ.get("RELAYMUX_WORKER_CPU", "2.0"))
WORKER_MEMORY_MIB = int(os.environ.get("RELAYMUX_WORKER_MEMORY_MIB", "8192"))
SCALEDOWN_WINDOW = int(os.environ.get("RELAYMUX_SCALEDOWN_WINDOW", "30"))
MAX_CONTAINERS = int(os.environ.get("RELAYMUX_MAX_CONTAINERS", "5"))
ENABLE_GPU_SNAPSHOT = os.environ.get("RELAYMUX_GPU_SNAPSHOT", "true").lower() == "true"
PROXY_AUTH = True
MAX_INPUT_BYTES = 24 * 1024 * 1024
INPUT_UPLOAD_TTL_SEC = 7200
INPUT_TMP_TTL_SEC = 900
INPUT_SWEEP_INTERVAL_SEC = 300
_LAST_INPUT_SWEEP_TS = 0.0

SUPPORTED_CV_TASKS = ("ben2", "sam2", "depth", "ocr")
OCR_DET_MAX_SIDE = 1280
OCR_DET_THRESH = 0.3
OCR_DET_BOX_THRESH = 0.5
OCR_DET_UNCLIP_RATIO = 1.6
OCR_DET_MIN_SIZE = 3
OCR_DET_MAX_CANDIDATES = 1000
OCR_REC_MAX_BOXES = 128
OCR_REC_HEIGHT = 48
OCR_REC_MIN_WIDTH = 320
OCR_REC_MAX_WIDTH = 1280
OCR_REC_BATCH_SIZE = 8
OCR_REC_DROP_SCORE = 0.4

IMAGE_EXT_BY_MIME = {
    "image/png": ".png",
    "image/jpeg": ".jpg",
    "image/webp": ".webp",
}

EXPECTED_MODEL_FILES: dict[str, tuple[str, ...]] = {
    "ben2": ("ben2/ben2_base.onnx",),
    "sam2": (
        "sam2.1_hiera_tiny/vision_encoder_fp16.onnx",
        "sam2.1_hiera_tiny/vision_encoder_fp16.onnx_data",
        "sam2.1_hiera_tiny/prompt_encoder_mask_decoder_fp16.onnx",
        "sam2.1_hiera_tiny/prompt_encoder_mask_decoder_fp16.onnx_data",
    ),
    "depth": ("depth-anything-v2/depth_anything_v2_small_fp16.onnx",),
    "ocr": ("ppocrv5/ppocrv5_det.onnx", "ppocrv5/ppocrv5_rec.onnx", "ppocrv5/ppocrv5_dict.txt"),
}

# Exact SHA-256 pins matching Lokarts R2 weights + pure CUDA FP16 SAM2 vision encoder (0 ConvInteger ops)
WEIGHT_DOWNLOAD_SPECS: tuple[dict[str, Any], ...] = (
    {
        "family": "ben2",
        "rel_path": "ben2/ben2_base.onnx",
        "url_suffix": "ben2/ben2_base.onnx",
        "sha256": "22cea62108ff53b7ccc20f7a008bf30494228d84b1687f29ecbe76936a998101",
    },
    {
        "family": "sam2",
        "rel_path": "sam2.1_hiera_tiny/prompt_encoder_mask_decoder_fp16.onnx",
        "url_suffix": "sam2.1_hiera_tiny/prompt_encoder_mask_decoder_fp16.onnx",
        "sha256": "00ac7200451f246e8307aa1a1648113f47dc45625738406403a0e6b86c69fc55",
    },
    {
        "family": "sam2",
        "rel_path": "sam2.1_hiera_tiny/prompt_encoder_mask_decoder_fp16.onnx_data",
        "url_suffix": "sam2.1_hiera_tiny/prompt_encoder_mask_decoder_fp16.onnx_data",
        "sha256": "027b457a53f5bd76bb401c59555448451d04b4eab6d2f6a6758406b40133ee2c",
    },
    {
        "family": "sam2",
        "rel_path": "sam2.1_hiera_tiny/vision_encoder_fp16.onnx",
        "url_suffix": "vision_encoder_fp16.onnx",
        "base_url_env": "LOKARTS_SAM2_ENC_FP16_BASE_URL",
        "default_base_url": LOKARTS_SAM2_ENC_FP16_BASE_URL,
        "sha256": "7773e79d589dada8e1e630cc7eb18b17b2c5b4faeb1eaab5ebf9df618ecbd50a",
    },
    {
        "family": "sam2",
        "rel_path": "sam2.1_hiera_tiny/vision_encoder_fp16.onnx_data",
        "url_suffix": "vision_encoder_fp16.onnx_data",
        "base_url_env": "LOKARTS_SAM2_ENC_FP16_BASE_URL",
        "default_base_url": LOKARTS_SAM2_ENC_FP16_BASE_URL,
        "sha256": "a4dd3759e9b6a476d991fb3493787992e78777e51462695e1bede71ae258103e",
    },
    {
        "family": "ocr",
        "rel_path": "ppocrv5/ppocrv5_det.onnx",
        "url_suffix": "ppocrv5/ppocrv5_det.onnx",
        "sha256": "1eb7b4f7ab657ebd1c66d5f79bca7497f29768a2e3c15e52daecbba1a8e4a039",
    },
    {
        "family": "ocr",
        "rel_path": "ppocrv5/ppocrv5_rec.onnx",
        "url_suffix": "ppocrv5/ppocrv5_rec.onnx",
        "sha256": "243a0f06d826761323e9045e9b113ab2c191c3aa50565585e628300b8eda0224",
    },
    {
        "family": "ocr",
        "rel_path": "ppocrv5/ppocrv5_dict.txt",
        "url_suffix": "ppocrv5/ppocrv5_dict.txt",
        "sha256": "d1979e9f794c464c0d2e0b70a7fe14dd978e9dc644c0e71f14158cdf8342af1b",
    },
    {
        "family": "depth",
        "rel_path": "depth-anything-v2/depth_anything_v2_small_fp16.onnx",
        "url_suffix": "depth-anything-v2/depth_anything_v2_small_fp16.onnx",
        "absolute_url_env": "LOKARTS_DEPTH_MODEL_URL",
        "sha256": "2df6223f206b5164e21f664ace61dabeb9bb6a49b8b5a3e00510b4807d0f5b04",
    },
)


def _file_sha256(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as fh:
        for chunk in iter(lambda: fh.read(1024 * 1024), b""):
            h.update(chunk)
    return h.hexdigest()


def ensure_cv_weights(
    *,
    weights_dir: Path | str = WEIGHTS_DIR,
    base_url: str | None = None,
    depth_url: str | None = None,
    families: set[str] | None = None,
    fetcher: Any = None,
) -> dict[str, Any]:
    """Download and SHA-256 verify all 4 Lokarts ONNX CV packs into the shared Modal Volume."""
    root = Path(weights_dir)
    root.mkdir(parents=True, exist_ok=True)
    eff_base = (base_url or os.environ.get("LOKARTS_MODELS_BASE_URL", LOKARTS_MODELS_BASE_URL)).rstrip("/")
    eff_depth_url = (depth_url or os.environ.get("LOKARTS_DEPTH_MODEL_URL", LOKARTS_DEPTH_MODEL_URL)).strip()

    downloaded: list[str] = []
    skipped: list[str] = []

    def _default_stream(url: str, dest_tmp: Path) -> str:
        import httpx

        h = hashlib.sha256()
        with httpx.Client(follow_redirects=True, timeout=300.0) as client:
            with client.stream("GET", url) as resp:
                resp.raise_for_status()
                with dest_tmp.open("wb") as out:
                    for chunk in resp.iter_bytes(chunk_size=1024 * 1024):
                        out.write(chunk)
                        h.update(chunk)
        return h.hexdigest()

    for spec in WEIGHT_DOWNLOAD_SPECS:
        if families is not None and spec["family"] not in families:
            continue
        rel = str(spec["rel_path"])
        expected_sha = spec.get("sha256")
        dest = root / rel
        dest.parent.mkdir(parents=True, exist_ok=True)
        if dest.is_file() and dest.stat().st_size > 0:
            if not expected_sha or _file_sha256(dest) == expected_sha:
                skipped.append(rel)
                continue

        if spec.get("absolute_url_env") and eff_depth_url:
            url = eff_depth_url
        elif spec.get("base_url_env"):
            spec_base = os.environ.get(str(spec["base_url_env"]), str(spec.get("default_base_url") or eff_base)).rstrip("/")
            url = f"{spec_base}/{spec['url_suffix']}"
        else:
            url = f"{eff_base}/{spec['url_suffix']}"
        tmp = dest.with_suffix(dest.suffix + ".tmp")
        try:
            if fetcher is not None:
                raw = bytes(fetcher(url))
                tmp.write_bytes(raw)
                actual_sha = hashlib.sha256(raw).hexdigest()
            else:
                actual_sha = _default_stream(url, tmp)
            if expected_sha and actual_sha != expected_sha:
                raise RuntimeError(
                    f"SHA-256 mismatch for {rel}: expected {expected_sha}, got {actual_sha}"
                )
            tmp.replace(dest)
            downloaded.append(rel)
        except Exception:
            tmp.unlink(missing_ok=True)
            raise

    return {"weights_dir": str(root), "downloaded": downloaded, "skipped": skipped}


def _pick_upload_ext(content_type: str, filename: str = "") -> str:
    clean_ct = str(content_type or "").split(";", 1)[0].strip().lower()
    if clean_ct in IMAGE_EXT_BY_MIME:
        return IMAGE_EXT_BY_MIME[clean_ct]
    if filename:
        suf = Path(str(filename)).suffix.lower()
        if re.fullmatch(r"\.[a-z0-9]{1,5}", suf):
            return suf
    guessed = mimetypes.guess_extension(clean_ct) if clean_ct else None
    if guessed and re.fullmatch(r"\.[a-z0-9]{1,5}", guessed.lower()):
        return guessed.lower()
    return ".png"


def resolve_volume_input_uri(
    uri: str,
    *,
    weights_root: Path | str = WEIGHTS_ROOT,
    max_bytes: int = MAX_INPUT_BYTES,
) -> Path:
    raw = str(uri or "").strip()
    if not raw.startswith("volume://"):
        raise ValueError("Invalid volume:// URI")
    rel = raw[len("volume://") :].lstrip("/")
    parts = Path(rel).parts
    if not parts or ".." in parts or parts[0] not in ALLOWED_VOLUME_INPUT_ROOTS:
        raise ValueError("Unsupported shared volume input prefix")
    root = Path(weights_root).resolve()
    allowed_base = (root / parts[0]).resolve()
    candidate = (root / rel).resolve()
    if not candidate.is_relative_to(allowed_base) or not candidate.is_file():
        raise ValueError("Shared volume input image missing or out of bounds")
    size = candidate.stat().st_size
    if size <= 0 or size > max_bytes:
        raise ValueError(f"Shared volume input image size invalid ({size} bytes; limit {max_bytes} bytes)")
    return candidate


def cleanup_uploaded_volume_input(
    uri: str,
    *,
    inputs_root: Path | str = INPUTS_DIR,
    weights_root: Path | str = WEIGHTS_ROOT,
) -> bool:
    raw = str(uri or "").strip()
    if not raw.startswith("volume://"):
        return False
    rel = raw[len("volume://") :].lstrip("/")
    uploads_dir = (Path(inputs_root) / "uploads").resolve()
    candidate = (Path(weights_root) / rel).resolve()
    if not candidate.is_relative_to(uploads_dir) or not candidate.is_file():
        return False
    try:
        candidate.unlink(missing_ok=True)
        return True
    except Exception:
        return False


def sweep_expired_uploaded_inputs(
    *,
    inputs_root: Path | str = INPUTS_DIR,
    ttl_sec: int = INPUT_UPLOAD_TTL_SEC,
    tmp_ttl_sec: int = INPUT_TMP_TTL_SEC,
    now_ts: float | None = None,
) -> int:
    uploads_dir = (Path(inputs_root) / "uploads").resolve()
    if not uploads_dir.is_dir():
        return 0
    now = float(now_ts if now_ts is not None else time.time())
    removed = 0
    for entry in uploads_dir.iterdir():
        if not entry.is_file():
            continue
        try:
            age = now - entry.stat().st_mtime
            limit = tmp_ttl_sec if entry.name.endswith(".tmp") else ttl_sec
            if age > limit:
                entry.unlink(missing_ok=True)
                removed += 1
        except Exception:
            continue
    return removed


def consume_volume_input_bytes(
    uri: str,
    *,
    weights_root: Path | str = WEIGHTS_ROOT,
    inputs_root: Path | str = INPUTS_DIR,
    max_bytes: int = MAX_INPUT_BYTES,
    vol: Any = None,
) -> bytes:
    if vol is not None and hasattr(vol, "reload"):
        try:
            vol.reload()
        except Exception:
            pass
    try:
        path = resolve_volume_input_uri(uri, weights_root=weights_root, max_bytes=max_bytes)
        return path.read_bytes()
    finally:
        cleaned = cleanup_uploaded_volume_input(uri, inputs_root=inputs_root, weights_root=weights_root)
        if cleaned and vol is not None and hasattr(vol, "commit"):
            try:
                vol.commit()
            except Exception:
                pass


def _scale_coord_to_1024(val: float, orig_dim: int) -> float:
    f = float(val)
    if f > 1.0 and orig_dim > 0:
        scaled = (f / float(orig_dim)) * 1024.0
    else:
        scaled = f * 1024.0
    return max(0.0, min(1024.0, scaled))


def _build_sam2_prompt_tensors(
    points: list[dict[str, Any]] | None,
    box: dict[str, Any] | list[float] | tuple[float, ...] | None,
    orig_w: int,
    orig_h: int,
) -> tuple[Any, Any, Any]:
    """Assemble real `prompt_encoder_mask_decoder_fp16.onnx` inputs for point / box / point+box."""
    import numpy as np

    pts: list[list[float]] = []
    lbls: list[int] = []
    for pt in (points or []):
        if not isinstance(pt, dict):
            continue
        px = _scale_coord_to_1024(float(pt.get("x", 0.5)), orig_w)
        py = _scale_coord_to_1024(float(pt.get("y", 0.5)), orig_h)
        pts.append([px, py])
        lbls.append(int(pt.get("label", 1)))

    boxes: list[list[float]] = []
    if isinstance(box, dict) and box:
        if "x0" in box or "x1" in box:
            bx0 = _scale_coord_to_1024(float(box.get("x0", 0.0)), orig_w)
            by0 = _scale_coord_to_1024(float(box.get("y0", 0.0)), orig_h)
            bx1 = _scale_coord_to_1024(float(box.get("x1", 1.0)), orig_w)
            by1 = _scale_coord_to_1024(float(box.get("y1", 1.0)), orig_h)
        else:
            rx = float(box.get("x", 0.0))
            ry = float(box.get("y", 0.0))
            rw = float(box.get("w", 1.0))
            rh = float(box.get("h", 1.0))
            bx0 = _scale_coord_to_1024(rx, orig_w)
            by0 = _scale_coord_to_1024(ry, orig_h)
            bx1 = _scale_coord_to_1024(rx + rw, orig_w)
            by1 = _scale_coord_to_1024(ry + rh, orig_h)
        boxes.append([min(bx0, bx1), min(by0, by1), max(bx0, bx1), max(by0, by1)])
    elif isinstance(box, (list, tuple)) and len(box) == 4:
        bx0 = _scale_coord_to_1024(float(box[0]), orig_w)
        by0 = _scale_coord_to_1024(float(box[1]), orig_h)
        bx1 = _scale_coord_to_1024(float(box[2]), orig_w)
        by1 = _scale_coord_to_1024(float(box[3]), orig_h)
        boxes.append([min(bx0, bx1), min(by0, by1), max(bx0, bx1), max(by0, by1)])

    if not pts and not boxes:
        pts, lbls = [[512.0, 512.0]], [1]

    # Official Meta SAM2 contract: append a (0, 0, label=-1) pad token when no box prompt is present
    if pts and not boxes:
        pts.append([0.0, 0.0])
        lbls.append(-1)

    if pts:
        input_points = np.array([[pts]], dtype=np.float32)  # [1, 1, N, 2]
        input_labels = np.array([[lbls]], dtype=np.int64)   # [1, 1, N]
    else:
        input_points = np.zeros((1, 1, 0, 2), dtype=np.float32)
        input_labels = np.zeros((1, 1, 0), dtype=np.int64)

    if boxes:
        input_boxes = np.array([boxes], dtype=np.float32)   # [1, M, 4]
    else:
        input_boxes = np.zeros((1, 0, 4), dtype=np.float32)

    return input_points, input_labels, input_boxes


def _order_quad_clockwise(pts: Any) -> Any:
    """Order 4 points strictly clockwise starting from top-left: [tl, tr, br, bl]."""
    import numpy as np

    arr = np.asarray(pts, dtype=np.float32).reshape(4, 2)
    x_sorted = arr[np.argsort(arr[:, 0]), :]
    left_two = x_sorted[:2, :]
    right_two = x_sorted[2:, :]
    left_two = left_two[np.argsort(left_two[:, 1]), :]
    tl, bl = left_two[0], left_two[1]
    right_two = right_two[np.argsort(right_two[:, 1]), :]
    tr, br = right_two[0], right_two[1]
    return np.array([tl, tr, br, bl], dtype=np.float32)


def _db_box_score_fast(prob_map: Any, box_pts: Any) -> float:
    import cv2
    import numpy as np

    h, w = prob_map.shape[:2]
    box = np.asarray(box_pts, dtype=np.float32).copy()
    xmin = max(0, min(w - 1, int(math.floor(float(box[:, 0].min())))))
    xmax = max(0, min(w - 1, int(math.ceil(float(box[:, 0].max())))))
    ymin = max(0, min(h - 1, int(math.floor(float(box[:, 1].min())))))
    ymax = max(0, min(h - 1, int(math.ceil(float(box[:, 1].max())))))
    mask = np.zeros((ymax - ymin + 1, xmax - xmin + 1), dtype=np.uint8)
    box[:, 0] -= xmin
    box[:, 1] -= ymin
    cv2.fillPoly(mask, [box.reshape(1, -1, 2).astype(np.int32)], 1)
    return float(cv2.mean(prob_map[ymin : ymax + 1, xmin : xmax + 1], mask)[0])


def _db_unclip_polygon(poly: Any, unclip_ratio: float = OCR_DET_UNCLIP_RATIO) -> Any:
    import cv2
    import numpy as np
    import pyclipper

    pts = np.asarray(poly, dtype=np.float32).reshape(-1, 2)
    area = abs(float(cv2.contourArea(pts)))
    perimeter = float(cv2.arcLength(pts, True))
    if area <= 0.0 or perimeter <= 1e-6:
        return None
    distance = area * unclip_ratio / perimeter
    scale = 100.0
    offset = pyclipper.PyclipperOffset()
    offset.AddPath(
        np.round(pts * scale).astype(np.int64).tolist(),
        pyclipper.JT_ROUND,
        pyclipper.ET_CLOSEDPOLYGON,
    )
    expanded = offset.Execute(distance * scale)
    if not expanded:
        return None
    largest = max(expanded, key=lambda p: abs(cv2.contourArea(np.asarray(p, dtype=np.float32))))
    return (np.asarray(largest, dtype=np.float32) / scale).reshape(-1, 1, 2)


def _sort_ocr_quads(quads: list[Any]) -> list[Any]:
    """Sort quads top-to-bottom, breaking ties on the same visual line left-to-right."""
    if len(quads) <= 1:
        return quads
    ordered = sorted(quads, key=lambda q: (float(q[0][1]), float(q[0][0])))
    for i in range(len(ordered) - 1):
        for j in range(i, -1, -1):
            y_diff = abs(float(ordered[j + 1][0][1]) - float(ordered[j][0][1]))
            h_ref = max(10.0, float(ordered[j][3][1] - ordered[j][0][1]) * 0.5)
            if y_diff < h_ref and float(ordered[j + 1][0][0]) < float(ordered[j][0][0]):
                ordered[j], ordered[j + 1] = ordered[j + 1], ordered[j]
            else:
                break
    return ordered


def _detect_dbnet_quads(
    prob_map: Any,
    orig_w: int,
    orig_h: int,
    *,
    thresh: float = OCR_DET_THRESH,
    box_thresh: float = OCR_DET_BOX_THRESH,
    unclip_ratio: float = OCR_DET_UNCLIP_RATIO,
) -> list[Any]:
    import cv2
    import numpy as np

    det_h, det_w = prob_map.shape[:2]
    bitmap = (prob_map > thresh).astype(np.uint8) * 255
    contours, _ = cv2.findContours(bitmap, cv2.RETR_LIST, cv2.CHAIN_APPROX_SIMPLE)
    quads: list[Any] = []
    for contour in contours[:OCR_DET_MAX_CANDIDATES]:
        if len(contour) < 4:
            continue
        rect = cv2.minAreaRect(contour)
        sside = min(rect[1][0], rect[1][1])
        if sside < OCR_DET_MIN_SIZE:
            continue
        box = _order_quad_clockwise(cv2.boxPoints(rect))
        score = _db_box_score_fast(prob_map, box)
        if score < box_thresh:
            continue
        expanded = _db_unclip_polygon(box, unclip_ratio=unclip_ratio)
        if expanded is None or len(expanded) < 4:
            continue
        exp_rect = cv2.minAreaRect(expanded)
        exp_sside = min(exp_rect[1][0], exp_rect[1][1])
        if exp_sside < OCR_DET_MIN_SIZE + 2:
            continue
        exp_box = _order_quad_clockwise(cv2.boxPoints(exp_rect))
        exp_box[:, 0] = np.clip(exp_box[:, 0] * (orig_w / float(det_w)), 0.0, float(orig_w))
        exp_box[:, 1] = np.clip(exp_box[:, 1] * (orig_h / float(det_h)), 0.0, float(orig_h))
        w_span = float(exp_box[:, 0].max() - exp_box[:, 0].min())
        h_span = float(exp_box[:, 1].max() - exp_box[:, 1].min())
        if w_span < 4.0 or h_span < 4.0:
            continue
        quads.append(exp_box)
    return _sort_ocr_quads(quads)


def _warp_ocr_crop(bgr_img: Any, quad: Any) -> Any:
    import cv2
    import numpy as np

    tl, tr, br, bl = quad
    crop_w = int(round(max(float(np.linalg.norm(tr - tl)), float(np.linalg.norm(br - bl)))))
    crop_h = int(round(max(float(np.linalg.norm(bl - tl)), float(np.linalg.norm(br - tr)))))
    if crop_w < 2 or crop_h < 2:
        return None
    dst = np.array(
        [[0.0, 0.0], [float(crop_w), 0.0], [float(crop_w), float(crop_h)], [0.0, float(crop_h)]],
        dtype=np.float32,
    )
    matrix = cv2.getPerspectiveTransform(quad.astype(np.float32), dst)
    crop = cv2.warpPerspective(
        bgr_img,
        matrix,
        (crop_w, crop_h),
        borderMode=cv2.BORDER_REPLICATE,
        flags=cv2.INTER_CUBIC,
    )
    if crop.shape[0] / float(max(crop.shape[1], 1)) >= 1.5:
        crop = cv2.rotate(crop, cv2.ROTATE_90_COUNTERCLOCKWISE)
    return crop
