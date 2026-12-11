package app

import (
	"context"
	"time"

	"github.com/mgfan1/gophkeeper/internal/domain"
)

// Users - хранилище пользователей.
type Users interface {
	// CreateUser сохраняет пользователя, занятый логин даёт domain.ErrAlreadyExists.
	CreateUser(ctx context.Context, user domain.User) error
	// UserByLogin возвращает пользователя по логину, неизвестный логин даёт domain.ErrNotFound.
	UserByLogin(ctx context.Context, login string) (domain.User, error)
}

// Hasher - хеширование и сверка ключа входа.
type Hasher interface {
	// Hash возвращает хеш ключа входа.
	Hash(ctx context.Context, key []byte) ([]byte, error)
	// Compare сверяет ключ с хешем, несовпадение даёт domain.ErrBadCredentials.
	Compare(ctx context.Context, hash, key []byte) error
	// CompareDummy сверяет ключ с фиктивным хешем и даёт domain.ErrBadCredentials.
	CompareDummy(ctx context.Context, key []byte) error
}

// Tokens - выдача токенов сессии.
type Tokens interface {
	// Issue выдаёт токен пользователя userID, отсчёт срока идёт от now.
	Issue(userID domain.UserID, now time.Time) (domain.Token, error)
}

// Clock - источник текущего времени.
type Clock interface {
	// Now возвращает текущее время.
	Now() time.Time
}
