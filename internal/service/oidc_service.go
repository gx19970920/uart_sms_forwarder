package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/dushixiang/uart_sms_forwarder/config"
	"go.uber.org/zap"
	"golang.org/x/oauth2"
)

const (
	oidcProviderInitTimeout = 15 * time.Second
	oidcStateTTL            = 10 * time.Minute
	oidcMaxPendingStates    = 1024
)

type oidcPendingState struct {
	expiresAt    time.Time
	nonce        string
	codeVerifier string
}

// OIDCService OIDC 认证服务
type OIDCService struct {
	logger       *zap.Logger
	config       *config.OIDCConfig
	provider     *oidc.Provider
	oauth2Config oauth2.Config
	verifier     *oidc.IDTokenVerifier
	allowedUsers map[string]struct{}
	stateMu      sync.Mutex
	stateStore   map[string]oidcPendingState
}

// NewOIDCService 创建 OIDC 服务
func NewOIDCService(logger *zap.Logger, appConfig *config.AppConfig) *OIDCService {
	if appConfig.OIDC == nil || !appConfig.OIDC.Enabled {
		logger.Info("OIDC 认证未启用")
		return &OIDCService{
			logger: logger,
			config: nil,
		}
	}

	oidcConfig := appConfig.OIDC

	// 验证配置
	if oidcConfig.Issuer == "" || oidcConfig.ClientID == "" || oidcConfig.ClientSecret == "" {
		logger.Error("OIDC 配置不完整，OIDC 认证将被禁用")
		return &OIDCService{
			logger: logger,
			config: nil,
		}
	}
	if parsed, err := url.Parse(oidcConfig.RedirectURL); err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		logger.Error("OIDC RedirectURL 无效，OIDC 认证将被禁用")
		return &OIDCService{
			logger: logger,
			config: nil,
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), oidcProviderInitTimeout)
	defer cancel()

	// 初始化 OIDC Provider（带超时，避免启动卡死）
	provider, err := oidc.NewProvider(ctx, oidcConfig.Issuer)
	if err != nil {
		logger.Error("初始化 OIDC Provider 失败，OIDC 认证将被禁用", zap.Error(err))
		return &OIDCService{
			logger: logger,
			config: nil,
		}
	}

	// 配置 OAuth2
	oauth2Config := oauth2.Config{
		ClientID:     oidcConfig.ClientID,
		ClientSecret: oidcConfig.ClientSecret,
		RedirectURL:  oidcConfig.RedirectURL,
		Endpoint:     provider.Endpoint(),
		Scopes:       []string{oidc.ScopeOpenID, "profile", "email"},
	}

	// 创建 ID Token 验证器
	verifier := provider.Verifier(&oidc.Config{ClientID: oidcConfig.ClientID})

	allowed := make(map[string]struct{}, len(oidcConfig.AllowedUsers))
	for _, u := range oidcConfig.AllowedUsers {
		trimmed := strings.ToLower(strings.TrimSpace(u))
		if trimmed != "" {
			allowed[trimmed] = struct{}{}
		}
	}
	if len(allowed) == 0 {
		logger.Warn("OIDC AllowedUsers 未配置，任何通过该 Issuer 校验且邮箱已验证的账号均可登录")
	}

	logger.Info("OIDC 服务初始化成功", zap.String("issuer", oidcConfig.Issuer))

	return &OIDCService{
		logger:       logger,
		config:       oidcConfig,
		provider:     provider,
		oauth2Config: oauth2Config,
		verifier:     verifier,
		allowedUsers: allowed,
		stateStore:   make(map[string]oidcPendingState),
	}
}

// IsEnabled 检查 OIDC 是否启用
func (s *OIDCService) IsEnabled() bool {
	return s.config != nil && s.config.Enabled
}

