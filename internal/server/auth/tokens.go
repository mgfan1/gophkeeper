package auth

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/mgfan1/gophkeeper/internal/domain"
)

const (
	issuer       = "gophkeeper"
	tokenTTL     = 24 * time.Hour
	minSecretLen = 32
)

// Tokens выдаёт и проверяет токены JWT HS256 с полями sub, iss и exp.
type Tokens struct {
	secret []byte
}

// NewTokens создаёт выдачу токенов, секрет короче 32 байт даёт ошибку.
func NewTokens(secret []byte) (*Tokens, error) {
	if len(secret) < minSecretLen {
		return nil, errors.New("секрет JWT короче 32 байт")
	}
	return &Tokens{secret: secret}, nil
}

// Issue выдаёт токен пользователя userID, который действует 24 часа от now.
func (t *Tokens) Issue(userID domain.UserID, now time.Time) (domain.Token, error) {
	expires := jwt.NewNumericDate(now.Add(tokenTTL))
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{
		Subject:   string(userID),
		Issuer:    issuer,
		ExpiresAt: expires,
	})
	signed, err := token.SignedString(t.secret)
	if err != nil {
		return domain.Token{}, fmt.Errorf("sign token: %w", err)
	}
	return domain.Token{Value: signed, ExpiresAt: expires.Time}, nil
}

// Verify проверяет подпись, издателя и срок токена и возвращает id пользователя из sub.
func (t *Tokens) Verify(token string) (domain.UserID, error) {
	var claims jwt.RegisteredClaims
	_, err := jwt.ParseWithClaims(token, &claims, func(*jwt.Token) (any, error) { return t.secret, nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(issuer),
		jwt.WithExpirationRequired(),
	)
	if err != nil {
		return "", fmt.Errorf("verify token: %w", err)
	}
	id, err := domain.ParseUserID(claims.Subject)
	if err != nil {
		return "", fmt.Errorf("verify token: %w", err)
	}
	return id, nil
}
