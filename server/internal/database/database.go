package database

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/redis/go-redis/v9"
)

var (
	DB    *sql.DB
	Redis *redis.Client
)

// InitMySQL 初始化 MySQL 连接（使用完整 DSN）
func InitMySQL(dsn string) error {
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return fmt.Errorf("连接 MySQL 失败: %w", err)
	}
	if err := ping(db); err != nil {
		db.Close()
		return fmt.Errorf("连接 MySQL 失败: %w", err)
	}
	DB = db
	return setupPoolAndMigrate()
}

// InitMySQLWithHost 使用 host/port/user/password/dbname 初始化 MySQL，
// 若目标数据库不存在则自动创建（自动建库），随后连接并迁移建表。
func InitMySQLWithHost(host, port, user, password, dbName string) error {
	if host == "" {
		host = "127.0.0.1"
	}
	if port == "" {
		port = "3306"
	}
	if user == "" {
		return fmt.Errorf("MySQL 用户名不能为空")
	}
	if dbName == "" {
		return fmt.Errorf("MySQL 数据库名不能为空")
	}

	// 1. 先不带库名连接服务器，确保数据库存在
	serverDSN := fmt.Sprintf("%s:%s@tcp(%s:%s)/?charset=utf8mb4&parseTime=True&loc=Local&timeout=5s",
		user, password, host, port)
	serverDB, err := sql.Open("mysql", serverDSN)
	if err != nil {
		return fmt.Errorf("连接 MySQL 服务器失败（请检查地址/账号/密码）: %w", err)
	}
	if err := ping(serverDB); err != nil {
		serverDB.Close()
		return fmt.Errorf("连接 MySQL 服务器失败（请检查地址/账号/密码）: %w", err)
	}

	safeName := strings.ReplaceAll(dbName, "`", "``")
	createSQL := fmt.Sprintf(
		"CREATE DATABASE IF NOT EXISTS `%s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci",
		safeName,
	)
	if _, err := serverDB.Exec(createSQL); err != nil {
		serverDB.Close()
		return fmt.Errorf("自动创建数据库失败: %w", err)
	}
	serverDB.Close()

	// 2. 连接目标库并迁移
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?charset=utf8mb4&parseTime=True&loc=Local&timeout=5s",
		user, password, host, port, dbName)
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return fmt.Errorf("连接数据库 %s 失败: %w", dbName, err)
	}
	if err := ping(db); err != nil {
		db.Close()
		return fmt.Errorf("连接数据库 %s 失败: %w", dbName, err)
	}
	DB = db

	if err := setupPoolAndMigrate(); err != nil {
		return err
	}
	log.Printf("[MySQL] 数据库 %s 连接成功（已自动建库/迁移）", dbName)
	return nil
}

func ping(db *sql.DB) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return db.PingContext(ctx)
}

// setupPoolAndMigrate 配置连接池并执行建表迁移、创建默认管理员
func setupPoolAndMigrate() error {
	DB.SetMaxIdleConns(10)
	DB.SetMaxOpenConns(100)
	DB.SetConnMaxLifetime(time.Hour)

	if err := migrate(); err != nil {
		return fmt.Errorf("数据库迁移失败: %w", err)
	}

	// 创建默认管理员
	createDefaultAdmin()

	log.Println("[MySQL] 数据库迁移完成")
	return nil
}

// migrate 以 CREATE TABLE IF NOT EXISTS 幂等建表，并补齐旧库缺失的字段。
func migrate() error {
	for _, stmt := range schemaStatements {
		if _, err := DB.Exec(stmt); err != nil {
			return fmt.Errorf("执行建表语句失败: %w", err)
		}
	}
	// 兼容用仓库根目录 init.sql 手工建过的旧库：补齐后续新增的列
	for _, col := range legacyColumns {
		if err := ensureColumn(col.table, col.column, col.ddl); err != nil {
			return err
		}
	}
	return nil
}

