# 特征提取服务（MediaPipe FaceLandmarker + ArcFace 512 维）

FastAPI 微服务（默认 8085），负责诊断流水线中的**本地视觉部分**：

- MediaPipe Tasks `FaceLandmarker`：478 个关键点、人脸框、人脸占比、拉普拉斯清晰度、yaw/pitch 姿态，做质量门控
- 几何测量：口裂比、面下 1/3 比例、面宽高比、鼻唇角（3D）、面凸角（3D）、下巴深度比等
- 人脸对齐 + ArcFace（w600k_r50.onnx）：输出 512 维 L2 归一化特征向量；模型缺失时回退 EfficientNet-B3（1536 维，仅兜底）

图片只在本地本进程处理，不会被发送给任何外部 API。

## 模型文件（放在 `models/` 目录）

### 1. face_landmarker.task（必需）

```bash
curl -L -o models/face_landmarker.task \
  https://storage.googleapis.com/mediapipe-models/face_landmarker/face_landmarker/float16/latest/face_landmarker.task
```

### 2. arcface_w600k_r50.onnx（推荐，512 维）

来自 InsightFace buffalo_l 包：

```bash
curl -L -o buffalo_l.zip https://github.com/deepinsight/insightface/releases/download/v0.7/buffalo_l.zip
unzip -j buffalo_l.zip buffalo_l/w600k_r50.onnx -d models/
mv models/w600k_r50.onnx models/arcface_w600k_r50.onnx
```

### 3. efficientnet_b3.onnx（可选兜底）

仅在 ArcFace 缺失时使用，1536 维，可用 `export_model.py` 导出。新旧向量维度不同：默认 Milvus 集合 `diagnosis_features_v2` 按 512 维创建，若回退到 1536 维需同步修改 `diagnosis.yaml` 中 `Milvus.Dimension: 1536` 并使用新集合。

## 接口

`POST /extract`（multipart `image` 文件）

返回：

```json
{
  "feature_vector": [/* 512 个 float 或空数组 */],
  "dimension": 512,
  "embedding_model": "arcface_w600k_r50",
  "face_detected": true,
  "measurements": { "mouth_aperture_ratio": 0.0, "...": 0.0 },
  "quality": { "usable": true, "reason": "", "yaw_deg": 0.0, "pitch_deg": 0.0, "blur_score": 120.0, "face_area_ratio": 0.1 },
  "landmark_count": 478,
  "elapsed_ms": 123
}
```

## 启动

```bash
pip install -r requirements.txt
uvicorn app.main:app --host 0.0.0.0 --port 8085 --reload
# 或 bash run.sh
```

依赖：mediapipe、opencv-python-headless、onnxruntime、numpy、pillow、fastapi、uvicorn。