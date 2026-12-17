# AI 腺样体面容智能筛查平台

<div align="center">

基于 **go-zero 微服务架构** + **Vue 3** 的儿童腺样体面容 AI 筛查系统。

进程内诊断工作池 · 本地视觉推理（MediaPipe Tasks + ArcFace）· 规则评分 · RAG 检索增强 · 多图综合分析

</div>

## 项目简介

为儿童腺样体面容早期筛查提供高隐私保护的诊断服务。用户上传（或拍照）多张面部照片，系统在本地剔除无人脸/低质量照片、综合多图特征，通过 **MediaPipe FaceLandmarker 几何测量 → ArcFace 512 维特征 → Milvus 向量 RAG 检索 → 规则评分定级 → DeepSeek 仅润色报告文本** 的流水线，输出腺样体面容与否的判定、严重程度分级、医学特征描述及相似参考病例，并支持 PDF / Excel 报告导出。

- 后端：**go-zero v1.7.6**（`rest` API 网关 + `zrpc` 微服务），gRPC + etcd 服务注册发现
- 前端：**Vue 3 + Element Plus + Vite**
- 模型：**MediaPipe Tasks FaceLandmarker**（478 关键点 + 姿态/模糊质量门控）+ **ArcFace w600k_r50**（512 维）+ **Milvus**（RAG）+ **DeepSeek**（仅生成/润色报告文字，不接触图片）

## 功能特性

- 🖼️ **多图面容分析** — 支持批量上传/拍照（最多 9 张），本地质量门控（人脸占比、偏航/俯仰角、清晰度）自动剔除不合格照片，跨图特征平均综合判断
- ⚡ **进程内诊断工作池** — 上传后写入任务表即返回 `task_id`，诊断服务内置工作池异步消费，启动时自动恢复未完成任务，不再依赖 RabbitMQ / Outbox / 死信队列
- 🧩 **RAG 检索增强** — ArcFace 提取 512 维特征存入 Milvus 新集合 `diagnosis_features_v2`，按相似度召回历史病例（已匿名化）作为报告参考
- 🩺 **规则评分 + LLM 仅润色** — 5 项几何指标阈值确定性评分定级（非腺样体面容/轻度/中度/重度），LLM 只拿到匿名测量值与规则结论生成文字描述，失败或无 Key 时回退模板
- 🔒 **隐私保护** — 图片只存本机，上传即解码重编码剥离 EXIF；DeepSeek 请求体不含任何图片/文件路径/用户身份；图片访问需 JWT 且校验 `u_<用户ID>/` 归属
- 🔐 **乐观锁并发安全** — 关键表 version 字段 CAS 更新，保证任务状态与用户资料并发安全
- 🛡️ **Redis Lua 限流** — 滑动窗口原子限流，防恶意刷接口
- 📊 **检测记录与统计** — 历史记录分页/筛选，病情分布与等级统计可视化
- 📄 **报告导出** — PDF 检测报告 + Excel 数据导出

## 系统架构

```
┌────────────────────────────────────────────────────────────────────┐
│                    前端 (Vue 3 + Element Plus, :5174)               │
│   登录/注册 │ 面容分析(上传/拍照) │ 检测记录 │ 统计 │ 个人中心 │ 导出 │
└────────────────────────────────┬───────────────────────────────────┘
                                 │ HTTP + JWT (Vite 代理 /api → :8080)
┌────────────────────────────────▼───────────────────────────────────┐
│                     API 网关 gateway (:8080, go-zero rest)          │
│   JWT 认证 │ 路由转发 │ CORS │ 鉴权静态文件 │ 分析聚合轮询           │
└──────┬──────────────┬──────────────┬──────────────┬─────────────────┘
       │ gRPC         │ gRPC         │ gRPC         │ gRPC
       ▼              ▼              ▼              ▼
┌───────────┐  ┌───────────┐  ┌───────────┐  ┌───────────┐
│ 认证服务    │  │ 上传服务    │  │ 诊断服务    │  │ 报告服务    │
│ auth :8081│  │upload:8082│  │diagnosis  │  │report:8084│
│ 登录/注册  │  │ 图片存储   │  │  :8083     │  │ Excel/PDF │
│ JWT签发    │  │           │  │ 进程内工作池│  │ 导出       │
└─────┬─────┘  └─────┬─────┘  └─────┬─────┘  └─────┬─────┘
      └──────┬───────┴──────┬───────┴───────┬───────┘
             ▼              ▼               ▼
        ┌─────────┐   ┌───────────┐   ┌───────────┐
        │ MySQL   │   │  Redis    │   │  Milvus   │
        │ 4 张表   │   │ 缓存/限流  │   │ 向量 RAG  │
        └─────────┘   └───────────┘   └───────────┘
             │  etcd 服务注册与发现（所有微服务）
             └── 本地磁盘 uploads/u_<用户ID>/（图片存储）
```

