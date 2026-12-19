package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/BBtacker/BCDD/server/internal/config"
	"github.com/BBtacker/BCDD/server/internal/database"
	"github.com/BBtacker/BCDD/server/internal/model"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

// AuthService 认证服务
type AuthService struct {
	cfg *config.Config
}

func NewAuthService(cfg *config.Config) *AuthService {
	return &AuthService{cfg: cfg}
}

// Register 用户注册
func (s *AuthService) Register(req *model.RegisterRequest) (*model.LoginResponse, error) {
	// 检查用户名是否已存在
	var existingID uint
	err := database.DB.QueryRow("SELECT id FROM users WHERE username = ? AND deleted_at IS NULL LIMIT 1", req.Username).Scan(&existingID)
	if err == nil {
		return nil, errors.New("用户名已存在")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("查询用户失败: %w", err)
	}

	hashedPwd, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	user := &model.User{
		Username:  req.Username,
		Password:  string(hashedPwd),
		RealName:  req.RealName,
		Role:      "operator",
		Phone:     req.Phone,
		CreatedAt: now,
		UpdatedAt: now,
	}
	res, err := database.DB.Exec(
		"INSERT INTO users (username, password, real_name, role, phone, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
		user.Username, user.Password, user.RealName, user.Role, user.Phone, user.CreatedAt, user.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("注册失败: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("注册失败: %w", err)
	}
	user.ID = uint(id)

	token, err := s.generateToken(user)
	if err != nil {
		return nil, err
	}

	return &model.LoginResponse{
		Token:    token,
		UserID:   user.ID,
		Username: user.Username,
		RealName: user.RealName,
		Role:     user.Role,
	}, nil
}

// Login 用户登录
func (s *AuthService) Login(req *model.LoginRequest) (*model.LoginResponse, error) {
	row := database.DB.QueryRow(
		"SELECT "+model.UserColumns+" FROM users WHERE username = ? AND deleted_at IS NULL LIMIT 1",
		req.Username,
	)
	user, err := model.ScanUser(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errors.New("用户名或密码错误")
		}
		return nil, fmt.Errorf("查询用户失败: %w", err)
	}

	// 验证密码
	if err := bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(req.Password)); err != nil {
		return nil, errors.New("用户名或密码错误")
	}

	token, err := s.generateToken(user)
	if err != nil {
		return nil, err
	}

	resp := &model.LoginResponse{
		Token:    token,
		UserID:   user.ID,
		Username: user.Username,
		RealName: user.RealName,
		Role:     user.Role,
	}

	// Redis 缓存用户信息（1小时）
	s.cacheUserInfo(user)

	return resp, nil
}

// cacheUserInfo 缓存用户信息到 Redis
func (s *AuthService) cacheUserInfo(user *model.User) {
	if database.Redis == nil {
		return
	}
	ctx := context.Background()
	key := fmt.Sprintf("user:info:%d", user.ID)
	data, _ := json.Marshal(map[string]interface{}{
		"id":        user.ID,
		"username":  user.Username,
		"role":      user.Role,
		"real_name": user.RealName,
		"phone":     user.Phone,
	})
	database.Redis.Set(ctx, key, data, time.Hour)
}

func (s *AuthService) generateToken(user *model.User) (string, error) {
	claims := jwt.MapClaims{
		"user_id":  user.ID,
		"username": user.Username,
		"role":     user.Role,
		"exp":      time.Now().Add(24 * time.Hour).Unix(),
		"iat":      time.Now().Unix(),
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(s.cfg.JWTSecret))
}

// UpdateUserInfo 更新用户信息（真实写库）
func (s *AuthService) UpdateUserInfo(userID uint, realName, phone string) error {
	row := database.DB.QueryRow(
		"SELECT "+model.UserColumns+" FROM users WHERE id = ? AND deleted_at IS NULL",
		userID,
	)
	user, err := model.ScanUser(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("用户不存在")
		}
		return fmt.Errorf("查询用户失败: %w", err)
	}
	if realName != "" {
		user.RealName = realName
	}
	if phone != "" {
		user.Phone = phone
	}
	if _, err := database.DB.Exec(
		"UPDATE users SET real_name = ?, phone = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL",
		user.RealName, user.Phone, time.Now(), userID,
	); err != nil {
		return fmt.Errorf("更新用户失败: %w", err)
	}
	// 清除缓存，确保下次读取最新数据
	if database.Redis != nil {
		ctx := context.Background()
		database.Redis.Del(ctx, fmt.Sprintf("user:info:%d", userID))
	}
	return nil
}

// GetUserInfo 获取用户信息（优先从 Redis 缓存读取）
func (s *AuthService) GetUserInfo(userID uint) (*model.User, error) {
	// 尝试从 Redis 获取
	if database.Redis != nil {
		ctx := context.Background()
		key := fmt.Sprintf("user:info:%d", userID)
		if cached, err := database.Redis.Get(ctx, key).Result(); err == nil {
			var user model.User
			if json.Unmarshal([]byte(cached), &user) == nil {
				return &user, nil
			}
		}
	}

	// 从 MySQL 查询
	row := database.DB.QueryRow(
		"SELECT "+model.UserColumns+" FROM users WHERE id = ? AND deleted_at IS NULL",
		userID,
	)
	user, err := model.ScanUser(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errors.New("用户不存在")
		}
		return nil, err
	}

	// 回写缓存
	s.cacheUserInfo(user)

	return user, nil
}