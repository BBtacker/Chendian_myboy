"""
BCDD MoECLIP 涂层缺陷检测推理服务
==================================
真实加载预训练模型，不做任何假 CNN 占位：
  1. CLIP ViT-L/14-336 基础权重 (moeclip/model/ViT-L-14-336px.pt)
  2. MoE-LoRA 适配器权重 (moe_black.pth / moe_yellow.pth，对应黑色/黄色涂层模式)

流程：图片 -> MoECLIP 前向 -> 文本引导的零样本异常打分 -> 像素级异常热力图
      -> 阈值分割 -> 在原始图上叠加红色缺陷区域 -> 返回 ok/ng + 置信度 + 缺陷面积。

推理逻辑完全对齐官方 MoECLIP (CVPR 2026, github.com/CoCoRessa/MoECLIP)：
  - 文本侧：正常/异常两组模板提示，经 text_adapter 编码后归一化、组内平均，得到 [768, 2]
  - 图像侧：det_token(图像级) 与"异常"文本余弦相似度 -> 高可靠 ok/ng 判定
            seg_tokens(patch级) 与"正常/异常"文本余弦差 -> 相对异常热力图，仅 ng 时叠加红色区域
  - 判定：result 由图像级分数(阈值缺省 0.5)决定；红色标注区域由 patch 级相对热力图(阈值 REL_THRESHOLD)决定
"""

import os
import sys
import math
import re
import platform

import numpy as np
import torch
import torch.nn.functional as F
from PIL import Image
from torchvision import transforms
from flask import Flask, request, jsonify

# 让 moeclip 包可被导入
BASE_DIR = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, BASE_DIR)

from moeclip.model.clip import create_model
from moeclip.model.moe_adapter import MoECLIP
from moeclip.model.tokenizer import tokenize

app = Flask(__name__)

# ============================================================
# WSL ↔ Windows 路径自动转换
# Go 后端在 WSL 中运行，保存文件用 /mnt/c/... 路径；
# 若本服务由 Windows Python 运行，需转换为 C:\... 才能访问文件。
# 返回结果路径时反向转换，确保 Go 后端也能找到文件。
# ============================================================
_IS_WINDOWS = platform.system() == 'Windows'

def _to_local_path(path):
    """WSL 路径 → Windows 路径（仅在 Windows Python 下生效）。"""
    if _IS_WINDOWS and path:
        m = re.match(r'^/mnt/([a-zA-Z])/(.*)', path)
        if m:
            drive = m.group(1).upper()
            rest = m.group(2).replace('/', '\\')
            return f'{drive}:\\{rest}'
    return path

def _to_wsl_path(path):
    """Windows 路径 → WSL 路径（仅在 Windows Python 下生效）。"""
    if _IS_WINDOWS and path:
        m = re.match(r'^([A-Za-z]):[\\/](.*)', path)
        if m:
            drive = m.group(1).lower()
            rest = m.group(2).replace('\\', '/')
            return f'/mnt/{drive}/{rest}'
    return path

# ============================================================
# 配置
# ============================================================
DEVICE = torch.device("cuda" if torch.cuda.is_available() else "cpu")
IMG_SIZE = int(os.environ.get("IMG_SIZE", "336"))          # 336 对齐 ViT-L-14-336 原生分辨率
REAL_NAME = os.environ.get("REAL_NAME", "carbide blade")   # 文本提示中的类别名
THRESHOLD = float(os.environ.get("DEFECT_THRESHOLD", "0.5"))  # ok/ng 判定阈值（作用于图像级分数）
REL_THRESHOLD = float(os.environ.get("DEFECT_REL_THRESHOLD", "0.6"))  # 相对热力图阈值（适配器路径缺陷图上画红区域）
PATCH_Z_THRESHOLD = float(os.environ.get("DEFECT_PATCH_Z", "2.0"))  # general 路径 z-score 阈值（统计显著离群区域）
WIN_Z_THRESHOLD = float(os.environ.get("DEFECT_WIN_Z", "1.5"))  # 窗口级语义图 z-score 阈值（B/16 门控/保底定位）

PROJECT_ROOT = os.path.abspath(os.path.join(BASE_DIR, "..", ".."))
MODEL_PATHS = {
    "black": os.environ.get("BLACK_MODEL", os.path.join(PROJECT_ROOT, "moe_black.pth")),
    "yellow": os.environ.get("YELLOW_MODEL", os.path.join(PROJECT_ROOT, "moe_yellow.pth")),
    # general 模式：官方 MoECLIP 适配器权重（辅助数据集训练）。文件不存在时
    # 自动降级为「基础 CLIP 零样本」方案，无需任何训练即可检测任意物体。
    "general": os.environ.get("GENERAL_MODEL", os.path.join(PROJECT_ROOT, "moe_general.pth")),
}

# MoE-LoRA 超参（必须与训练时一致）
# 注意 relu=False：官方 SimpleProj 在 relu=True 时 fc 是 Sequential(fc.0.weight)，
# 而保存的权重键为 seg_proj.*.fc.weight，说明训练时 seg_proj 用 plain Linear（relu=False）。
MOE_ARGS = dict(
    use_paa=True,
    seg_proj_sharing_strategy="shared",
    image_adapt_weight=0.1,
    levels=[6, 12, 18, 24],
    moe_r=8,
    moe_lora_alpha=16,
    moe_num_experts=4,
    moe_top_k=2,
    use_fofs=True,
    moe_layers=[5, 11, 17, 23],
    relu=False,
)

# 文本提示模板（官方 constants.py）
PROMPT_NORMAL = ["{}", "a {}", "the {}"]
PROMPT_ABNORMAL = [
    "a damaged {}",
    "a broken {}",
    "a {} with flaw",
    "a {} with defect",
    "a {} with damage",
]
PROMPT_TEMPLATES = ["{}.", "a photo of {}."]