**特征提取链路（独立 Python 微服务，图片不出本机）**：

```
┌──────────────────────────────────────────────────────────────────┐
│  feature-extractor (:8085, FastAPI + MediaPipe + ONNX Runtime)    │
│  POST /extract ──► FaceLandmarker 478点/姿态/模糊度 ──► 质量门控    │
│                    ──► 5点对齐 + ArcFace 推理 ──► 512 维特征向量    │
│                    ──► 几何测量：口裂比/面宽高比/鼻唇角/面凸角等     │
└──────────────────────────────────────────────────────────────────┘
```

## 技术栈

### 后端微服务

| 技术 | 版本 | 用途 |
|------|------|------|
| Go | 1.22 | 微服务开发语言 |
| go-zero | v1.7.6 | 微服务框架（`zrpc` gRPC + `rest` HTTP） |
| GORM | v1.25.12 | ORM，事务 / 乐观锁（version） |
| gRPC + Protobuf | v1.66.2 / v1.34.2 | 服务间通信，etcd 服务发现 |
| etcd | v3.5.15 | 服务注册与发现 |
| Milvus | v2.4.0 | 向量数据库（RAG 检索） |
| Redis | 7 | 缓存 + Lua 滑动窗口限流 |
| MySQL | 8.0 | 用户/任务/结果/缓存 4 张表 |
| DeepSeek API | `deepseek-chat` | 仅将规则结论与匿名测量值润色为报告文字（可选） |

### AI 与算法

| 技术 | 用途 |
|------|------|
| MediaPipe Tasks FaceLandmarker | 478 关键点、人脸姿态（yaw/pitch）、模糊度、质量门控 |
| ArcFace w600k_r50 (ONNX) | 5 点对齐后提取 512 维 L2 归一化人脸特征（缺失时回退 EfficientNet-B3 1536 维兜底） |
| 规则评分（`common/pkg/scoring.go`） | 5 项几何阈值确定性评分与分级，是判定结论的唯一来源 |
| Milvus RAG | 特征向量相似检索 Top-5 匿名历史病例，作为报告文本参考 |
| DeepSeek | 只接收规则结论+测量值+匿名参考病例，输出润色后的医学描述；不可用时使用本地模板 |

### 前端

| 技术 | 版本 | 用途 |
|------|------|------|
| Vue | 3.5 | 前端框架 |
| Vite | 7 | 构建工具（`/api` 代理 → 网关 :8080） |
| Element Plus | 2.11 | UI 组件库 |
| ECharts | 6.0 | 数据可视化 |

## 核心设计

### 1. 诊断流水线（进程内工作池）

```
[前端] 上传图片
  └─ [网关] 校验图片归属并逐张调上传服务（解码重编码去 EXIF）存 u_<uid>/日期/随机名
        └─ 调诊断服务 SubmitDiagnosis：校验路径 → 限流 → 写入 diagnosis_task(pending) → 非阻塞入队
              └─ [诊断服务工作池 Workers=2]
                    ├─ ① 逐张本地特征提取（MediaPipe 测量 + 质量门控 + ArcFace 512 维）
                    │      无人脸 / 质量不合格 → 剔除并记录 skipped_images
                    ├─ ② 跨图特征平均（L2 归一化）+ 几何测量平均
                    ├─ ③ Milvus 相似病例检索（Top-5，匿名）
                    ├─ ④ 规则评分定级（Score/Level/Reasons）
                    ├─ ⑤ DeepSeek 仅基于匿名文字润色报告（失败/无 Key 回退模板）
                    ├─ ⑥ 按 task_id 幂等保存 diagnosis_result，特征回灌 Milvus
                    └─ ⑦ 任务状态置为 completed
  └─ [网关] 每 2s 轮询 GetTaskStatus → 完成后按 result_id 精确取结果返回前端
```

