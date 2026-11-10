package service

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/BBtacker/BCDD/server/internal/config"
	"github.com/BBtacker/BCDD/server/internal/database"
	"github.com/BBtacker/BCDD/server/internal/model"
)

// SettingsService 系统设置服务
type SettingsService struct {
	cfg *config.Config
}

func NewSettingsService(cfg *config.Config) *SettingsService {
	return &SettingsService{cfg: cfg}
}

// mysqlConfigFile 本地持久化 MySQL 配置的文件路径
func (s *SettingsService) mysqlConfigFile() string {
	return filepath.Join(s.cfg.DataDir, "mysql_config.json")
}

// SaveMySQLConfig 保存并应用 MySQL 配置：
// 先测试连接（数据库不存在则自动创建），成功后持久化到本地文件。
func (s *SettingsService) SaveMySQLConfig(c model.MySQLConfig) error {
	if erred := s.validate(c); erred != nil {
		return erred
	}

	// 自动建库 + 迁移（失败即返回，不落盘）
	if err := database.InitMySQLWithHost(c.Host, c.Port, c.User, c.Password, c.DBName); err != nil {
		return err
	}

	// 持久化
	if err := os.MkdirAll(s.cfg.DataDir, 0755); err != nil {
		return fmt.Errorf("创建数据目录失败: %w", err)
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化配置失败: %w", err)
	}
	if err := os.WriteFile(s.mysqlConfigFile(), data, 0600); err != nil {
		return fmt.Errorf("保存配置失败: %w", err)
	}

	// 同步到运行期配置，便于后续重连
	s.cfg.MySQLHost = c.Host
	s.cfg.MySQLPort = c.Port
	s.cfg.MySQLUser = c.User
	s.cfg.MySQLPassword = c.Password
	s.cfg.MySQLDBName = c.DBName

	return nil
}

// GetMySQLConfig 读取已保存的 MySQL 配置（未保存返回 nil）
func (s *SettingsService) GetMySQLConfig() (*model.MySQLConfig, error) {
	data, err := os.ReadFile(s.mysqlConfigFile())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var cfg model.MySQLConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// LoadPersistedMySQLConfig 启动时调用：若存在已保存的 MySQL 配置则自动应用
func (s *SettingsService) LoadPersistedMySQLConfig() error {
	cfg, err := s.GetMySQLConfig()
	if err != nil {
		return err
	}
	if cfg == nil {
		return nil
	}
	if err := database.InitMySQLWithHost(cfg.Host, cfg.Port, cfg.User, cfg.Password, cfg.DBName); err != nil {
		return fmt.Errorf("应用已保存的 MySQL 配置失败: %w", err)
	}
	return nil
}

// validate 校验必填字段
func (s *SettingsService) validate(c model.MySQLConfig) error {
	if c.Host == "" {
		c.Host = "127.0.0.1"
	}
	if c.Port == "" {
		c.Port = "3306"
	}
	if c.User == "" {
		return fmt.Errorf("MySQL 用户名(root)不能为空")
	}
	if c.DBName == "" {
		return fmt.Errorf("数据库名不能为空")
	}
	return nil
}