// GenerateAuthURL 生成认证 URL（含 state、nonce 与 PKCE）
func (s *OIDCService) GenerateAuthURL() (string, string, error) {
	if !s.IsEnabled() {
		return "", "", errors.New("OIDC 未启用")
	}

	state, err := s.generateRandomToken(32)
	if err != nil {
		return "", "", fmt.Errorf("生成 state 失败: %w", err)
	}
	nonce, err := s.generateRandomToken(32)
	if err != nil {
		return "", "", fmt.Errorf("生成 nonce 失败: %w", err)
	}
	codeVerifier := oauth2.GenerateVerifier()

	if !s.storeState(state, oidcPendingState{
		expiresAt:    time.Now().Add(oidcStateTTL),
		nonce:        nonce,
		codeVerifier: codeVerifier,
	}) {
		return "", "", errors.New("认证请求过多，请稍后重试")
	}

	authURL := s.oauth2Config.AuthCodeURL(
		state,
		oidc.Nonce(nonce),
		oauth2.S256ChallengeOption(codeVerifier),
	)
	return authURL, state, nil
}

// ExchangeCode 交换授权码获取 token 和用户信息
func (s *OIDCService) ExchangeCode(ctx context.Context, code, state string) (string, string, error) {
	if !s.IsEnabled() {
		return "", "", errors.New("OIDC 未启用")
	}

	pending, ok := s.consumeState(state)
	if !ok {
		return "", "", errors.New("无效的 state")
	}

	oauth2Token, err := s.oauth2Config.Exchange(ctx, code, oauth2.VerifierOption(pending.codeVerifier))
	if err != nil {
		return "", "", fmt.Errorf("交换授权码失败: %w", err)
	}

	rawIDToken, ok := oauth2Token.Extra("id_token").(string)
	if !ok {
		return "", "", errors.New("未获取到 ID Token")
	}

	idToken, err := s.verifier.Verify(ctx, rawIDToken)
	if err != nil {
		return "", "", fmt.Errorf("验证 ID Token 失败: %w", err)
	}
	if idToken.Nonce != pending.nonce {
		return "", "", errors.New("ID Token nonce 校验失败")
	}

	var claims struct {
		Email             string `json:"email"`
		EmailVerified     bool   `json:"email_verified"`
		Name              string `json:"name"`
		PreferredUsername string `json:"preferred_username"`
	}
	if err := idToken.Claims(&claims); err != nil {
		return "", "", fmt.Errorf("解析 claims 失败: %w", err)
	}

	username := ""
	if claims.Email != "" {
		if !claims.EmailVerified {
			return "", "", errors.New("OIDC 邮箱未验证")
		}
		username = claims.Email
	} else if claims.PreferredUsername != "" {
		username = claims.PreferredUsername
	} else {
		username = idToken.Subject
	}

	if len(s.allowedUsers) > 0 {
		if !s.isUserAllowed(username, claims.Email, claims.PreferredUsername, idToken.Subject) {
			return "", "", errors.New("当前账号无权登录本系统")
		}
	}

	nickname := claims.Name
	if nickname == "" {
		nickname = username
	}

	s.logger.Info("OIDC 认证成功",
		zap.String("username", username),
		zap.String("subject", idToken.Subject))

	return username, nickname, nil
}

func (s *OIDCService) isUserAllowed(candidates ...string) bool {
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if _, ok := s.allowedUsers[strings.ToLower(strings.TrimSpace(c))]; ok {
			return true
		}
	}
	return false
}

func (s *OIDCService) generateRandomToken(numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (s *OIDCService) storeState(state string, entry oidcPendingState) bool {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()

	s.cleanExpiredStatesLocked(time.Now())
	if len(s.stateStore) >= oidcMaxPendingStates {
		return false
	}
	s.stateStore[state] = entry
	return true
}

func (s *OIDCService) consumeState(state string) (oidcPendingState, bool) {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()

	entry, exists := s.stateStore[state]
	if !exists {
		return oidcPendingState{}, false
	}
	delete(s.stateStore, state)
	if time.Now().After(entry.expiresAt) {
		return oidcPendingState{}, false
	}
	return entry, true
}

func (s *OIDCService) cleanExpiredStatesLocked(now time.Time) {
	for state, entry := range s.stateStore {
		if now.After(entry.expiresAt) {
			delete(s.stateStore, state)
		}
	}
}