### 2. 一致性保障（替代 Outbox + RabbitMQ）

- **任务表即队列**：提交时单表单条写入 `diagnosis_task`，进程内 channel 入队；写库成功即代表任务已持久化
- **启动恢复**：服务启动扫描 `pending/processing` 任务重新入队
- **超时重抢占**：周期扫描 `processing` 超过 5 分钟的任务，按乐观锁重新抢占
- **幂等**：`diagnosis_task.task_no` 唯一、`diagnosis_result.task_id` 唯一，重复处理不会产生重复结果
- **重试**：`max_retry` 默认 1，失败标记 `failed` 并记录 `error_message`

> 单机部署下这已足够可靠，且少维护一个 MQ 与中继表；若未来诊断服务多实例横向扩展，需要把工作池换成分布式队列（如 Redis Stream / NATS / 回到 MQ），业务层无需改动。

### 3. 隐私设计

- 图片只落本地磁盘（`uploads/u_<userID>/...`），上传时解码并重新编码，剥离 EXIF 等元数据
- DeepSeek 只接收：规则评分结论、数值测量、匿名参考病例（"图片1/图片2" 序号），不发送图片、路径或用户信息
- 网关静态文件 `/uploads/**` 需 JWT（`Authorization` 头或 `?token=`），并校验文件属于当前用户
- 删除诊断记录时级联删除磁盘图片
- 密钥（`DEEPSEEK_API_KEY`、`JWT_SECRET`、`MYSQL_DSN`）支持环境变量注入

### 4. 乐观锁

`user`、`diagnosis_task`、`diagnosis_result` 均含 `version` 字段，更新使用
`UPDATE ... SET version = version + 1 WHERE id = ? AND version = ?`，`RowsAffected == 0` 表示并发冲突，由业务层决定重试或放弃。

### 5. Redis Lua 滑动窗口限流

限流的「读窗口计数 → 判断 → 写回」三步必须原子，使用 Lua 脚本在 Redis 单线程内一次性完成，并对 Redis 故障做 fail-open（放行），避免限流组件成为新的单点。

### 6. 多图质量门控

MediaPipe 检测不到人脸、人脸占比过小、偏航/俯仰过大或图像模糊的照片自动剔除（记录到 `skipped_images` 并向前端说明），仅有效照片参与跨图特征平均与综合判断；不再有 Mock 宽松回退，全部无效则任务失败并返回原因。

## 项目结构

```
faceTest/
├── backend/                          # go-zero 微服务后端
│   ├── gateway/                      # API 网关（HTTP :8080，go-zero rest）
│   ├── auth/                         # 认证服务（gRPC :8081）
│   ├── upload/                       # 图片上传服务（gRPC :8082）
│   ├── diagnosis/                    # 诊断服务（gRPC :8083，工作池 core）
│   │   └── internal/worker/          #   进程内工作池 + 诊断流水线
│   ├── report/                       # 报告服务（gRPC :8084，Excel/PDF）
│   ├── feature_extractor/            # Python 特征提取服务（FastAPI :8085）
│   │   └── models/                   #   face_landmarker.task / arcface_w600k_r50.onnx
│   ├── common/                       # 公共模块（model / middleware / pkg）
│   │   └── pkg/scoring.go            #   确定性规则评分
│   ├── proto/                        # Protobuf 定义（auth/upload/diagnosis/report）
│   ├── deploy/                       # Docker Compose + Dockerfile + 配置模板
│   ├── go.mod
│   └── Makefile                      # make dev 一键启动
└── front/                            # Vue 3 前端
    └── src/components/               # FaceAnalysis / TestResult / Statistics 等
```

## 快速开始

### 前置条件

- WSL 2（Ubuntu 22.04+）或 Linux/macOS
- Docker Desktop（WSL 集成）
- Go 1.22+、Node.js 20+、protoc + goctl

### 1. 配置模板

配置文件含密钥，不入库；首次使用先复制模板并填写自己的密钥：

