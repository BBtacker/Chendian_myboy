"""
人脸特征向量提取
================
优先使用 ArcFace（InsightFace w600k_r50.onnx，512 维）：
  - 使用 FaceLandmarker 的 5 个关键点做人脸对齐（112x112）
  - 输入归一化 (x-127.5)/127.5，输出 512 维 L2 归一化向量

若 ArcFace 模型不存在，自动回退到旧的 EfficientNet-B3（1536 维），
保证服务在未放置 ArcFace 模型时仍可运行。
"""

import os

import numpy as np
from PIL import Image

BASE_DIR = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
ARCFACE_PATH = os.environ.get(
    "ARCFACE_MODEL_PATH", os.path.join(BASE_DIR, "models", "arcface_w600k_r50.onnx")
)

# ArcFace 112x112 标准 5 点模板
_ARCFACE_TEMPLATE = np.array([
    [38.2946, 51.6963],
    [73.5318, 51.5014],
    [56.0252, 71.7366],
    [41.5493, 92.3655],
    [70.7299, 92.2041],
], dtype=np.float32)

_arc_session = None
_arc_input_name = None


def arcface_available() -> bool:
    return os.path.exists(ARCFACE_PATH)


def _load_arcface():
    global _arc_session, _arc_input_name
    if _arc_session is not None:
        return _arc_session
    if not os.path.exists(ARCFACE_PATH):
        return None
    import onnxruntime as ort
    _arc_session = ort.InferenceSession(ARCFACE_PATH, providers=["CPUExecutionProvider"])
    _arc_input_name = _arc_session.get_inputs()[0].name
    print(f"[OK] ArcFace 模型加载成功: {ARCFACE_PATH} (输入: {_arc_input_name})", flush=True)
    return _arc_session


def warmup_arcface():
    try:
        sess = _load_arcface()
        if sess is None:
            print(f"[warn] 未找到 ArcFace 模型 {ARCFACE_PATH}，将回退 EfficientNet-B3", flush=True)
            return False
        return True
    except Exception as e:
        print(f"[warn] ArcFace 预热失败: {e}", flush=True)
        return False


def _align_face(image: Image.Image, align_points, bbox):
    """按 ArcFace 标准模板做人脸对齐；cv2 不可用或无关键点时退化为裁剪缩放。"""
    if align_points is not None and len(align_points) == 5:
        try:
            import cv2
            src = np.asarray(align_points, dtype=np.float32)
            M, _ = cv2.estimateAffinePartial2D(src, _ARCFACE_TEMPLATE, method=cv2.LMEDS)
            if M is not None:
                aligned = cv2.warpAffine(
                    np.asarray(image.convert("RGB")), M, (112, 112), borderValue=0.0
                )
                return Image.fromarray(aligned)
        except Exception:
            pass

    rgb = image.convert("RGB")
    w, h = rgb.size
    if bbox is not None and len(bbox) == 4:
        x1, y1, x2, y2 = bbox
        cx, cy = (x1 + x2) / 2.0, (y1 + y2) / 2.0
        side = max(x2 - x1, y2 - y1) * 1.3
        x1, y1 = int(max(0, cx - side / 2)), int(max(0, cy - side / 2))
        x2, y2 = int(min(w, cx + side / 2)), int(min(h, cy + side / 2))
        rgb = rgb.crop((x1, y1, max(x2, x1 + 1), max(y2, y1 + 1)))
    else:
        shorter = min(w, h)
        rgb = rgb.crop(((w - shorter) // 2, (h - shorter) // 2, (w + shorter) // 2, (h + shorter) // 2))
    return rgb.resize((112, 112), Image.BILINEAR)


def _extract_arcface(image: Image.Image, align_points, bbox):
    sess = _load_arcface()
    if sess is None:
        return None
    aligned = _align_face(image, align_points, bbox)
    arr = np.asarray(aligned, dtype=np.float32)
    arr = (arr - 127.5) / 127.5
    arr = arr.transpose(2, 0, 1)[np.newaxis, ...].astype(np.float32)
    out = sess.run(None, {_arc_input_name: arr})[0].reshape(-1)
    if out.shape[0] != 512:
        raise ValueError(f"ArcFace 模型输出维度 {out.shape[0]} != 512，请检查模型文件")
    norm = np.linalg.norm(out)
    if norm > 0:
        out = out / norm
    return out.astype(np.float32)


def extract_embedding(image: Image.Image, align_points=None, bbox=None):
    """返回 (feature_vector: np.ndarray, model_name: str)。

    优先 ArcFace(512)；不可用时回退 EfficientNet-B3(1536)。
    """
    if arcface_available():
        vec = _extract_arcface(image, align_points, bbox)
        if vec is not None:
            return vec, "arcface_w600k_r50"

    from app import extractor as b3_extractor
    vec = b3_extractor.extract_feature(image)
    return vec, "efficientnet_b3"