# ============================================================
# 细粒度缺陷类型（VisA 风格零样本分类，方案 A：不预训练）
# ------------------------------------------------------------
# NG 判定成立后，裁剪热力图定位的异常区域，用「未过 MoE 适配器的
# 基础 CLIP 分支」对 crop 做零样本类型归类（余弦相似度 argmax），
# 低置信度回退 coating_defect。类型键与 Go 端 model.DefectType
# 枚举、前端 defectMeta 映射对齐。
# ============================================================
TYPE_PROMPTS = {
    "scratch": [
        "a scratch line on the {} coating",
        "a thin scratch on the {} surface",
        "a long straight scratch mark on the {}",
        "the {} coating with a scratch",
    ],
    "peeling": [
        "coating peeling off the {}",
        "a {} with peeling coating",
        "flaked off coating on the {}",
        "the {} coating damaged with peeling",
    ],
    "bubble": [
        "a bubble blister on the {} coating",
        "a round bubble under the {} coating",
        "the {} coating with a raised bubble",
    ],
    "crack": [
        "a crack on the {} coating",
        "a {} with cracked coating",
        "a branching crack line on the {} surface",
    ],
    "stain": [
        "a stain spot on the {} coating",
        "contamination residue on the {} surface",
        "a dirty smudge on the {}",
        "an oil stain on the {} coating",
    ],
    "uneven": [
        "uneven coating on the {}",
        "a {} with patchy uneven coating texture",
        "inconsistent coating color on the {}",
    ],
    "yellow": [
        "yellowed discoloration on the {} coating",
        "a {} with yellowish coating",
        "the {} coating turned yellow",
    ],
}

# 类型键 → 中文名（用于 description 文案）
TYPE_NAMES_ZH = {
    "scratch": "划痕",
    "peeling": "涂层剥落",
    "bubble": "气泡",
    "crack": "裂纹",
    "stain": "污渍",
    "uneven": "涂层不均",
    "yellow": "发黄",
    "coating_defect": "涂层缺陷",
    "other": "其他异常",
}

# general 模式支持的 8 类物体（MVTec AD 混合权重 moe_general.pth 的训练类别）。
# category: object=物体 / metal=金属件 / texture=纹理；zh 为中文名，
# 用户输入中文别名时自动解析成英文 object 名再构造文本引导。
GENERAL_OBJECTS = {
    "bottle":    {"zh": "瓶子",     "category": "object"},
    "cable":     {"zh": "电缆",     "category": "object"},
    "capsule":   {"zh": "胶囊",     "category": "object"},
    "hazelnut":  {"zh": "榛子",     "category": "object"},
    "metal_nut": {"zh": "金属螺母", "category": "metal"},
    "screw":     {"zh": "螺丝",     "category": "metal"},
    "carpet":    {"zh": "地毯",     "category": "texture"},
    "wood":      {"zh": "木料",     "category": "texture"},
}

# general 模式（任意物体）类型中文名：去掉涂层工艺色彩
GENERAL_TYPE_NAMES_ZH = {
    "scratch": "划痕",
    "peeling": "材料剥落",
    "bubble": "气泡",
    "crack": "裂纹",
    "stain": "污渍",
    "uneven": "表面不均",
    "yellow": "变色",
    "other": "其他异常",
}

# ============================================================
# general 模式（VisA 类任意物体）：基础 CLIP 零样本，无需训练
# ------------------------------------------------------------
# 官方 MoECLIP 未发布训练好的通用适配器权重，本模式使用「未过适配器的
# 基础 CLIP」完成 ok/ng 判定、异常定位与类型归类：
#   - 图像级：全局图像特征与 正常/异常 两组通用 prompt 文本特征余弦差
#   - 像素级：patch token 经 ln_post+proj 投影到文本空间后做同样差值
#     （CLIP Surgery 标准做法），相对归一化后阈值分割
# 若未来放入官方权重 (moe_general.pth)，将自动切换为适配器模式。
# ============================================================
GENERAL_PROMPT_NORMAL = [
    "a flawless {}",
    "a perfect {}",
    "a normal {}",
    "an intact {} without any defect",
    "a well-manufactured {}",
]
GENERAL_PROMPT_ABNORMAL = [
    "a damaged {}",
    "a defective {}",
    "a broken {}",
    "a {} with a defect",
    "a {} with a flaw",
    "a {} with damage",
    "a {} with a scratch",
    "a {} with contamination",
]

# patch 级局部短语词表（无物体名）：patch 只是 14×14 局部纹理，
# 用整图句子（含物体名）给 patch 打分会让"背景非该物体区域"大面积误报；
# 局部无主语短语让 patch 与缺陷本体直接比对，显著提升划痕等细线缺陷对准度；
# OK 组含常见元件词（芯片/接插件等"正常但视觉稀有"的物体），
# 用于抑制元件区在文本热力图上的误报（实测误报面积降 75%，recall 持平）
PATCH_LOCAL_OK = [
    "a clean smooth surface",
    "a normal uniform texture",
    "an intact surface",
    "a flawless texture",
    "a chip",
    "an electronic component",
    "a connector",
    "a screw",
]
PATCH_LOCAL_NG = [
    "a scratch", "a crack", "damage", "a defect", "a flaw",
    "contamination", "a stain", "a broken piece", "a hole", "dirt",
]

# 窗口级语义打分 prompt（ViT-B/16 快速滑窗用）：一个 patch 装不下细线缺陷，
# 但 0.35×0.35 的大窗口能完整包含划痕段，窗口 pooled 特征对"这扇窗里有没有缺陷"
# 的判别力远强于单 patch（实测划痕窗口 0.76 vs 正常 0.52，L/14 单 patch 无差异）
WIN_PROMPT_NORMAL = [
    "a photo of a normal intact {}.",
    "a photo of a flawless {} without any defect.",
    "a photo of a perfect {}.",
]
WIN_PROMPT_ABNORMAL = [
    "a photo of a damaged {}.",
    "a photo of a defective {} with a visible flaw.",
    "a photo of a broken {} with a scratch or crack.",
]

