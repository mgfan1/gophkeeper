package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mgfan1/gophkeeper/internal/domain"
)

// Storage хранит пользователей и записи сервера в PostgreSQL.
type Storage struct {
	pool *pgxpool.Pool
}

// New создаёт хранилище поверх пула pool.
func New(pool *pgxpool.Pool) *Storage {
	return &Storage{pool: pool}
}

// CreateUser сохраняет пользователя, занятый логин даёт domain.ErrAlreadyExists.
func (s *Storage) CreateUser(ctx context.Context, user domain.User) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO users (id, login, auth_hash, created_at) VALUES ($1, $2, $3, $4)`,
		string(user.ID), user.Login, user.AuthHash, user.CreatedAt)
	if err != nil {
		kind, err := classify(ctx, err)
		if kind == kindUnique {
			return fmt.Errorf("create user: login=%s: %w", user.Login, domain.ErrAlreadyExists)
		}
		return fmt.Errorf("create user: %w", err)
	}
	return nil
}

// UserByLogin возвращает пользователя по логину, неизвестный логин даёт domain.ErrNotFound.
func (s *Storage) UserByLogin(ctx context.Context, login string) (domain.User, error) {
	var user domain.User
	var id string
	err := s.pool.QueryRow(ctx,
		`SELECT id, login, auth_hash, created_at FROM users WHERE login = $1`, login,
	).Scan(&id, &user.Login, &user.AuthHash, &user.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.User{}, fmt.Errorf("user by login: %w", domain.ErrNotFound)
	}
	if err != nil {
		_, err = classify(ctx, err)
		return domain.User{}, fmt.Errorf("user by login: %w", err)
	}
	user.ID = domain.UserID(id)
	return user, nil
}