```bash
cd backend

# 各服务配置（本地开发）
cp auth/etc/auth.yaml.example            auth/etc/auth.yaml
cp upload/etc/upload.yaml.example        upload/etc/upload.yaml
cp diagnosis/etc/diagnosis.yaml.example  diagnosis/etc/diagnosis.yaml
cp gateway/etc/gateway.yaml.example      gateway/etc/gateway.yaml
cp report/etc/report.yaml.example        report/etc/report.yaml

# Docker 部署配置
cp deploy/docker-compose.yml.example     deploy/docker-compose.yml
cp deploy/configs/*-docker.yaml.example  deploy/configs/
```

> ⚠️ `JWT.Secret`（auth 与 gateway）必须保持一致；推荐通过环境变量 `JWT_SECRET`、`DEEPSEEK_API_KEY`、`MYSQL_DSN` 注入敏感配置（auth/gateway/diagnosis/report 均支持）。DeepSeek APIKey 留空时诊断仍可用规则模板生成报告。

### 2. 启动基础设施（Docker）

```bash
cd backend/deploy
docker-compose up -d
```

| 服务 | 端口 | 说明 |
|------|------|------|
| MySQL | 3307 | 主数据库（库 `face`） |
| Redis | 6380 | 缓存 + 限流 |
| etcd | 2379 | 服务注册与发现 |
| Milvus | 19530 | 向量数据库 |

> 从旧版本升级：需执行 `DROP TABLE IF EXISTS outbox_message, conversation, message;`，并给 `diagnosis_result` 加唯一索引 `ALTER TABLE diagnosis_result ADD UNIQUE KEY uk_task_id (task_id);`、调整 `diagnosis_task.max_retry` 默认值为 1；Milvus 使用新集合 `diagnosis_features_v2`（512 维），旧的 1536 维集合不再使用。

### 3. 启动微服务

```bash
cd backend
make dev          # 后台启动 auth/upload/diagnosis/report/gateway
make dev-status   # 查看服务运行状态
make dev-logs     # 实时查看日志
make dev-stop     # 停止所有服务
```

或 Docker 一键构建全部微服务：

```bash
cd backend/deploy
docker-compose up -d --build
```

### 4. 特征模型

`backend/feature_extractor/models/` 下需要：

- `face_landmarker.task`（MediaPipe Tasks 模型，约 3.7MB，可用 `https://storage.googleapis.com/mediapipe-models/face_landmarker/face_landmarker/float16/latest/face_landmarker.task` 下载）
- `arcface_w600k_r50.onnx`（InsightFace buffalo_l 包中的识别模型，512 维，未入库，可放到该目录；缺失时回退 EfficientNet-B3 1536 维）

详见 `backend/feature_extractor/README.md`。

### 5. 启动前端

```bash
cd front
npm install
npm run dev
```

前端运行在 `http://localhost:5174`，API 自动代理到网关 `http://localhost:8080`。

## API 概览

所有接口经网关 `http://localhost:8080` 访问，前端通过 `/api` 前缀代理。

| 分类 | 接口 | 方法 | 说明 |
|------|------|------|------|
| 认证 | `/login` `/register` | POST | 登录 / 注册 |
| 用户 | `/user` | GET/PUT | 获取 / 更新用户信息 |
| 面容分析 | `/deepseek/analyzeFace` | POST | 单图分析（异步，网关轮询任务状态） |
| 面容分析 | `/deepseek/analyzeMulti` | POST | 多图综合分析（质量门控 + 特征平均） |
| 图片访问 | `/uploads/{uid}/{y}/{m}/{file}` | GET | 需 JWT（请求头或 `?token=`），校验归属 |
| 记录 | `/testResult/result` | GET | 历史记录（分页 / 筛选） |
| 记录 | `/testResult/{id}` | DELETE | 删除记录（级联删除图片） |
| 导出 | `/testResult/download` | GET | 导出 Excel |
| 导出 | `/testResult/download/pdf` | GET | 导出 PDF 报告 |
| 统计 | `/statistics/overview` `/detail` | GET | 统计概览 / 详情 |

## 界面预览

| 登录 | 面容分析报告 |
|------|--------------|
| ![登录](docs/images/login.png) | ![面容分析报告](docs/images/analysis-result.png) |

| 检测记录 | 统计分析 |
|----------|----------|
| ![检测记录](docs/images/records.png) | ![统计分析](docs/images/statistics.png) |

| PDF 报告打印 |
|--------------|
| ![PDF 报告](docs/images/report-print.png) |

## 开源协议

本项目基于 [MIT License](LICENSE) 开源。