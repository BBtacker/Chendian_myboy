"""
EfficientNet-B3 特征提取（旧方案，仅作为 ArcFace 不可用时的兜底）
================================================================
基于 ONNX Runtime 的 EfficientNet-B3 特征提取：
1. 加载 efficientnet_b3.onnx（去掉分类头的特征层，输出 1536 维特征向量）
2. 图片预处理：resize 300x300 -> normalize（ImageNet 标准）
3. 推理输出 1536 维 float32 特征向量（L2 归一化）

注意：该项目原先生成的“特征描述”（把向量分段映射成上唇上翘程度等指标）
属于占位实现、没有医学依据，已移除。现在辅助证据由 MediaPipe 的真实几何测量提供。
"""

import os

import numpy as np
from PIL import Image

BASE_DIR = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
MODEL_PATH = os.environ.get("MODEL_PATH", os.path.join(BASE_DIR, "models", "efficientnet_b3.onnx"))
INPUT_SIZE = int(os.environ.get("INPUT_SIZE", "300"))
FEATURE_DIM = int(os.environ.get("FEATURE_DIM", "1536"))

# ImageNet 归一化参数（torchvision 标准）
MEAN = np.array([0.485, 0.456, 0.406], dtype=np.float32)
STD = np.array([0.229, 0.224, 0.225], dtype=np.float32)

_session = None
_input_name = None


def load_model():
    """加载 ONNX 模型（惰性加载，首次请求时初始化）"""
    global _session, _input_name
    if _session is not None:
        return _session

    if not os.path.exists(MODEL_PATH):
        raise FileNotFoundError(
            f"模型文件不存在: {MODEL_PATH}。请下载 efficientnet_b3.onnx 放入 models/ 目录，"
            "获取方式见 feature_extractor/README.md"
        )

    import onnxruntime as ort

    _session = ort.InferenceSession(MODEL_PATH, providers=["CPUExecutionProvider"])
    _input_name = _session.get_inputs()[0].name

    output_shape = _session.get_outputs()[0].shape
    if output_shape and len(output_shape) == 2 and output_shape[1] != FEATURE_DIM:
        print(f"[warn] 模型输出维度 {output_shape[1]} 与配置 {FEATURE_DIM} 不一致，"
              "请检查模型是否已去掉分类头", flush=True)

    print(f"[OK] 模型加载成功: {MODEL_PATH} (输入: {_input_name})", flush=True)
    return _session


def preprocess(image: Image.Image) -> np.ndarray:
    """图片预处理：resize -> RGB -> CHW -> normalize"""
    w, h = image.size
    shorter = min(w, h)
    image = image.crop(((w - shorter) // 2, (h - shorter) // 2,
                        (w + shorter) // 2, (h + shorter) // 2))
    image = image.resize((INPUT_SIZE, INPUT_SIZE), Image.BILINEAR)

    arr = np.asarray(image, dtype=np.float32)
    if arr.ndim == 2:
        arr = np.stack([arr] * 3, axis=-1)
    elif arr.shape[2] == 4:
        arr = arr[:, :, :3]

    arr = arr.transpose(2, 0, 1)
    arr = (arr / 255.0 - MEAN[:, None, None]) / STD[:, None, None]
    return arr.astype(np.float32)


def extract_feature(image: Image.Image) -> np.ndarray:
    """提取 1536 维特征向量（L2 归一化）"""
    session = load_model()
    tensor = preprocess(image)
    tensor = tensor[np.newaxis, ...]

    outputs = session.run(None, {_input_name: tensor})
    feature = np.asarray(outputs[0]).reshape(-1)

    if feature.shape[0] != FEATURE_DIM:
        raise ValueError(
            f"模型输出维度 {feature.shape[0]} != {FEATURE_DIM}，"
            "请使用去掉分类头(Classifier)的 EfficientNet-B3 ONNX 模型。"
        )

    norm = np.linalg.norm(feature)
    if norm > 0:
        feature = feature / norm
    return feature.astype(np.float32)