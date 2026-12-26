package util

import (
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const JWTIssuer = "uart_sms_forwarder"

// CustomClaims JWT 自定义声明
type CustomClaims struct {
	UserID   string `json:"userId,omitempty"`
	Username string `json:"username"`
	jwt.RegisteredClaims
}

// GenerateToken 生成 JWT token（HS256，包含标准签发者与过期声明）
func GenerateToken(username string, secret string, expiresHours int) (string, int64, error) {
	if expiresHours <= 0 {
		expiresHours = 168
	}
	now := time.Now()
	expiresAt := now.Add(time.Duration(expiresHours) * time.Hour)

	claims := CustomClaims{
		UserID:   username,
		Username: username,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(expiresAt),
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			Issuer:    JWTIssuer,
			Subject:   username,
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	tokenString, err := token.SignedString([]byte(secret))
	if err != nil {
		return "", 0, err
	}

	return tokenString, expiresAt.UnixMilli(), nil
}

// VerifyToken 严格验证并解析 token（仅允许 HS256、强制存在 exp、校验 iss）
func VerifyToken(tokenString string, secret string) (*CustomClaims, error) {
	token, err := jwt.ParseWithClaims(
		tokenString,
		&CustomClaims{},
		func(token *jwt.Token) (interface{}, error) {
			if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
				return nil, errors.New("无效的签名方法")
			}
			return []byte(secret), nil
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithExpirationRequired(),
		jwt.WithIssuer(JWTIssuer),
	)
	if err != nil {
		return nil, err
	}

	if claims, ok := token.Claims.(*CustomClaims); ok && token.Valid {
		return claims, nil
	}

	return nil, errors.New("无效的 token")
}
