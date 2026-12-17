"""
MediaPipe Face Landmarker 人脸检测、质量门控与面部几何测量
========================================================
优先使用 MediaPipe Tasks FaceLandmarker（478 landmarks + 姿态估计），
模型文件: models/face_landmarker.task（仓库已内置）。

输出：
  - face_detected: 是否检测到人脸
  - quality: {usable, reason, yaw_deg, pitch_deg, blur_score, face_area_ratio}
      usable=False 时给出具体原因（模糊 / 人脸过小 / 侧脸 / 俯仰过大）
  - measurements: 腺样体面容相关的客观几何测量值（比例、角度、相对深度）
  - align_points: 5 个关键点（供 ArcFace 人脸对齐使用）
  - bbox: [x1, y1, x2, y2] 像素坐标
"""

import math
import os

import numpy as np

BASE_DIR = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
MODEL_PATH = os.environ.get(
    "FACE_LANDMARKER_MODEL", os.path.join(BASE_DIR, "models", "face_landmarker.task")
)

# MediaPipe Face Mesh 规范 landmark 索引
LANDMARKS = {
    "forehead": 10,      # 发际中点（面高上界）
    "nasion": 168,       # 鼻根（两眼之间）
    "nose_tip": 1,       # 鼻尖
    "subnasale": 2,      # 鼻下点（鼻柱基底）
    "upper_lip": 0,      # 上唇中点
    "lower_lip": 17,     # 下唇中点
    "mouth_left": 61,    # 口裂左角
    "mouth_right": 291,  # 口裂右角
    "chin": 152,         # 颏下点（面下界）
    "cheek_left": 234,   # 左颧弓最外
    "cheek_right": 454,  # 右颧弓最外
}

# 质量门控阈值
MIN_FACE_AREA_RATIO = 0.03
MAX_ABS_YAW_DEG = 25.0
MAX_ABS_PITCH_DEG = 20.0
MIN_BLUR_SCORE = 30.0

_landmarker = None


def _xy(lm, idx, w, h):
    p = lm[idx]
    return p.x * w, p.y * h


def _dist(a, b):
    return math.hypot(a[0] - b[0], a[1] - b[1])


def _angle(p, a, b):
    """2D：以 p 为顶点，向量 p->a 与 p->b 的夹角（度）"""
    v1 = (a[0] - p[0], a[1] - p[1])
    v2 = (b[0] - p[0], b[1] - p[1])
    return _vec_angle(v1, v2)


def _angle3(p, a, b):
    """3D：以 p 为顶点，向量 p->a 与 p->b 的夹角（度）"""
    v1 = (a[0] - p[0], a[1] - p[1], a[2] - p[2])
    v2 = (b[0] - p[0], b[1] - p[1], b[2] - p[2])
    return _vec_angle(v1, v2)


def _vec_angle(v1, v2):
    dot = sum(x * y for x, y in zip(v1, v2))
    n1 = math.sqrt(sum(x * x for x in v1))
    n2 = math.sqrt(sum(x * x for x in v2))
    if n1 == 0 or n2 == 0:
        return 0.0
    cosv = max(-1.0, min(1.0, dot / (n1 * n2)))
    return math.degrees(math.acos(cosv))


def _get_landmarker():
    """创建 MediaPipe Tasks FaceLandmarker（惰性加载）"""
    global _landmarker
    if _landmarker is not None:
        return _landmarker

    if not os.path.exists(MODEL_PATH):
        raise FileNotFoundError(
            f"Face Landmarker 模型不存在: {MODEL_PATH}。"
            "请下载 face_landmarker.task 放入 feature_extractor/models/ 目录"
        )

    import mediapipe as mp
    from mediapipe.tasks import python as mp_python
    from mediapipe.tasks.python import vision

    base_options = mp_python.BaseOptions(model_asset_path=MODEL_PATH)
    options = vision.FaceLandmarkerOptions(
        base_options=base_options,
        running_mode=vision.RunningMode.IMAGE,
        num_faces=1,
        min_face_detection_confidence=0.5,
        min_face_presence_confidence=0.5,
        min_tracking_confidence=0.5,
        output_face_blendshapes=False,
        output_facial_transformation_matrixes=True,
    )
    _landmarker = vision.FaceLandmarker.create_from_options(options)
    print(f"[OK] FaceLandmarker 加载成功: {MODEL_PATH}", flush=True)
    return _landmarker