// ensureColumn 若表缺少某列则 ALTER TABLE 补齐（已存在时无操作）。
func ensureColumn(table, column, ddl string) error {
	var n int
	err := DB.QueryRow(
		"SELECT COUNT(*) FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = ? AND column_name = ?",
		table, column,
	).Scan(&n)
	if err != nil {
		return fmt.Errorf("检查列 %s.%s 失败: %w", table, column, err)
	}
	if n > 0 {
		return nil
	}
	if _, err := DB.Exec(fmt.Sprintf("ALTER TABLE `%s` ADD COLUMN %s", table, ddl)); err != nil {
		return fmt.Errorf("补齐列 %s.%s 失败: %w", table, column, err)
	}
	return nil
}

type legacyColumn struct {
	table, column, ddl string
}

var legacyColumns = []legacyColumn{
	{"detection_records", "result_image_path", "`result_image_path` VARCHAR(500) DEFAULT ''"},
	{"detection_records", "object", "`object` VARCHAR(100) DEFAULT ''"},
	{"agent_conversations", "session_id", "`session_id` BIGINT UNSIGNED DEFAULT 0"},
	{"operation_logs", "target_type", "`target_type` VARCHAR(64) DEFAULT ''"},
	{"operation_logs", "target_id", "`target_id` BIGINT UNSIGNED DEFAULT 0"},
}