# 通用物体缺陷类型 prompt（物体无关措辞，类型键与刀片模式对齐）
TYPE_PROMPTS_GENERAL = {
    "scratch": [
        "a {} with a scratch line",
        "a scratched {}",
        "a {} surface with a thin scratch mark",
    ],
    "peeling": [
        "a {} with peeling flaking material",
        "a {} with surface material coming off",
        "a {} with missing chipped material",
    ],
    "bubble": [
        "a {} with bubbles or blistering",
        "a {} with a raised bubble bump",
    ],
    "crack": [
        "a {} with a crack",
        "a cracked {}",
        "a {} surface with a branching crack line",
    ],
    "stain": [
        "a {} with stains or spots",
        "a dirty contaminated {}",
        "a {} with residue smudge marks",
    ],
    "uneven": [
        "a {} with uneven surface texture",
        "a {} with inconsistent patchy appearance",
    ],
    "yellow": [
        "a {} with yellowing discoloration",
        "a {} with discolored tint",
    ],
}

# 类型置信度阈值（softmax T=100 后 top1 概率），低于该值回退 coating_defect
TYPE_CONF_THRESHOLD = float(os.environ.get("DEFECT_TYPE_THRESHOLD", "0.35"))
# 异常区域裁剪边距比例（相对外接框尺寸），保留上下文帮助 CLIP 判断
TYPE_CROP_MARGIN = float(os.environ.get("DEFECT_TYPE_CROP_MARGIN", "0.25"))

# 图片预处理（CLIP 标准均值/方差）
transform = transforms.Compose([
    transforms.Resize((IMG_SIZE, IMG_SIZE), Image.BICUBIC),
    transforms.ToTensor(),
    transforms.Normalize(
        mean=(0.48145466, 0.4578275, 0.40821073),
        std=(0.26862954, 0.26130258, 0.27577711),
    ),
])

# 全局模型缓存
_clip_model = None
_models = {}          # mode -> MoECLIP 模型（含对应权重）
_text_features = {}   # mode -> 文本特征 [768, 2]


# ============================================================
# 模型加载
# ============================================================
def get_clip_model():
    """加载 CLIP ViT-L/14-336 基础模型（只加载一次）"""
    global _clip_model
    if _clip_model is None:
        print(f"[INFO] 加载 CLIP ViT-L-14-336 基础权重 ...")
        _clip_model = create_model(
            "ViT-L-14-336",
            img_size=IMG_SIZE,
            pretrained="openai",   # 读取 moeclip/model/ViT-L-14-336px.pt
            precision="fp32",
            device=DEVICE,
            jit=False,
        )
        _clip_model.eval()
        print(f"[INFO] CLIP 基础模型加载完成，设备: {DEVICE}")
    return _clip_model


def load_model(mode):
    """按模式加载 MoECLIP 模型 + 对应适配器权重"""
    if mode in _models:
        return _models[mode]

    if mode not in MODEL_PATHS:
        raise ValueError(f"未知的检测模式: {mode}，可选: {list(MODEL_PATHS.keys())}")

    ckpt_path = MODEL_PATHS[mode]
    if not os.path.isfile(ckpt_path):
        raise FileNotFoundError(f"模型权重不存在: {ckpt_path}")

    clip = get_clip_model()
    model = MoECLIP(clip, **MOE_ARGS)

    print(f"[INFO] 加载 MoE 适配器权重: {os.path.basename(ckpt_path)} ...")
    ckpt = torch.load(ckpt_path, map_location="cpu", weights_only=False)
    state_dict = {f"image_adapter.{k}": v for k, v in ckpt["image_adapter"].items()}
    state_dict.update({f"text_adapter.{k}": v for k, v in ckpt["text_adapter"].items()})
    missing, unexpected = model.load_state_dict(state_dict, strict=False)
    if unexpected:
        print(f"[WARN] 未匹配的权重键: {unexpected[:10]} ...")
    if missing:
        # 缺失的应是 CLIP 主干权重（本就在 clip_model 里），非适配器
        print(f"[WARN] 缺失键 {len(missing)} 个（应为 CLIP 主干，可忽略）")
    model.to(DEVICE).eval()
    _models[mode] = model
    print(f"[INFO] 模型 {mode} 加载完成")
    return model


# ============================================================
# 文本嵌入（官方 get_adapted_single_class_text_embedding）
# ============================================================
@torch.no_grad()
def get_text_features(model, mode, real_name=None):
    """构造 [768, 2] 文本特征，列0=正常，列1=异常（按 mode+物体名 缓存）"""
    real_name = real_name or REAL_NAME
    cache_key = f"{mode}:{real_name}"
    if cache_key in _text_features:
        return _text_features[cache_key]

    prompt_state = [PROMPT_NORMAL, PROMPT_ABNORMAL]
    text_features = []
    for state in prompt_state:
        prompted_state = [s.format(real_name) for s in state]
        sentences = []
        for s in prompted_state:
            for t in PROMPT_TEMPLATES:
                sentences.append(t.format(s))
        tokens = tokenize(sentences).to(DEVICE)
        embeddings = model.encode_text(tokens)          # [N, 768]（经 text_adapter）
        embeddings = embeddings / embeddings.norm(dim=-1, keepdim=True)
        class_emb = embeddings.mean(dim=0)
        class_emb = class_emb / class_emb.norm()
        text_features.append(class_emb)
    text_features = torch.stack(text_features, dim=1)   # [768, 2]
    _text_features[cache_key] = text_features
    return text_features


# ============================================================
# 细粒度缺陷类型分类（基础 CLIP 分支零样本，无需训练）
# ============================================================
_type_text_features = {}    # (domain, name) -> [T, 768]，类型顺序与 prompt 字典键序一致


@torch.no_grad()
def get_type_text_features(clip_model, prompts_dict, name):
    """构造各缺陷类型的文本特征（基础 CLIP，未过 text_adapter），按 (domain, name) 缓存。

    每个类型的多条模板 x PROMPT_TEMPLATES 组成句子组，组内平均后归一化。
    """
    key = (id(prompts_dict), name)
    if key in _type_text_features:
        return _type_text_features[key]

    sentences = []
    group_sizes = []
    for prompts in prompts_dict.values():
        group_sizes.append(len(prompts) * len(PROMPT_TEMPLATES))
        for p in prompts:
            s = p.format(name)
            for t in PROMPT_TEMPLATES:
                sentences.append(t.format(s))

    tokens = tokenize(sentences).to(DEVICE)
    feats = clip_model.encode_text(tokens, normalize=True)   # [N, 768]

    groups = []
    idx = 0
    for n in group_sizes:
        groups.append(feats[idx: idx + n].mean(dim=0))
        idx += n
    tf = torch.stack(groups)                                 # [T, 768]
    tf = tf / tf.norm(dim=-1, keepdim=True)
    _type_text_features[key] = tf
    return tf


