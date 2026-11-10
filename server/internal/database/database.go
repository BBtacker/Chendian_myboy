package database

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/redis/go-redis/v9"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/BBtacker/BCDD/server/internal/model"
)

var (
	DB    *gorm.DB
	Redis *redis.Client
)

// InitMySQL 初始化 MySQL 连接（使用完整 DSN）
func InitMySQL(dsn string) error {
	var err error
	DB, err = gorm.Open(mysql.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Info),
	})
	if err != nil {
		return fmt.Errorf("连接 MySQL 失败: %w", err)
	}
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
	serverDB, err := gorm.Open(mysql.Open(serverDSN), &gorm.Config{})
	if err != nil {
		return fmt.Errorf("连接 MySQL 服务器失败（请检查地址/账号/密码）: %w", err)
	}

	createSQL := fmt.Sprintf(
		"CREATE DATABASE IF NOT EXISTS `%s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci",
		dbName,
	)
	if err := serverDB.Exec(createSQL).Error; err != nil {
		return fmt.Errorf("自动创建数据库失败: %w", err)
	}
	if sqlDB, err := serverDB.DB(); err == nil {
		sqlDB.Close()
	}

	// 2. 连接目标库并迁移
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?charset=utf8mb4&parseTime=True&loc=Local&timeout=5s",
		user, password, host, port, dbName)
	DB, err = gorm.Open(mysql.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Info),
	})
	if err != nil {
		return fmt.Errorf("连接数据库 %s 失败: %w", dbName, err)
	}

	if err := setupPoolAndMigrate(); err != nil {
		return err
	}
	log.Printf("[MySQL] 数据库 %s 连接成功（已自动建库/迁移）", dbName)
	return nil
}

// setupPoolAndMigrate 配置连接池并执行自动迁移、创建默认管理员
func setupPoolAndMigrate() error {
	sqlDB, err := DB.DB()
	if err != nil {
		return fmt.Errorf("获取 SQL DB 实例失败: %w", err)
	}
	sqlDB.SetMaxIdleConns(10)
	sqlDB.SetMaxOpenConns(100)
	sqlDB.SetConnMaxLifetime(time.Hour)

	// 自动迁移
	if err := DB.AutoMigrate(
		&model.User{},
		&model.DetectionRecord{},
		&model.OperationLog{},
		&model.AgentConversation{},
		&model.AgentChatSession{},
		&model.AgentPlugin{},
		&model.AgentMode{},
		&model.AgentApproval{},
		&model.AgentScheduledTask{},
		&model.AgentTaskRun{},
		&model.AgentNotification{},
		&model.AgentMemory{},
		&model.AgentTokenUsage{},
	); err != nil {
		return fmt.Errorf("数据库迁移失败: %w", err)
	}

	// 创建默认管理员
	createDefaultAdmin()

	log.Println("[MySQL] 数据库迁移完成")
	return nil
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
	if sqlDB, err := DB.DB(); err == nil {
		sqlDB.Close()
	}
	if Redis != nil {
		Redis.Close()
	}
}

// createDefaultAdmin 创建默认管理员
func createDefaultAdmin() {
	var count int64
	DB.Model(&model.User{}).Where("username = ?", "admin").Count(&count)
	if count == 0 {
		admin := &model.User{
			Username: "admin",
			Password: "$2a$10$j2InqvqDxVbq0F1JLR1Dk.YYCg76uP25NRuAS6YOThtSstHGlZ5ee",
			RealName: "系统管理员",
			Role:     "admin",
		}
		DB.Create(admin)
		log.Println("[MySQL] 默认管理员账号已创建 (admin/admin123)")
	}
}