var schemaStatements = []string{
	// 用户表
	"CREATE TABLE IF NOT EXISTS `users` (" +
		"`id` BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY," +
		"`username` VARCHAR(50) NOT NULL UNIQUE," +
		"`password` VARCHAR(255) NOT NULL," +
		"`real_name` VARCHAR(50) DEFAULT ''," +
		"`role` VARCHAR(20) DEFAULT 'operator'," +
		"`phone` VARCHAR(20) DEFAULT ''," +
		"`created_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP," +
		"`updated_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP," +
		"`deleted_at` DATETIME DEFAULT NULL," +
		"INDEX `idx_users_deleted_at` (`deleted_at`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci",
	// 检测记录表
	"CREATE TABLE IF NOT EXISTS `detection_records` (" +
		"`id` BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY," +
		"`user_id` BIGINT UNSIGNED NOT NULL," +
		"`image_path` VARCHAR(500) NOT NULL," +
		"`result_image_path` VARCHAR(500) DEFAULT ''," +
		"`thumbnail_path` VARCHAR(500) DEFAULT ''," +
		"`blade_type` VARCHAR(50) DEFAULT ''," +
		"`blade_id` VARCHAR(100) DEFAULT ''," +
		"`object` VARCHAR(100) DEFAULT ''," +
		"`result` VARCHAR(20) NOT NULL," +
		"`defect_type` VARCHAR(20) DEFAULT 'normal'," +
		"`confidence` DOUBLE DEFAULT 0," +
		"`defect_area` DOUBLE DEFAULT 0," +
		"`defect_regions` TEXT," +
		"`description` TEXT," +
		"`source` VARCHAR(20) DEFAULT 'web'," +
		"`created_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP," +
		"`updated_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP," +
		"`deleted_at` DATETIME DEFAULT NULL," +
		"INDEX `idx_detection_records_deleted_at` (`deleted_at`)," +
		"INDEX `idx_detection_records_created_at` (`created_at`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci",
	// 操作日志表
	"CREATE TABLE IF NOT EXISTS `operation_logs` (" +
		"`id` BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY," +
		"`user_id` BIGINT UNSIGNED NOT NULL DEFAULT 0," +
		"`action` VARCHAR(64) DEFAULT ''," +
		"`target_type` VARCHAR(64) DEFAULT ''," +
		"`target_id` BIGINT UNSIGNED DEFAULT 0," +
		"`detail` TEXT," +
		"`created_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci",
	// Agent 对话记录表
	"CREATE TABLE IF NOT EXISTS `agent_conversations` (" +
		"`id` BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY," +
		"`user_id` BIGINT UNSIGNED NOT NULL," +
		"`session_id` BIGINT UNSIGNED DEFAULT 0," +
		"`role` VARCHAR(20) NOT NULL," +
		"`content` TEXT," +
		"`related_record_id` BIGINT UNSIGNED DEFAULT NULL," +
		"`created_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP," +
		"INDEX `idx_agent_conversations_user_id` (`user_id`)," +
		"INDEX `idx_agent_conversations_session_id` (`session_id`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci",
	// Agent 会话表
	"CREATE TABLE IF NOT EXISTS `agent_chat_sessions` (" +
		"`id` BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY," +
		"`user_id` BIGINT UNSIGNED NOT NULL," +
		"`title` VARCHAR(128) DEFAULT '新对话'," +
		"`record_id` BIGINT UNSIGNED DEFAULT 0," +
		"`created_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP," +
		"`updated_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP," +
		"INDEX `idx_agent_chat_sessions_user_id` (`user_id`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci",
	// 插件注册表
	"CREATE TABLE IF NOT EXISTS `agent_plugins` (" +
		"`id` BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY," +
		"`name` VARCHAR(64) NOT NULL UNIQUE," +
		"`version` VARCHAR(32) DEFAULT ''," +
		"`description` VARCHAR(500) DEFAULT ''," +
		"`enabled` TINYINT(1) DEFAULT 1," +
		"`is_builtin` TINYINT(1) DEFAULT 1," +
		"`updated_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci",
	// 运行模式表
	"CREATE TABLE IF NOT EXISTS `agent_modes` (" +
		"`id` BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY," +
		"`name` VARCHAR(64) NOT NULL UNIQUE," +
		"`description` VARCHAR(500) DEFAULT ''," +
		"`plugin_names` TEXT," +
		"`is_active` TINYINT(1) DEFAULT 0," +
		"`updated_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP," +
		"INDEX `idx_agent_modes_is_active` (`is_active`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci",
	// 审批单表
	"CREATE TABLE IF NOT EXISTS `agent_approvals` (" +
		"`id` BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY," +
		"`user_id` BIGINT UNSIGNED NOT NULL," +
		"`record_id` BIGINT UNSIGNED DEFAULT 0," +
		"`tool_name` VARCHAR(64) DEFAULT ''," +
		"`args` TEXT," +
		"`args_key` VARCHAR(512) DEFAULT ''," +
		"`args_human` TEXT," +
		"`status` VARCHAR(20) DEFAULT 'pending'," +
		"`expires_at` DATETIME DEFAULT NULL," +
		"`created_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP," +
		"`updated_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP," +
		"INDEX `idx_agent_approvals_user_id` (`user_id`)," +
		"INDEX `idx_agent_approvals_status` (`status`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci",
	// 定时任务表
	"CREATE TABLE IF NOT EXISTS `agent_scheduled_tasks` (" +
		"`id` BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY," +
		"`name` VARCHAR(128) DEFAULT ''," +
		"`cron_expr` VARCHAR(64) DEFAULT ''," +
		"`prompt_template` TEXT," +
		"`tool_whitelist` TEXT," +
		"`report_enabled` TINYINT(1) DEFAULT 0," +
		"`enabled` TINYINT(1) DEFAULT 0," +
		"`last_run_at` DATETIME DEFAULT NULL," +
		"`next_run_at` DATETIME DEFAULT NULL," +
		"`created_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP," +
		"`updated_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP," +
		"INDEX `idx_agent_scheduled_tasks_enabled` (`enabled`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci",
	// 任务运行记录表
	"CREATE TABLE IF NOT EXISTS `agent_task_runs` (" +
		"`id` BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY," +
		"`task_id` BIGINT UNSIGNED NOT NULL," +
		"`started_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP," +
		"`finished_at` DATETIME DEFAULT NULL," +
		"`status` VARCHAR(20) DEFAULT 'running'," +
		"`result_summary` LONGTEXT," +
		"`report_file` VARCHAR(255) DEFAULT ''," +
		"`error_msg` VARCHAR(500) DEFAULT ''," +
		"INDEX `idx_agent_task_runs_task_id` (`task_id`)," +
		"INDEX `idx_agent_task_runs_status` (`status`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci",
	// 通知中心表
	"CREATE TABLE IF NOT EXISTS `agent_notifications` (" +
		"`id` BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY," +
		"`user_id` BIGINT UNSIGNED NOT NULL," +
		"`type` VARCHAR(20) DEFAULT ''," +
		"`title` VARCHAR(128) DEFAULT ''," +
		"`body` TEXT," +
		"`ref_id` BIGINT UNSIGNED DEFAULT 0," +
		"`is_read` TINYINT(1) DEFAULT 0," +
		"`created_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP," +
		"INDEX `idx_agent_notifications_user_id` (`user_id`)," +
		"INDEX `idx_agent_notifications_is_read` (`is_read`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci",
	// 长期记忆表
	"CREATE TABLE IF NOT EXISTS `agent_memories` (" +
		"`id` BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY," +
		"`user_id` BIGINT UNSIGNED NOT NULL," +
		"`content` VARCHAR(200) DEFAULT ''," +
		"`source` VARCHAR(20) DEFAULT 'chat'," +
		"`session_id` BIGINT UNSIGNED DEFAULT 0," +
		"`created_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP," +
		"`updated_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP," +
		"INDEX `idx_agent_memories_user_id` (`user_id`)," +
		"INDEX `idx_agent_memories_content` (`content`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci",
	// Token 用量表
	"CREATE TABLE IF NOT EXISTS `agent_token_usages` (" +
		"`id` BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY," +
		"`user_id` BIGINT UNSIGNED NOT NULL," +
		"`session_id` BIGINT UNSIGNED DEFAULT 0," +
		"`kind` VARCHAR(10) DEFAULT ''," +
		"`model` VARCHAR(64) DEFAULT ''," +
		"`prompt_tokens` INT DEFAULT 0," +
		"`completion_tokens` INT DEFAULT 0," +
		"`created_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP," +
		"INDEX `idx_agent_token_usages_user_id` (`user_id`)," +
		"INDEX `idx_agent_token_usages_created_at` (`created_at`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci",
}