def crop_defect_region(img, mask, margin=TYPE_CROP_MARGIN):
    """按热力图 mask 的外接框裁剪异常区域（含 margin 边距），返回 PIL 图。

    mask 为 [IMG_SIZE, IMG_SIZE] bool 张量；无有效区域或区域过小时返回 None。
    """
    m = mask.float().cpu().numpy()
    ys, xs = np.nonzero(m)
    if ys.size == 0:
        return None

    hm_h, hm_w = m.shape                                     # 热力图尺寸（336, 336）
    iw, ih = img.size                                        # 原图尺寸
    x0, x1 = xs.min() / hm_w, (xs.max() + 1) / hm_w
    y0, y1 = ys.min() / hm_h, (ys.max() + 1) / hm_h

    mx, my = (x1 - x0) * margin, (y1 - y0) * margin
    left = max(0, int((x0 - mx) * iw))
    right = min(iw, int(math.ceil((x1 + mx) * iw)))
    top = max(0, int((y0 - my) * ih))
    bottom = min(ih, int(math.ceil((y1 + my) * ih)))

    if right - left < 8 or bottom - top < 8:                 # 裁剪区域过小，不可靠
        return None
    return img.crop((left, top, right, bottom))


@torch.no_grad()
def classify_defect_type(clip_model, img, mask, domain="blade", obj=None):
    """基础 CLIP 零样本分类异常区域的缺陷类型。

    domain="blade"：涂层措辞 prompt，低置信度回退 coating_defect；
    domain="general"：通用物体措辞 prompt（obj 为物体名），回退 other。
    返回 (type_key, confidence)。
    """
    general = domain == "general"
    fallback_key = "other" if general else "coating_defect"
    prompts_dict = TYPE_PROMPTS_GENERAL if general else TYPE_PROMPTS
    name = (obj or "object") if general else REAL_NAME
    fallback = (fallback_key, 0.0)
    try:
        crop = crop_defect_region(img, mask)
        if crop is None:
            return fallback

        tensor = transform(crop).unsqueeze(0).to(DEVICE)
        img_feat = clip_model.encode_image(tensor, [24])[0]  # [768] 全局图像特征（pooled+proj）
        img_feat = img_feat / img_feat.norm(dim=-1, keepdim=True)

        text_feats = get_type_text_features(clip_model, prompts_dict, name)  # [T, 768]
        sims = (img_feat @ text_feats.T)[0]                  # [T]
        probs = F.softmax(sims * 100.0, dim=0)               # 温度缩放后 softmax
        conf = float(probs.max().item())
        idx = int(sims.argmax().item())
        keys = list(prompts_dict.keys())
        key = keys[idx] if idx < len(keys) else fallback_key

        if conf < TYPE_CONF_THRESHOLD:
            print(f"[INFO] 缺陷类型置信度不足: {key} {conf:.3f} < {TYPE_CONF_THRESHOLD}，回退 {fallback_key}")
            return (fallback_key, conf)
        print(f"[INFO] 缺陷类型判定: {key} (置信度 {conf:.3f})")
        return (key, conf)
    except Exception as e:
        # 类型分类是增强能力，任何异常都不应影响主检测流程
        print(f"[WARN] 缺陷类型分类失败，回退 {fallback_key}: {e}")
        return fallback


# ============================================================
# 推理 + 热力图 + 红色区域标注
# ============================================================
@torch.no_grad()
def predict(mode, image_path, threshold=THRESHOLD, object_name=None):
    """单张图片推理入口：black/yellow 走 MoECLIP 适配器，general 走通用分支。"""
    if mode == "general":
        return predict_general(image_path, object_name, threshold)
    return _predict_adapter(mode, image_path, None, threshold)


