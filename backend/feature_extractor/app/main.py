"""
本地特征提取服务入口 (FastAPI)
=============================
所有图片处理均在本机完成，不向任何外部 API 发送图片。

处理流程：
  1. MediaPipe Face Landmarker：人脸检测 + 姿态/清晰度/占比质量门控 + 面部几何测量
  2. ArcFace（InsightFace w600k_r50.onnx）：对齐后输出 512 维特征向量
     （模型缺失时回退 EfficientNet-B3 1536 维）

接口:
  POST /extract     multipart 上传图片 -> 特征向量 + 测量值 + 质量评估
  GET  /health      健康检查

启动: uvicorn app.main:app --host 0.0.0.0 --port 8085
"""

import io
import os
import time

from fastapi import FastAPI, File, UploadFile
from fastapi.responses import JSONResponse

from app import extractor, embedding

app = FastAPI(title="Local Face Feature Extractor", version="2.0.0")


@app.on_event("startup")
def warmup():
    # 预热本地模型，避免首个请求慢
    try:
        embedding.warmup_arcface()
    except Exception as e:
        print(f"[warn] ArcFace 预热失败: {e}", flush=True)
    try:
        from app import facemesh
        facemesh.warmup()
    except Exception as e:
        print(f"[warn] FaceLandmarker 预热失败: {e}", flush=True)


@app.get("/health")
def health():
    from app import facemesh
    arcface_ready = embedding.arcface_available()
    return {
        "status": "ok",
        "embedding_backend": "arcface_w600k_r50" if arcface_ready else "efficientnet_b3",
        "embedding_dim": 512 if arcface_ready else extractor.FEATURE_DIM,
        "arcface_model": embedding.ARCFACE_PATH,
        "face_landmarker_model": facemesh.MODEL_PATH,
        "face_landmarker_available": os.path.exists(facemesh.MODEL_PATH),
    }


@app.post("/extract")
async def extract(image: UploadFile = File(...)):
    """提取人脸特征向量、面部几何测量值与图片质量评估（全部本地计算）"""
    start = time.time()

    _allowed_ext = (".jpg", ".jpeg", ".png", ".webp", ".gif", ".bmp")
    _fname = (image.filename or "").lower()
    _ct = (image.content_type or "").lower()
    if not (_ct.startswith("image/") or _fname.endswith(_allowed_ext)):
        return JSONResponse(status_code=400, content={"code": 0, "msg": "不支持的图片类型: " + str(image.content_type)})

    data = await image.read()
    if len(data) == 0:
        return JSONResponse(status_code=400, content={"code": 0, "msg": "图片内容为空"})

    try:
        from PIL import Image
        img = Image.open(io.BytesIO(data))
        img.load()
        img = img.convert("RGB")
    except Exception as e:
        return JSONResponse(status_code=400, content={"code": 0, "msg": f"图片解码失败: {e}"})

    # 1) 人脸检测 + 质量门控 + 几何测量
    face_detected = True
    measurements: dict = {}
    quality = {
        "usable": False, "reason": "人脸几何分析未执行",
        "yaw_deg": 0.0, "pitch_deg": 0.0, "blur_score": 0.0, "face_area_ratio": 0.0,
    }
    align_points = None
    bbox = None
    try:
        from app import facemesh
        mesh = facemesh.extract_measurements(img)
        face_detected = bool(mesh.get("face_detected", False))
        measurements = mesh.get("measurements", {}) or {}
        quality = mesh.get("quality", quality)
        align_points = mesh.get("align_points")
        bbox = mesh.get("bbox")
    except Exception as e:
        print(f"[warn] FaceLandmarker 不可用，无法完成人脸质量门控: {e}", flush=True)
        face_detected = True
        quality = {
            **quality,
            "usable": False,
            "reason": f"人脸几何分析组件不可用: {e}",
        }

    # 2) 特征向量（未检测到人脸时返回空向量，由 Go 侧剔除该图）
    if not face_detected:
        return {
            "code": 1,
            "msg": "success",
            "feature_vector": [],
            "dimension": 0,
            "embedding_model": "",
            "face_detected": False,
            "measurements": {},
            "quality": quality,
            "landmark_count": 0,
            "elapsed_ms": int((time.time() - start) * 1000),
        }

    try:
        feature, model_name = embedding.extract_embedding(img, align_points=align_points, bbox=bbox)
    except Exception as e:
        return JSONResponse(status_code=500, content={"code": 0, "msg": f"特征提取失败: {e}"})

    return {
        "code": 1,
        "msg": "success",
        "feature_vector": feature.tolist(),
        "dimension": int(feature.shape[0]),
        "embedding_model": model_name,
        "face_detected": True,
        "measurements": measurements,
        "quality": quality,
        "elapsed_ms": int((time.time() - start) * 1000),
    }