// InitRedis 初始化 Redis 连接
func InitRedis(addr, password string, db int) error {
	Redis = redis.NewClient(&redis.Options{
		Addr:         addr,
		Password:     password,
		DB:           db,
		DialTimeout:  5 * time.Second,
		ReadTimeout:  3 * time.Second,
		WriteTimeout: 3 * time.Second,
		PoolSize:     20,
		MinIdleConns: 5,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := Redis.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("连接 Redis 失败: %w", err)
	}

	log.Println("[Redis] 缓存连接成功")
	return nil
}

// Close 关闭所有数据库连接
func Close() {
	if DB != nil {
		DB.Close()
	}
	if Redis != nil {
		Redis.Close()
	}
}

// createDefaultAdmin 创建默认管理员
func createDefaultAdmin() {
	var count int64
	if err := DB.QueryRow("SELECT COUNT(*) FROM users WHERE username = ? AND deleted_at IS NULL", "admin").Scan(&count); err != nil {
		log.Printf("[MySQL] 检查默认管理员失败: %v", err)
		return
	}
	if count == 0 {
		now := time.Now()
		_, err := DB.Exec(
			"INSERT INTO users (username, password, real_name, role, phone, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
			"admin",
			"$2a$10$j2InqvqDxVbq0F1JLR1Dk.YYCg76uP25NRuAS6YOThtSstHGlZ5ee",
			"系统管理员",
			"admin",
			"",
			now,
			now,
		)
		if err != nil {
			log.Printf("[MySQL] 创建默认管理员失败: %v", err)
			return
		}
		log.Println("[MySQL] 默认管理员账号已创建 (admin/admin123)")
	}
}