@torch.no_grad()
def _predict_adapter(mode, image_path, real_name, threshold=THRESHOLD):
    """MoECLIP 适配器模式推理（black/yellow/general 共用管线，按 mode 分流文本引导与文案）。

    推理完全使用训练好的权重：
      - 图像级：det_token 与"异常"文本的余弦相似度 -> 高可靠度 ok/ng 判定
      - 像素级：seg_tokens 与"正常/异常"两组文本的余弦差 -> 缺陷区域定位
    红色缺陷区域仅在判定为 ng 时叠加，正常图不叠加。
    general=True 时为 MVTec 混合权重（8 类：bottle/cable/capsule/hazelnut/
    metal_nut/screw/carpet/wood），类型分类用通用措辞、文案用物体名。
    """
    general = mode == "general"
    obj = real_name if general else None
    model = load_model(mode)
    text_features = get_text_features(model, mode, real_name).to(DEVICE)  # [768, 2]

    img = Image.open(image_path).convert("RGB")
    tensor = transform(img).unsqueeze(0).to(DEVICE)

    seg_tokens, det_token, _, _ = model(tensor)
    # seg_tokens: list[12] 每个 [1, L, 768]（4层 x 3邻域，L2 归一化）
    # det_token:  [1, 768] 图像级特征（L2 归一化）

    # ---- 图像级异常分数（最可靠，用于 ok/ng 判定）----
    pred = det_token @ text_features                       # [1, 2]
    image_score = (pred[:, 1] + 1) / 2                     # 用"异常"列，映射到 [0,1]

    # ---- 像素级异常倾向（多尺度求和，用于红色区域定位）----
    diff_maps = []
    for f in seg_tokens:
        c_ok = f @ text_features[:, 0]                     # 与"正常"文本相似度
        c_ng = f @ text_features[:, 1]                     # 与"异常"文本相似度
        d = c_ng - c_ok                                    # [1, L] 越大越异常
        B, L = d.shape
        H = int(round(math.sqrt(L)))
        diff_maps.append(d.reshape(B, H, H))
    diff_map = torch.stack(diff_maps).mean(0)              # [1, H, H] 平均异常倾向

    hm = F.interpolate(
        diff_map.unsqueeze(1),
        size=(IMG_SIZE, IMG_SIZE),
        mode="bilinear",
        align_corners=True,
    )[0, 0]                                                # [H, W]

    # 相对归一化到 [0,1]（增强对比度，便于阈值分割画红）
    dmin, dmax = hm.min(), hm.max()
    hm_rel = (hm - dmin) / (dmax - dmin + 1e-6)

    # ---- 判定 ----
    confidence = float(min(max(image_score.item(), 0.0), 1.0))
    result = "ng" if confidence > threshold else "ok"

    # ---- 红色区域：仅当判定为缺陷时，标出相对异常最强区域 ----
    if result == "ng":
        mask = hm_rel > REL_THRESHOLD
    else:
        mask = torch.zeros_like(hm_rel, dtype=torch.bool)
    defect_area = float(mask.float().mean().item() * 100.0) if mask.numel() else 0.0

    # ---- 异常区归一化 bbox（供相似案例检索 /embed 裁剪复用，ok 图为 None）----
    mask_box = None
    if result == "ng" and mask.any().item():
        m = mask.float().cpu().numpy()
        ys, xs = np.nonzero(m)
        hm_h, hm_w = m.shape
        mask_box = [
            round(float(xs.min() / hm_w), 4), round(float(ys.min() / hm_h), 4),
            round(float((xs.max() + 1) / hm_w), 4), round(float((ys.max() + 1) / hm_h), 4),
        ]

    # ---- 细粒度缺陷类型：NG 时裁剪异常区域，基础 CLIP 零样本归类 ----
    defect_type = "normal"
    type_confidence = 0.0
    type_zh = ""
    if result == "ng":
        if general:
            defect_type, type_confidence = classify_defect_type(
                get_clip_model(), img, mask, domain="general", obj=obj)
            type_zh = GENERAL_TYPE_NAMES_ZH.get(defect_type, TYPE_NAMES_ZH.get(defect_type, defect_type))
        else:
            defect_type, type_confidence = classify_defect_type(get_clip_model(), img, mask)
            type_zh = TYPE_NAMES_ZH.get(defect_type, defect_type)

    # ---- 在原始图上叠加红色缺陷区域 ----
    result_image_path = draw_overlay(image_path, mask)

    if general:
        obj_label = obj if obj and obj != "object" else "检测对象"
        description = (
            f"{obj_label} 外观正常，未检测到异常" if result == "ok"
            else (
                f"检测到疑似缺陷（{type_zh}），置信度 {confidence * 100:.1f}%，缺陷面积约 {defect_area:.2f}%"
                if defect_type != "other"
                else f"检测到疑似缺陷，置信度 {confidence * 100:.1f}%，缺陷面积约 {defect_area:.2f}%"
            )
        )
    else:
        description = (
            "涂层完好，未检测到缺陷" if result == "ok"
            else (
                f"检测到涂层缺陷（{type_zh}），置信度 {confidence * 100:.1f}%，缺陷面积约 {defect_area:.2f}%"
                if defect_type != "coating_defect"
                else f"检测到涂层缺陷，置信度 {confidence * 100:.1f}%，缺陷面积约 {defect_area:.2f}%"
            )
        )

    return {
        "result": result,
        "defect_type": defect_type,
        "type_confidence": round(type_confidence, 4),
        "confidence": round(confidence, 4),
        "defect_area": round(defect_area, 2),
        "mask_box": mask_box,
        "description": description,
        "result_image": result_image_path,
    }


# ============================================================
# general 模式实现（VisA 类任意物体）
# ============================================================
@torch.no_grad()
def get_general_text_features(clip, obj):
    """通用物体 正常/异常 文本特征 [768, 2]（基础 CLIP，按物体名缓存）"""
    cache_key = f"general-base:{obj}"
    if cache_key in _text_features:
        return _text_features[cache_key]

    text_features = []
    for state in [GENERAL_PROMPT_NORMAL, GENERAL_PROMPT_ABNORMAL]:
        sentences = []
        for s in state:
            s = s.format(obj)
            for t in PROMPT_TEMPLATES:
                sentences.append(t.format(s))
        tokens = tokenize(sentences).to(DEVICE)
        embeddings = clip.encode_text(tokens)            # [N, 768]
        embeddings = embeddings / embeddings.norm(dim=-1, keepdim=True)
        class_emb = embeddings.mean(dim=0)
        class_emb = class_emb / class_emb.norm()
        text_features.append(class_emb)
    tf = torch.stack(text_features, dim=1)               # [768, 2]
    _text_features[cache_key] = tf
    return tf


@torch.no_grad()
def get_patch_text_features(clip):
    """patch 级局部短语特征 (ok[768,N_ok], ng[768,N_ng])，patch 与每组短语取 max 聚合"""
    cache_key = "patch-local"
    if cache_key in _text_features:
        return _text_features[cache_key]
    group_feats = []
    for group in (PATCH_LOCAL_OK, PATCH_LOCAL_NG):
        tokens = tokenize(group).to(DEVICE)
        e = clip.encode_text(tokens)
        e = e / e.norm(dim=-1, keepdim=True)
        group_feats.append(e.t().contiguous())           # [768, N]
    result = tuple(group_feats)
    _text_features[cache_key] = result
    return result


# ============================================================
# 窗口级增强（general 模式定位）：open_clip ViT-B/16 快速滑窗
# B/16 单窗 ~0.3s，约 20 窗 batch ~6s；L/14 patch 级定位细线缺陷
# 无差异（patch 语义被纹理主导），窗口级才能"看见"完整划痕段
# ============================================================
_b16_cache = {}


