"""BEN2, SAM2, Depth Anything and PP-OCR with reviewed local ONNX files."""
from hashlib import sha256
import base64

from .base import Runner, choice, image_result, number


WEIGHTS = {
    "ben2": "ben2/ben2_base.onnx",
    "encoder": "sam2.1_hiera_tiny/vision_encoder_fp16.onnx",
    "decoder": "sam2.1_hiera_tiny/prompt_encoder_mask_decoder_fp16.onnx",
    "depth": "depth-anything-v2/depth_anything_v2_small_fp16.onnx",
    "detect": "ppocrv5/ppocrv5_det.onnx",
    "recognize": "ppocrv5/ppocrv5_rec.onnx",
}


def chw(array, mean, scale):
    import numpy as np
    return np.moveaxis((array.astype(np.float32) / 255 - np.float32(mean)) / np.float32(scale), -1, 0)[None]


def forward(session, tensor):
    import numpy as np
    slot = session.get_inputs()[0]
    if slot.type == "tensor(float16)":
        tensor = tensor.astype(np.float16)
    return session.run(None, {slot.name: tensor})


def square(session, image, edge):
    from PIL import Image
    import numpy as np
    pixels = np.asarray(image.convert("RGB").resize((edge, edge), Image.Resampling.BILINEAR))
    return forward(session, chw(pixels, (.485, .456, .406), (.229, .224, .225)))


def point_inputs(body, width, height):
    import numpy as np

    def coordinate(value, dimension):
        n = number({"coordinate": value}, "coordinate", 0, 0, dimension)
        return n * 1024 / (dimension if n > 1 else 1)

    points = body.get("points", [])
    if not isinstance(points, list) or len(points) > 32:
        raise ValueError("invalid SAM2 points")
    coordinates, labels, boxes = [], [], []
    for point in points:
        if not isinstance(point, dict) or not {"x", "y"} <= point.keys() or point.keys() - {"x", "y", "label"}:
            raise ValueError("invalid SAM2 point")
        coordinates.append([coordinate(point["x"], width), coordinate(point["y"], height)])
        labels.append(number(point, "label", 1, 0, 1, integer=True))
    box = body.get("box")
    if isinstance(box, dict):
        if set(box) == {"x0", "y0", "x1", "y1"}:
            box = [box[k] for k in ("x0", "y0", "x1", "y1")]
        elif set(box) == {"x", "y", "w", "h"}:
            x, y, w, h = (number(box, k, 0, 0, d) for k, d in zip(("x", "y", "w", "h"), (width, height, width, height)))
            box = [x, y, x + w, y + h]
    if box is not None:
        if not isinstance(box, list) or len(box) != 4:
            raise ValueError("invalid SAM2 box")
        x0, y0, x1, y1 = (coordinate(v, d) for v, d in zip(box, (width, height, width, height)))
        boxes.append([min(x0, x1), min(y0, y1), max(x0, x1), max(y0, y1)])
    elif not coordinates:
        coordinates.append([512, 512])
        labels.append(1)
    if not boxes:
        coordinates.append([0, 0])
        labels.append(-1)
    return {"input_points": np.array(coordinates, dtype=np.float32).reshape(1, 1, -1, 2),
            "input_labels": np.array(labels, dtype=np.int64).reshape(1, 1, -1),
            "input_boxes": np.array(boxes, dtype=np.float32).reshape(1, -1, 4)}


def ctc(sequence, charset):
    text, confidence = [], []
    previous = 0
    for row in sequence:
        index = int(row.argmax())
        if 0 < index <= len(charset) and index != previous:
            text.append(charset[index - 1])
            confidence.append(float(row[index]))
        previous = index
    return "".join(text), sum(confidence) / len(confidence) if confidence else 0.0


