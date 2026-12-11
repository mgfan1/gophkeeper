package domain

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"
)

// UserID - id пользователя: UUID версии 4 в канонической форме из 36 символов в нижнем регистре.
type UserID string

// User - пользователь сервера.
type User struct {
	// ID - случайный id пользователя.
	ID UserID
	// Login - логин в канонической форме.
	Login string
	// AuthHash - bcrypt-хеш ключа входа.
	AuthHash []byte
	// CreatedAt - время регистрации.
	CreatedAt time.Time
}

// Token - токен сессии и время, после которого он недействителен.
type Token struct {
	// Value - подписанный токен.
	Value string
	// ExpiresAt - время истечения токена.
	ExpiresAt time.Time
}

// NewUserID создаёт случайный id пользователя версии 4.
func NewUserID() UserID {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return UserID(formatUUID(b))
}

// ParseUserID принимает id только в канонической форме UUID в нижнем регистре.
func ParseUserID(s string) (UserID, error) {
	if !isCanonicalUUID(s) {
		return "", fmt.Errorf("%w: id пользователя не UUID в канонической форме", ErrInvalidArgument)
	}
	return UserID(s), nil
}

func formatUUID(b [16]byte) string {
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

func isCanonicalUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
				return false
			}
		}
	}
	return true
}

type userIDKey struct{}

// ContextWithUserID возвращает дочерний контекст с id пользователя вызова.
func ContextWithUserID(ctx context.Context, id UserID) context.Context {
	return context.WithValue(ctx, userIDKey{}, id)
}

// UserIDFromContext возвращает id пользователя вызова, если он есть в контексте.
func UserIDFromContext(ctx context.Context) (UserID, bool) {
	id, ok := ctx.Value(userIDKey{}).(UserID)
	return id, ok
}
