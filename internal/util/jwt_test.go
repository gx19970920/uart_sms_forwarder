package util

import (
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestJWTRoundTripAndHardening(t *testing.T) {
	secret := "0123456789abcdef0123456789abcdef"
	tokenStr, exp, err := GenerateToken("admin", secret, 1)
	if err != nil {
		t.Fatalf("GenerateToken error: %v", err)
	}
	if exp <= time.Now().UnixMilli() {
		t.Fatalf("expected future exp")
	}
	claims, err := VerifyToken(tokenStr, secret)
	if err != nil {
		t.Fatalf("VerifyToken error: %v", err)
	}
	if claims.Username != "admin" || claims.Issuer != JWTIssuer {
		t.Fatalf("unexpected claims: %#v", claims)
	}

	// Reject HS512 even with same secret.
	hs512 := jwt.NewWithClaims(jwt.SigningMethodHS512, CustomClaims{
		Username: "admin",
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
			Issuer:    JWTIssuer,
		},
	})
	hs512Str, _ := hs512.SignedString([]byte(secret))
	if _, err := VerifyToken(hs512Str, secret); err == nil {
		t.Fatalf("expected HS512 token to be rejected")
	}

	// Reject token without exp.
	noExp := jwt.NewWithClaims(jwt.SigningMethodHS256, CustomClaims{
		Username:         "admin",
		RegisteredClaims: jwt.RegisteredClaims{Issuer: JWTIssuer},
	})
	noExpStr, _ := noExp.SignedString([]byte(secret))
	if _, err := VerifyToken(noExpStr, secret); err == nil {
		t.Fatalf("expected token without exp to be rejected")
	}

	// Reject wrong issuer.
	wrongIss := jwt.NewWithClaims(jwt.SigningMethodHS256, CustomClaims{
		Username: "admin",
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
			Issuer:    "pika",
		},
	})
	wrongIssStr, _ := wrongIss.SignedString([]byte(secret))
	if _, err := VerifyToken(wrongIssStr, secret); err == nil {
		t.Fatalf("expected wrong issuer token to be rejected")
	}
}
