# 启动特征提取服务（本地开发）
uvicorn app.main:app --host 0.0.0.0 --port 8085 --reload

# 说明：
# 1. 确认 models/ 目录下有 face_landmarker.task 与 arcface_w600k_r50.onnx（缺失 ArcFace 时回退 EfficientNet-B3）
# 2. 启动前确认依赖: pip install -r requirements.txt
# 3. 测试: curl -X POST http://localhost:8085/extract -F "image=@test.jpg"