def warmup():
    """应用启动时预加载模型，避免首个请求超时。"""
    try:
        _get_landmarker()
        print("[warmup] FaceLandmarker 模型已就绪", flush=True)
        return True
    except Exception as e:
        print(f"[warn] FaceLandmarker 预热失败: {e}", flush=True)
        return False


def _blur_score(rgb_img):
    """清晰度评分（拉普拉斯方差，越大越清晰）"""
    gray = np.asarray(rgb_img.convert("L"), dtype=np.float32)
    if gray.shape[0] < 3 or gray.shape[1] < 3:
        return 0.0
    try:
        import cv2
        return float(cv2.Laplacian(gray, cv2.CV_64F).var())
    except Exception:
        lap = (
            -4.0 * gray[1:-1, 1:-1]
            + gray[:-2, 1:-1]
            + gray[2:, 1:-1]
            + gray[1:-1, :-2]
            + gray[1:-1, 2:]
        )
        return float(np.var(lap))


def _estimate_pose(lm, w, h):
    """用 OpenCV solvePnP 估计头部左右偏转(yaw)与俯仰(pitch)，单位度。
    依赖 cv2；不可用时返回 (0, 0) 表示不参与门控。"""
    try:
        import cv2
        model_points = np.array([
            (0.0, 0.0, 0.0),          # 鼻尖 1
            (0.0, 330.0, -65.0),      # 下巴 152
            (-225.0, -170.0, -135.0), # 画面左侧眼角 33
            (225.0, -170.0, -135.0),  # 画面右侧眼角 263
            (-150.0, 150.0, -125.0),  # 画面左侧嘴角 61
            (150.0, 150.0, -125.0),   # 画面右侧嘴角 291
        ], dtype=np.float64)
        idxs = [1, 152, 33, 263, 61, 291]
        image_points = np.array([[_xy(lm, i, w, h)[0], _xy(lm, i, w, h)[1]] for i in idxs], dtype=np.float64)
        focal = float(max(w, h))
        camera_matrix = np.array([[focal, 0, w / 2.0], [0, focal, h / 2.0], [0, 0, 1.0]], dtype=np.float64)
        dist = np.zeros((4, 1), dtype=np.float64)
        ok, rvec, _ = cv2.solvePnP(model_points, image_points, camera_matrix, dist, flags=cv2.SOLVEPNP_ITERATIVE)
        if not ok:
            return 0.0, 0.0
        R, _ = cv2.Rodrigues(rvec)
        sy = math.sqrt(R[0, 0] ** 2 + R[1, 0] ** 2)
        if sy > 1e-6:
            pitch = math.atan2(R[2, 1], R[2, 2])
            yaw = math.atan2(-R[2, 0], sy)
        else:
            pitch = math.atan2(-R[1, 2], R[1, 1])
            yaw = 0.0
        return round(math.degrees(yaw), 2), round(math.degrees(pitch), 2)
    except Exception:
        return 0.0, 0.0


def _assess_quality(blur_score, face_area_ratio, yaw_deg, pitch_deg):
    reasons = []
    if face_area_ratio < MIN_FACE_AREA_RATIO:
        reasons.append("人脸占比过小，请靠近镜头重拍")
    if blur_score < MIN_BLUR_SCORE:
        reasons.append("图片清晰度不足（模糊）")
    if abs(yaw_deg) > MAX_ABS_YAW_DEG:
        reasons.append(f"头部左右偏转过大({yaw_deg:.0f}°)，请正对镜头")
    if abs(pitch_deg) > MAX_ABS_PITCH_DEG:
        reasons.append(f"头部俯仰过大({pitch_deg:.0f}°)，请平视镜头")
    return {
        "usable": len(reasons) == 0,
        "reason": "；".join(reasons),
        "yaw_deg": round(float(yaw_deg), 2),
        "pitch_deg": round(float(pitch_deg), 2),
        "blur_score": round(float(blur_score), 2),
        "face_area_ratio": round(float(face_area_ratio), 4),
    }


