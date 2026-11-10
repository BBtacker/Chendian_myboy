-- ============================================
-- BCDD 刀片涂层缺陷检测系统 - 数据库初始化
-- MySQL 8.0 Schema
-- ============================================

CREATE DATABASE IF NOT EXISTS bcdd
  DEFAULT CHARACTER SET utf8mb4
  DEFAULT COLLATE utf8mb4_unicode_ci;

USE bcdd;

-- ============================================
-- 用户表
-- ============================================
CREATE TABLE IF NOT EXISTS users (
    id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    username VARCHAR(50) NOT NULL UNIQUE,
    password VARCHAR(255) NOT NULL COMMENT 'bcrypt 加密',
    real_name VARCHAR(50) DEFAULT '',
    role VARCHAR(20) NOT NULL DEFAULT 'operator' COMMENT 'admin / operator / inspector',
    phone VARCHAR(20) DEFAULT '',
    avatar_url VARCHAR(500) DEFAULT '',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    deleted_at DATETIME DEFAULT NULL,
    INDEX idx_username (username),
    INDEX idx_role (role),
    INDEX idx_deleted_at (deleted_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='用户表';

-- ============================================
-- 检测记录表
-- ============================================
CREATE TABLE IF NOT EXISTS detection_records (
    id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    user_id BIGINT UNSIGNED NOT NULL,
    image_path VARCHAR(500) NOT NULL COMMENT '原始图片路径',
    thumbnail_path VARCHAR(500) DEFAULT '' COMMENT '缩略图路径',
    blade_type VARCHAR(50) DEFAULT '' COMMENT '刀片类型: Blade / Blade_yellow',
    blade_id VARCHAR(100) DEFAULT '' COMMENT '刀片编号',
    result VARCHAR(20) NOT NULL COMMENT '检测结果: ok / ng',
    defect_type VARCHAR(50) DEFAULT 'normal' COMMENT '缺陷类型',
    confidence DOUBLE DEFAULT 0 COMMENT '置信度 0-1',
    defect_area DOUBLE DEFAULT 0 COMMENT '缺陷面积百分比',
    defect_regions TEXT COMMENT '缺陷区域坐标 JSON',
    description TEXT COMMENT '检测描述',
    source VARCHAR(20) DEFAULT 'web' COMMENT '来源: web / mobile',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    deleted_at DATETIME DEFAULT NULL,
    INDEX idx_user_id (user_id),
    INDEX idx_result (result),
    INDEX idx_defect_type (defect_type),
    INDEX idx_blade_type (blade_type),
    INDEX idx_created_at (created_at),
    INDEX idx_deleted_at (deleted_at),
    INDEX idx_user_result (user_id, result),
    INDEX idx_date_result (created_at, result)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='检测记录表';

-- ============================================
-- 知识库文档表 (RAG)
-- ============================================
CREATE TABLE IF NOT EXISTS knowledge_docs (
    id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    title VARCHAR(200) NOT NULL,
    content TEXT NOT NULL,
    category VARCHAR(50) DEFAULT '' COMMENT '工艺参数 / 缺陷案例 / 处理方案 / 操作规程',
    tags VARCHAR(500) DEFAULT '' COMMENT '标签，逗号分隔',
    milvus_id VARCHAR(100) DEFAULT '' COMMENT 'Milvus 向量ID',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    deleted_at DATETIME DEFAULT NULL,
    INDEX idx_category (category),
    INDEX idx_milvus_id (milvus_id),
    INDEX idx_deleted_at (deleted_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='知识库文档表';

-- ============================================
-- Agent 对话记录表
-- ============================================
CREATE TABLE IF NOT EXISTS agent_conversations (
    id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    user_id BIGINT UNSIGNED NOT NULL,
    role VARCHAR(20) NOT NULL COMMENT 'user / assistant / system',
    content TEXT NOT NULL,
    related_record_id BIGINT UNSIGNED DEFAULT NULL COMMENT '关联检测记录',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    INDEX idx_user_id (user_id),
    INDEX idx_related_record (related_record_id),
    INDEX idx_created_at (created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='Agent对话记录表';

-- ============================================
-- 操作日志表
-- ============================================
CREATE TABLE IF NOT EXISTS operation_logs (
    id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    user_id BIGINT UNSIGNED NOT NULL,
    action VARCHAR(50) NOT NULL COMMENT 'login / detection / delete / export',
    detail VARCHAR(500) DEFAULT '',
    ip VARCHAR(50) DEFAULT '',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    INDEX idx_user_id (user_id),
    INDEX idx_action (action),
    INDEX idx_created_at (created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='操作日志表';

-- ============================================
-- 插入默认管理员账号 (admin / admin123)
-- ============================================
INSERT INTO users (username, password, real_name, role, phone)
VALUES ('admin', '$2a$10$j2InqvqDxVbq0F1JLR1Dk.YYCg76uP25NRuAS6YOThtSstHGlZ5ee', '系统管理员', 'admin', '')
ON DUPLICATE KEY UPDATE id=id;

-- ============================================
-- 插入预置知识库文档
-- ============================================
INSERT INTO knowledge_docs (title, content, category, tags) VALUES
('CVD 涂层工艺参数标准', 'CVD（化学气相沉积）涂层工艺温度范围 800-1050°C，压力 10-100 mbar。常用涂层材料：TiN（氮化钛）、TiCN（碳氮化钛）、Al2O3（氧化铝）。涂层厚度范围 2-15μm。沉积速率 1-5μm/h。', '工艺参数', 'CVD,涂层,工艺参数'),
('PVD 涂层工艺参数标准', 'PVD（物理气相沉积）涂层工艺温度范围 200-500°C，工作压力 10^-3 - 10^-2 mbar。常用涂层材料：TiAlN（氮化铝钛）、AlCrN（氮化铬铝）、CrN（氮化铬）。涂层厚度范围 1-5μm。', '工艺参数', 'PVD,涂层,工艺参数'),
('涂层剥落缺陷分析', '涂层剥落主要由以下原因导致：1. 基体预处理不充分，表面残留油污或氧化物；2. 热膨胀系数不匹配，涂层与基体在冷却过程中产生过大应力；3. 涂层厚度过大，超过临界厚度；4. 涂层沉积温度不当。处理方案：重新进行基体表面处理，优化涂层厚度和沉积参数。', '缺陷案例', '剥落,缺陷,涂层,分析'),
('涂层气泡缺陷分析', '涂层气泡通常由以下原因引起：1. 涂层过程中气体析出；2. 基体表面存在微孔或夹杂物；3. 涂层沉积速率过快；4. 反应气体纯度不足。预防措施：加强基体检验，控制沉积速率，使用高纯气体。', '缺陷案例', '气泡,缺陷,涂层,分析'),
('涂层裂纹缺陷分析', '涂层裂纹主要分为热裂纹和应力裂纹。热裂纹由冷却过程中温度梯度引起；应力裂纹由涂层与基体热膨胀系数差异导致。通过优化冷却速率和涂层成分可减少裂纹产生。', '缺陷案例', '裂纹,缺陷,涂层,分析'),
('刀片涂层检测操作规程', '1. 外观检查：在标准光源下目视检查涂层表面，观察有无明显缺陷。2. 显微镜检查：使用光学显微镜观察涂层微观结构。3. 膜厚检测：使用球痕法或X射线荧光法测量涂层厚度。4. 结合力测试：采用划痕法或压痕法评估涂层结合力。5. 硬度测试：使用显微硬度计测量涂层硬度。', '操作规程', '检测,操作规程,标准'),
('涂层缺陷等级判定标准', 'A级（优）：涂层表面光滑，无可见缺陷，厚度均匀。B级（良）：允许微小色差，无功能性缺陷。C级（可接受）：允许少量点状缺陷（≤3个/cm²），缺陷面积≤5%。D级（不合格）：存在连续缺陷、大面积剥落或裂纹，缺陷面积>5%。', '操作规程', '判定标准,等级,缺陷')
ON DUPLICATE KEY UPDATE id=id;