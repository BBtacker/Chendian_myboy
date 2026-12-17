FROM python:3.11-slim

WORKDIR /app

# 安装依赖
COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt -i https://pypi.tuna.tsinghua.edu.cn/simple

# 复制代码
COPY app/ ./app/
COPY config.env ./

# 模型文件（通过卷挂载到 /app/models）
# 需要: models/face_landmarker.task 与 models/arcface_w600k_r50.onnx
# （compile 自 python:3.11-slim 需要 opencv 依赖 libglib2.0-0，opencv-python-headless 已尽量自包含）

EXPOSE 8085

CMD ["uvicorn", "app.main:app", "--host", "0.0.0.0", "--port", "8085"]