def get_b16_model():
    """加载 open_clip ViT-B/16。失败时返回 (None, None, None)，窗口增强自动停用。"""
    global _b16_cache
    if "model" in _b16_cache:
        m = _b16_cache
        return m["model"], m["preprocess"], m["tokenizer"]
    try:
        import open_clip
        # 国内网络直连 HuggingFace 常被重置，默认走镜像（可覆盖）
        os.environ.setdefault("HF_ENDPOINT", "https://hf-mirror.com")
        model, _, preprocess = open_clip.create_model_and_transforms(
            "ViT-B-16", pretrained="openai")
        model = model.eval().to(DEVICE)
        tok = open_clip.get_tokenizer("ViT-B-16")
        _b16_cache.update({"model": model, "preprocess": preprocess, "tokenizer": tok})
        print("[INFO] ViT-B/16 加载完成（窗口级增强可用）")
        return model, preprocess, tok
    except Exception as e:
        print(f"[WARN] ViT-B/16 加载失败，窗口级增强停用: {e}")
        _b16_cache.update({"model": None, "preprocess": None, "tokenizer": None})
        return None, None, None


@torch.no_grad()
def get_win_text_features(model, tok, obj):
    """窗口级 正常/异常 文本特征 [512, 2]（B/16 文本空间，按物体名缓存）"""
    cache_key = f"win-b16:{obj}"
    if cache_key in _text_features:
        return _text_features[cache_key]
    feats = []
    for group in (WIN_PROMPT_NORMAL, WIN_PROMPT_ABNORMAL):
        toks = tok([s.format(obj) for s in group]).to(DEVICE)
        e = model.encode_text(toks)
        e = e / e.norm(dim=-1, keepdim=True)
        m = e.mean(dim=0)
        feats.append(m / m.norm())
    tf = torch.stack(feats, dim=1)                       # [512, 2]
    _text_features[cache_key] = tf
    return tf