class Lokarts(Runner):
    def open_model(self, root):
        import onnxruntime as ort
        if "CUDAExecutionProvider" not in ort.get_available_providers():
            raise ValueError("ONNX CUDA provider required")
        self.sessions = {name: ort.InferenceSession(str(root / path), providers=["CUDAExecutionProvider", "CPUExecutionProvider"])
                         for name, path in WEIGHTS.items()}
        if any(session.get_providers()[0] != "CUDAExecutionProvider" for session in self.sessions.values()):
            raise ValueError("ONNX CUDA provider unavailable")
        self.charset = (root / "ppocrv5/ppocrv5_dict.txt").read_text(encoding="utf-8").splitlines() + [" "]

    def run(self, image, body):
        task = choice(body, "task", "", ("ben2", "sam2", "depth", "ocr"))
        rgb = image.convert("RGB")
        runners = {"ben2": self.ben2, "depth": self.depth, "sam2": self.sam2, "ocr": self.ocr}
        result = runners[task](rgb, body)
        return dict(result, task=task, width=rgb.width, height=rgb.height)

    @staticmethod
    def png_field(name, image):
        encoded = image_result(image)["b64_json"]
        return {name: encoded, "sha256": sha256(base64.b64decode(encoded)).hexdigest()}

    def ben2(self, image, _):
        import numpy as np
        from PIL import Image
        values = square(self.sessions["ben2"], image, 1024)[0].astype(np.float32).reshape(1024, 1024)
        if values.min() < -0.05 or values.max() > 1.05:
            values = 1 / (1 + np.exp(-values.clip(-20, 20)))
        alpha = Image.fromarray(np.uint8(np.rint(values.clip(0, 1) * 255))).resize(image.size, Image.Resampling.BILINEAR)
        return self.png_field("alpha_png_b64", alpha)

    def depth(self, image, body):
        import cv2
        import numpy as np
        from PIL import Image
        encoding = choice(body, "depth_encoding", "u16rg", ("u8", "u16rg"))
        samples = square(self.sessions["depth"], image, 518)[0].squeeze().astype(np.float32)
        low, high = np.percentile(samples, (1, 99))
        scaled = cv2.resize(((samples - low) / max(high - low, 1e-6)).clip(0, 1), image.size).clip(0, 1)
        if encoding == "u8":
            pixels = np.uint8(np.rint(scaled * 255))
        else:
            value = np.uint16(np.rint(scaled * 65535))
            pixels = np.uint8(np.stack((value >> 8, value & 255, np.zeros_like(value)), axis=-1))
        return dict(self.png_field("depth_png_b64", Image.fromarray(pixels)), depth_encoding=encoding)

    def sam2(self, image, body):
        import cv2
        import numpy as np
        from PIL import Image
        feed = point_inputs(body, *image.size)
        encoder, decoder = (self.sessions[k] for k in ("encoder", "decoder"))
        feed.update(zip((out.name for out in encoder.get_outputs()), square(encoder, image, 1024), strict=True))
        feed.update(mask_input=np.zeros((1, 1, 256, 256), dtype=np.float32), has_mask_input=np.zeros(1, dtype=np.float32))
        args = {slot.name: feed[slot.name].astype(np.float16) if slot.type == "tensor(float16)" else feed[slot.name]
                for slot in decoder.get_inputs()}
        outputs = dict(zip((out.name for out in decoder.get_outputs()), decoder.run(None, args), strict=True))
        scores, masks = outputs["iou_scores"], outputs["pred_masks"]
        index = int(scores.reshape(-1).argmax())
        plane = masks.reshape(-1, *masks.shape[-2:])[index].astype(np.float32)
        mask = Image.fromarray(np.uint8(cv2.resize(plane, image.size) > 0) * 255)
        return dict(self.png_field("mask_png_b64", mask), score=round(float(scores.reshape(-1)[index]), 4))

    def ocr(self, image, _):
        import cv2
        import numpy as np
        width, height = image.size
        pixels = np.asarray(image)[..., ::-1]
        scale = min(1, 1280 / max(image.size))
        det_size = tuple(max(32, 32 * round(d * scale / 32)) for d in image.size)
        heat = forward(self.sessions["detect"], chw(cv2.resize(pixels, det_size), (.485, .456, .406), (.229, .224, .225)))[0].squeeze()
        contours, _ = cv2.findContours(np.uint8(heat > .3), cv2.RETR_LIST, cv2.CHAIN_APPROX_SIMPLE)
        quads = []
        for contour in sorted(contours, key=cv2.contourArea, reverse=True)[:1000]:
            center, (w, h), angle = cv2.minAreaRect(contour)
            if min(w, h) < 3:
                continue
            x, y, bw, bh = cv2.boundingRect(contour)
            inside = np.zeros((bh, bw), dtype=np.uint8)
            cv2.drawContours(inside, [contour - (x, y)], 0, 1, -1)
            if cv2.mean(heat[y:y+bh, x:x+bw].astype(np.float32), mask=inside)[0] < .5:
                continue
            padding = 1.6 * w * h / (w + h)
            quad = cv2.boxPoints((center, (w + padding, h + padding), angle))
            quad = (quad / (heat.shape[1], heat.shape[0])).clip(0, 1).astype(np.float32)
            quads.append(quad)
        quads.sort(key=lambda q: (round(float(q[:, 1].min()) * height / 12), float(q[:, 0].min())))
        items = []
        for quad in quads[:128]:
            xy = quad * np.float32((width, height))
            order = np.argsort(xy[:, 0])
            a, d = sorted(xy[order[:2]], key=lambda p: p[1])
            b, c = sorted(xy[order[2:]], key=lambda p: p[1])
            cw = max(1, round(max(np.linalg.norm(b - a), np.linalg.norm(c - d))))
            ch = max(1, round(max(np.linalg.norm(c - b), np.linalg.norm(d - a))))
            matrix = cv2.getPerspectiveTransform(np.float32((a, b, c, d)), np.float32(((0, 0), (cw, 0), (cw, ch), (0, ch))))
            cropped = cv2.warpPerspective(pixels, matrix, (cw, ch), borderMode=cv2.BORDER_REPLICATE)
            if ch > cw * 1.5:
                cropped, cw, ch = np.rot90(cropped), ch, cw
            target = max(16, min(1280, round(48 * cw / ch)))
            tensor = np.zeros((1, 3, 48, max(320, target)), dtype=np.float32)
            tensor[:, :, :, :target] = chw(cv2.resize(cropped, (target, 48)), .5, .5)
            text, confidence = ctc(forward(self.sessions["recognize"], tensor)[0][0], self.charset)
            if text and confidence >= .4:
                x, y = (float(v) for v in quad.min(axis=0))
                right, bottom = (float(v) for v in quad.max(axis=0))
                items.append(dict(text=text, confidence=round(confidence, 4), quad=quad.tolist(),
                                  region=dict(x=x, y=y, w=right - x, h=bottom - y)))
        return {"items": items}
