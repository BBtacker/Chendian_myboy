package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/BBtacker/BCDD/server/internal/config"
	"github.com/BBtacker/BCDD/server/internal/database"
	"github.com/BBtacker/BCDD/server/internal/model"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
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
	var existing model.User
	if err := database.DB.Where("username = ?", req.Username).First(&existing).Error; err == nil {
		return nil, errors.New("用户名已存在")
	}

	hashedPwd, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}

	user := &model.User{
		Username: req.Username,
		Password: string(hashedPwd),
		RealName: req.RealName,
		Role:     "operator",
		Phone:    req.Phone,
	}

	if err := database.DB.Create(user).Error; err != nil {
		return nil, fmt.Errorf("注册失败: %w", err)
	}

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
	var user model.User

	// 查询用户
	if err := database.DB.Where("username = ?", req.Username).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("用户名或密码错误")
		}
		return nil, fmt.Errorf("查询用户失败: %w", err)
	}

	// 验证密码
	if err := bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(req.Password)); err != nil {
		return nil, errors.New("用户名或密码错误")
	}

	token, err := s.generateToken(&user)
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
	s.cacheUserInfo(&user)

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
	user := &model.User{}
	if err := database.DB.First(user, userID).Error; err != nil {
		return errors.New("用户不存在")
	}
	if realName != "" {
		user.RealName = realName
	}
	if phone != "" {
		user.Phone = phone
	}
	if err := database.DB.Save(user).Error; err != nil {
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
	var user model.User
	if err := database.DB.First(&user, userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("用户不存在")
		}
		return nil, err
	}

	// 回写缓存
	s.cacheUserInfo(&user)

	return &user, nil
}