def extract_measurements(image):
    """从 PIL.Image 计算人脸检测结果、质量评估与面部几何测量值。"""
    import mediapipe as mp

    rgb = image.convert("RGB")
    arr = np.asarray(rgb)
    h, w = arr.shape[:2]

    landmarker = _get_landmarker()
    mp_image = mp.Image(image_format=mp.ImageFormat.SRGB, data=arr)
    results = landmarker.detect(mp_image)

    if not results.face_landmarks:
        return {
            "face_detected": False,
            "measurements": {},
            "quality": {
                "usable": False,
                "reason": "未检测到人脸",
                "yaw_deg": 0.0,
                "pitch_deg": 0.0,
                "blur_score": 0.0,
                "face_area_ratio": 0.0,
            },
            "landmark_count": 0,
            "align_points": None,
            "bbox": None,
        }

    lm = results.face_landmarks[0]
    n = len(lm)
    pts = {k: _xy(lm, idx, w, h) for k, idx in LANDMARKS.items()}
    pts3 = {k: (lm[idx].x * w, lm[idx].y * h, lm[idx].z * w) for k, idx in LANDMARKS.items()}

    mouth_w = _dist(pts["mouth_left"], pts["mouth_right"])
    mouth_gap = _dist(pts["upper_lip"], pts["lower_lip"])
    face_h = _dist(pts["forehead"], pts["chin"])
    lower_face = _dist(pts["subnasale"], pts["chin"])
    face_w = _dist(pts["cheek_left"], pts["cheek_right"])

    # 3D 相对深度：颏部相对鼻下点的前后位置 / 面宽（正值为下巴相对后缩）
    norm_face_w = abs(lm[454].x - lm[234].x)
    chin_depth_ratio = 0.0
    if norm_face_w > 1e-6:
        chin_depth_ratio = (lm[152].z - lm[2].z) / norm_face_w

    # 人脸框与人脸占比
    xs = [p.x * w for p in lm]
    ys = [p.y * h for p in lm]
    bbox = [min(xs), min(ys), max(xs), max(ys)]
    face_area_ratio = (bbox[2] - bbox[0]) * (bbox[3] - bbox[1]) / float(w * h)

    yaw_deg, pitch_deg = _estimate_pose(lm, w, h)
    blur_score = _blur_score(rgb)
    quality = _assess_quality(blur_score, face_area_ratio, yaw_deg, pitch_deg)

    measurements = {
        # 现有 5 项（保留 key 名以兼容评分规则），鼻唇角/面凸角升级为 3D 向量夹角
        "mouth_aperture_ratio": round(mouth_gap / mouth_w, 4) if mouth_w > 0 else 0.0,
        "lower_face_ratio": round(lower_face / face_h, 4) if face_h > 0 else 0.0,
        "face_width_height_ratio": round(face_w / face_h, 4) if face_h > 0 else 0.0,
        "nasolabial_angle_deg": round(_angle3(pts3["subnasale"], pts3["nose_tip"], pts3["upper_lip"]), 2),
        "facial_convexity_angle_deg": round(_angle3(pts3["subnasale"], pts3["nasion"], pts3["chin"]), 2),
        # 新增：颏部相对深度代理（辅助描述）
        "chin_depth_ratio": round(float(chin_depth_ratio), 4),
        # 质量/姿态信息（写入测量字段供报告说明）
        "face_area_ratio": round(float(face_area_ratio), 4),
        "yaw_deg": round(float(yaw_deg), 2),
        "pitch_deg": round(float(pitch_deg), 2),
    }

    # ArcFace 对齐所需 5 点：双眼中心、鼻尖、左右嘴角
    left_eye = (
        (_xy(lm, 33, w, h)[0] + _xy(lm, 133, w, h)[0]) / 2.0,
        (_xy(lm, 33, w, h)[1] + _xy(lm, 133, w, h)[1]) / 2.0,
    )
    right_eye = (
        (_xy(lm, 362, w, h)[0] + _xy(lm, 263, w, h)[0]) / 2.0,
        (_xy(lm, 362, w, h)[1] + _xy(lm, 263, w, h)[1]) / 2.0,
    )
    align_points = [
        [left_eye[0], left_eye[1]],
        [right_eye[0], right_eye[1]],
        [pts["nose_tip"][0], pts["nose_tip"][1]],
        [pts["mouth_left"][0], pts["mouth_left"][1]],
        [pts["mouth_right"][0], pts["mouth_right"][1]],
    ]

    return {
        "face_detected": True,
        "measurements": measurements,
        "quality": quality,
        "landmark_count": n,
        "align_points": align_points,
        "bbox": [round(v, 2) for v in bbox],
    }