@torch.no_grad()
def _window_score_map(img, obj):
    """B/16 滑窗语义打分图（336 分辨率）。窗口 0.35×0.35、步长半窗。
    返回 None 表示 B/16 不可用（跳过窗口增强）。"""
    model, preprocess, tok = get_b16_model()
    if model is None:
        return None
    W, H = img.size
    ww, wh = max(int(W * 0.35), 1), max(int(H * 0.35), 1)
    sx, sy = max(ww // 2, 1), max(wh // 2, 1)
    xs = list(range(0, max(W - ww, 0) + 1, sx))
    ys = list(range(0, max(H - wh, 0) + 1, sy))
    if xs[-1] != W - ww:
        xs.append(W - ww)
    if ys[-1] != H - wh:
        ys.append(H - wh)
    crops = [preprocess(img.crop((cx, cy, cx + ww, cy + wh))) for cy in ys for cx in xs]
    feats = model.encode_image(torch.stack(crops).to(DEVICE))
    feats = feats / feats.norm(dim=-1, keepdim=True)
    tf_feat = get_win_text_features(model, tok, obj)
    scores = F.softmax((feats @ tf_feat) * 100.0, dim=1)[:, 1]   # [N]
    grid = scores.reshape(len(ys), len(xs))[None, None]
    return F.interpolate(grid, size=(IMG_SIZE, IMG_SIZE),
                         mode="bilinear", align_corners=True)[0, 0]


@torch.no_grad()
def _predict_base_clip(image_path, obj, threshold=THRESHOLD):
    """general 降级路径：纯基础 CLIP 零样本（无适配器，无需训练）。"""
    clip = get_clip_model()
    text_features = get_general_text_features(clip, obj).to(DEVICE)  # [768, 2]

    img = Image.open(image_path).convert("RGB")
    tensor = transform(img).unsqueeze(0).to(DEVICE)

    feats = clip.encode_image(tensor, [24])
    # feats[0]: pooled 全局特征 [1, 768]（已过 ln_post+proj，可与文本对齐）
    # feats[1]: 请求层的 patch tokens 列表，每个 [1, L, 1024]（未投影）
    img_feat = feats[0][0]
    img_feat = img_feat / img_feat.norm()

    # ---- 图像级异常分数：两类文本相似度做 softmax（温度100，CLIP 零样本标准做法）----
    # 基础 CLIP 的余弦相似度整体偏高且集中，(x+1)/2 映射会把正常图也打到 0.6+；
    # softmax 归一后 正常/异常 自动竞争校准，正常图 score 显著低于 0.5
    pred = img_feat @ text_features                      # [2]
    image_score = F.softmax(pred * 100.0, dim=0)[1]

    # ---- 像素级异常热力图（patch 级，零样本定位）----
    # 打分：局部无主语缺陷短语逐 patch max 聚合（整图句子会让背景全误报、
    #       且单 patch 感受野装不下细线缺陷）
    # 平滑：热力图 3×3 平均池化去单 patch 噪声
    # 分割：z-score 统计阈值（min-max 相对归一化会被噪声极值拉满导致全图泛红，
    #       z-score 只标注统计显著离群区域）
    t = feats[1][0][0]                                   # [L, 1024]
    G = int(round(math.sqrt(t.shape[0])))
    if G * G + 1 == t.shape[0]:
        t = t[1:]                                        # 去掉 cls token
    t = clip.visual.ln_post(t) @ clip.visual.proj        # [L, 768]
    t = t / t.norm(dim=-1, keepdim=True)
    ok_emb, ng_emb = get_patch_text_features(clip)
    c_ok = (t @ ok_emb.to(DEVICE)).max(dim=1).values     # [L]
    c_ng = (t @ ng_emb.to(DEVICE)).max(dim=1).values
    d = (c_ng - c_ok).reshape(1, 1, G, G)
    d = F.avg_pool2d(d, 3, stride=1, padding=1)          # 平滑去单 patch 噪声

    hm = F.interpolate(
        d,
        size=(IMG_SIZE, IMG_SIZE),
        mode="bilinear",
        align_corners=True,
    )[0, 0]
    hm_z = (hm - hm.mean()) / (hm.std() + 1e-6)          # 统计显著度图

    # ---- 判定 + 红色区域 + 类型分类（与适配器路径同规则）----
    confidence = float(min(max(image_score.item(), 0.0), 1.0))
    result = "ng" if confidence > threshold else "ok"
    if result == "ng":
        mask = hm_z > PATCH_Z_THRESHOLD
        # 窗口级增强：patch 显著点须落在 B/16 显著窗口内才保留（patch 感受野
        # 装不下细线缺陷，窗口级才能"看见"完整划痕段）；patch 标注为空或被
        # 全部抑制时退回窗口显著区，保证 NG 图始终有定位输出
        win = _window_score_map(img, obj)
        if win is not None:
            wz = (win - win.mean()) / (win.std() + 1e-6)
            win_ok = wz > WIN_Z_THRESHOLD
            win_ok = F.max_pool2d(win_ok.float()[None, None], 5, 1, 2)[0, 0] > 0  # 膨胀容错
            refined = mask & win_ok
            if refined.float().mean().item() >= 0.001:
                # patch 精标注落在显著窗口内且面积足够（≥0.1%）→ 用精标注
                mask = refined
            else:
                # patch 精标注为空/被抑制/面积过小 → 窗口显著区；仍过小则 top-10% 保底
                mask = wz > WIN_Z_THRESHOLD
                if mask.float().mean().item() < 0.002:
                    k = max(1, int(wz.numel() * 0.10))
                    flat = torch.zeros_like(wz.flatten(), dtype=torch.bool)
                    flat[wz.flatten().topk(k).indices] = True
                    mask = flat.reshape(wz.shape)
    else:
        mask = torch.zeros_like(hm_z, dtype=torch.bool)
    defect_area = float(mask.float().mean().item() * 100.0) if mask.numel() else 0.0

    # ---- 异常区归一化 bbox（供相似案例检索 /embed 裁剪复用，ok 图为 None）----
    mask_box = None
    if result == "ng" and mask.any().item():
        m = mask.float().cpu().numpy()
        ys, xs = np.nonzero(m)
        hm_h, hm_w = m.shape
        mask_box = [
            round(float(xs.min() / hm_w), 4), round(float(ys.min() / hm_h), 4),
            round(float((xs.max() + 1) / hm_w), 4), round(float((ys.max() + 1) / hm_h), 4),
        ]

    defect_type = "normal"
    type_confidence = 0.0
    type_zh = ""
    if result == "ng":
        defect_type, type_confidence = classify_defect_type(clip, img, mask, domain="general", obj=obj)
        type_zh = GENERAL_TYPE_NAMES_ZH.get(defect_type, TYPE_NAMES_ZH.get(defect_type, defect_type))

    result_image_path = draw_overlay(image_path, mask)

    description = (
        f"{obj} 外观正常，未检测到异常" if result == "ok"
        else (
            f"检测到疑似缺陷（{type_zh}），置信度 {confidence * 100:.1f}%，缺陷面积约 {defect_area:.2f}%"
            if defect_type != "other"
            else f"检测到疑似缺陷，置信度 {confidence * 100:.1f}%，缺陷面积约 {defect_area:.2f}%"
        )
    )

    return {
        "result": result,
        "defect_type": defect_type,
        "type_confidence": round(type_confidence, 4),
        "confidence": round(confidence, 4),
        "defect_area": round(defect_area, 2),
        "mask_box": mask_box,
        "description": description,
        "result_image": result_image_path,
    }


def predict_general(image_path, object_name, threshold=THRESHOLD):
    """general 模式入口：官方适配器权重存在则走 MoECLIP 管线，否则基础 CLIP 零样本。"""
    obj = (object_name or "object").strip().lower() or "object"
    # 中文别名解析：「瓶子」→ bottle、「金属螺母」→ metal_nut 等
    for key, meta in GENERAL_OBJECTS.items():
        if obj == meta["zh"] or obj in meta["zh"]:
            obj = key
            break
    if os.path.isfile(MODEL_PATHS["general"]):
        # 适配器权重可用：与刀片模式相同的 MoECLIP 推理管线，但文本引导按物体名构造
        return _predict_adapter("general", image_path, obj, threshold)
    return _predict_base_clip(image_path, obj, threshold)


def draw_overlay(image_path, mask, blend=0.5):
    """将 mask 中的缺陷区域以红色叠加到原始图片，保存为 <stem>_moe_result.png"""
    img = Image.open(image_path).convert("RGB")
    W, H = img.size

    # mask 缩放到原图尺寸
    mask_np = mask.float().cpu().numpy()                   # [IMG_SIZE, IMG_SIZE]
    mask_img = Image.fromarray((mask_np * 255).astype(np.uint8)).resize(
        (W, H), Image.NEAREST
    )
    mask_res = np.asarray(mask_img) > 127

    arr = np.asarray(img).astype(np.float32)
    red = np.zeros_like(arr)
    red[..., 0] = 255.0
    out = arr.copy()
    out[mask_res] = arr[mask_res] * (1 - blend) + red[mask_res] * blend
    out = np.clip(out, 0, 255).astype(np.uint8)

    stem = os.path.splitext(image_path)[0]
    out_path = f"{stem}_moe_result.png"
    Image.fromarray(out).save(out_path)
    return out_path


# ============================================================
# 相似案例检索：图像向量化（供 Go 后端写入/检索 Milvus）
# 向量统一用基础 CLIP（未过适配器）L/14 → 768 维，三模式同空间；
# bbox 为 predict 返回的归一化 mask_box，NG 图裁异常区，否则全图。
# ============================================================
def crop_by_bbox(img, bbox, margin=TYPE_CROP_MARGIN):
    """按归一化 bbox [x0, y0, x1, y1] 裁剪（margin 数学与 crop_defect_region 一致）。

    bbox 无效（缺失/越界/过小）返回 None，调用方回退全图。
    """
    try:
        if not bbox or len(bbox) != 4:
            return None
        x0, y0, x1, y1 = (float(v) for v in bbox)
        if not (0.0 <= x0 < x1 <= 1.0 and 0.0 <= y0 < y1 <= 1.0):
            return None
    except (TypeError, ValueError):
        return None

    iw, ih = img.size
    mx, my = (x1 - x0) * margin, (y1 - y0) * margin
    left = max(0, int((x0 - mx) * iw))
    right = min(iw, int(math.ceil((x1 + mx) * iw)))
    top = max(0, int((y0 - my) * ih))
    bottom = min(ih, int(math.ceil((y1 + my) * ih)))

    if right - left < 8 or bottom - top < 8:                 # 裁剪区域过小，不可靠
        return None
    return img.crop((left, top, right, bottom))


@torch.no_grad()
def embed_image_vector(image_path, bbox=None):
    """将图片编码为 768 维 L2 归一化向量，返回 (embedding_list, region)。

    region="crop"：异常区裁剪编码（NG 图且 bbox 有效）；
    region="global"：全图编码（ok 图 / bbox 无效回退）。
    """
    clip = get_clip_model()
    img = Image.open(image_path).convert("RGB")
    crop = crop_by_bbox(img, bbox)
    if crop is not None:
        region = "crop"
        tensor = transform(crop).unsqueeze(0).to(DEVICE)
    else:
        region = "global"
        tensor = transform(img).unsqueeze(0).to(DEVICE)

    feat = clip.encode_image(tensor, [24])[0][0]             # [768] pooled+proj（[1,768] 取第一行）
    feat = feat / feat.norm(dim=-1, keepdim=True)
    emb = [round(float(v), 6) for v in feat.cpu().tolist()]
    return emb, region


@app.route("/embed", methods=["POST"])
def embed_route():
    """图像向量化。请求 JSON: {"image_path": "...", "bbox": [x0,y0,x1,y1] 可选}"""
    data = request.get_json(silent=True) or {}
    image_path = _to_local_path(data.get("image_path"))
    bbox = data.get("bbox")

    if not image_path:
        return jsonify({"error": "缺少 image_path 参数"}), 400
    if not os.path.isfile(image_path):
        return jsonify({"error": f"图片不存在: {image_path}"}), 404

    try:
        emb, region = embed_image_vector(image_path, bbox)
        return jsonify({"embedding": emb, "region": region, "dim": len(emb)})
    except Exception as e:
        print(f"[ERROR] /embed 向量化失败: {e}")
        return jsonify({"error": str(e)}), 500


@torch.no_grad()
def embed_text_vector(text):
    """将文本编码为 768 维 L2 归一化向量（CLIP 文本编码器，与图像同空间）。

    供 Agent 知识库（kb_chunks）文本向量化：文档分块与查询走同一编码器，
    余弦相似度语义检索。超过 77 token 的长文本由 tokenizer 截断。
    """
    clip = get_clip_model()
    tokens = tokenize([text], truncate=True).to(DEVICE)
    feat = clip.encode_text(tokens)[0]                       # [768] pooled+proj
    feat = feat / feat.norm(dim=-1, keepdim=True)
    return [round(float(v), 6) for v in feat.cpu().tolist()]


@app.route("/embed_text", methods=["POST"])
def embed_text_route():
    """文本向量化（知识库 RAG 用）。请求 JSON: {"text": "..."}"""
    data = request.get_json(silent=True) or {}
    text = str(data.get("text") or "").strip()

    if not text:
        return jsonify({"error": "缺少 text 参数"}), 400

    try:
        emb = embed_text_vector(text)
        return jsonify({"embedding": emb, "dim": len(emb)})
    except Exception as e:
        print(f"[ERROR] /embed_text 向量化失败: {e}")
        return jsonify({"error": str(e)}), 500


# ============================================================
# API 路由
# ============================================================
@app.route("/health", methods=["GET"])
def health():
    return jsonify({
        "status": "ok",
        "device": str(DEVICE),
        "models": {m: m in _models for m in MODEL_PATHS},
    })


@app.route("/predict", methods=["POST"])
def predict_route():
    """单张图片检测。请求 JSON: {"image_path": "...", "mode": "black"|"yellow"|"general",
    "object": "pcb"}（object 仅 general 模式使用，为待检物体英文名）"""
    data = request.get_json(silent=True) or {}
    image_path = _to_local_path(data.get("image_path"))
    mode = str(data.get("mode", "black")).lower()
    object_name = data.get("object")

    if not image_path:
        return jsonify({"error": "缺少 image_path 参数"}), 400
    if not os.path.isfile(image_path):
        return jsonify({"error": f"图片不存在: {image_path}"}), 404

    try:
        result = predict(mode, image_path, object_name=object_name)
        # 返回结果路径转回 WSL 格式，确保 Go 后端能找到文件
        if result.get("result_image"):
            result["result_image"] = _to_wsl_path(result["result_image"])
        return jsonify(result)
    except Exception as e:
        import traceback
        traceback.print_exc()
        return jsonify({"error": f"推理失败: {str(e)}"}), 500


@app.route("/batch_predict", methods=["POST"])
def batch_predict_route():
    """批量检测。请求 JSON: {"image_paths": [...], "mode": "black"|"yellow"|"general", "object": "pcb"}"""
    data = request.get_json(silent=True) or {}
    image_paths = data.get("image_paths") or []
    mode = str(data.get("mode", "black")).lower()
    object_name = data.get("object")

    if not image_paths:
        return jsonify({"error": "缺少 image_paths 参数"}), 400

    results = []
    for p in image_paths:
        local_p = _to_local_path(p)
        if os.path.isfile(local_p):
            try:
                r = predict(mode, local_p, object_name=object_name)
                if r.get("result_image"):
                    r["result_image"] = _to_wsl_path(r["result_image"])
                results.append({"path": p, **r})
            except Exception as e:
                results.append({"path": p, "error": str(e)})
        else:
            results.append({"path": p, "error": "图片不存在"})
    return jsonify({"results": results})


# ============================================================
# 启动
# ============================================================
if __name__ == "__main__":
    print("=" * 55)
    print("BCDD MoECLIP 涂层缺陷检测推理服务（真实权重）")
    print(f"设备: {DEVICE} | 图像尺寸: {IMG_SIZE} | 阈值: {THRESHOLD}")
    print(f"使用模型: {MODEL_PATHS}")
    print("=" * 55)
    # 预热加载，避免首个请求超时
    try:
        load_model(os.environ.get("DEFAULT_MODE", "black"))
    except Exception as e:
        print(f"[WARN] 预热加载失败（服务仍可启动）: {e}")
    try:
        get_b16_model()  # 窗口级增强模型预热（失败自动停用，不影响服务）
    except Exception as e:
        print(f"[WARN] ViT-B/16 预热失败（服务仍可启动）: {e}")

    port = int(os.environ.get("INFERENCE_PORT", 5000))
    app.run(host="0.0.0.0", port=port, debug=False, threaded=False)