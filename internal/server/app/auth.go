package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/mgfan1/gophkeeper/internal/domain"
)

// Auth - сценарии регистрации и входа.
type Auth struct {
	users  Users
	hasher Hasher
	tokens Tokens
	clock  Clock
}

// NewAuth создаёт сценарии регистрации и входа.
func NewAuth(users Users, hasher Hasher, tokens Tokens, clock Clock) *Auth {
	return &Auth{users: users, hasher: hasher, tokens: tokens, clock: clock}
}

// Register создаёт пользователя и выдаёт токен, повтор с тем же ключом выдаёт токен уже созданному пользователю.
func (a *Auth) Register(ctx context.Context, login string, key []byte) (domain.Token, error) {
	hash, err := a.hasher.Hash(ctx, key)
	if err != nil {
		return domain.Token{}, fmt.Errorf("register: %w", err)
	}
	user := domain.User{ID: domain.NewUserID(), Login: login, AuthHash: hash, CreatedAt: a.clock.Now()}
	err = a.users.CreateUser(ctx, user)
	if errors.Is(err, domain.ErrAlreadyExists) {
		return a.repeatRegister(ctx, login, key)
	}
	if err != nil {
		return domain.Token{}, fmt.Errorf("register: %w", err)
	}
	token, err := a.tokens.Issue(user.ID, user.CreatedAt)
	if err != nil {
		return domain.Token{}, fmt.Errorf("register: %w", err)
	}
	return token, nil
}

func (a *Auth) repeatRegister(ctx context.Context, login string, key []byte) (domain.Token, error) {
	user, err := a.users.UserByLogin(ctx, login)
	if err != nil {
		return domain.Token{}, fmt.Errorf("register: %w", err)
	}
	err = a.hasher.Compare(ctx, user.AuthHash, key)
	if errors.Is(err, domain.ErrBadCredentials) {
		return domain.Token{}, fmt.Errorf("register: login=%s: %w", login, domain.ErrAlreadyExists)
	}
	if err != nil {
		return domain.Token{}, fmt.Errorf("register: %w", err)
	}
	token, err := a.tokens.Issue(user.ID, a.clock.Now())
	if err != nil {
		return domain.Token{}, fmt.Errorf("register: %w", err)
	}
	return token, nil
}

// Login проверяет ключ входа и выдаёт новый токен, неизвестный логин и неверный ключ дают domain.ErrBadCredentials.
func (a *Auth) Login(ctx context.Context, login string, key []byte) (domain.Token, error) {
	user, err := a.users.UserByLogin(ctx, login)
	if errors.Is(err, domain.ErrNotFound) {
		if err := a.hasher.CompareDummy(ctx, key); err != nil && !errors.Is(err, domain.ErrBadCredentials) {
			return domain.Token{}, fmt.Errorf("login: %w", err)
		}
		return domain.Token{}, fmt.Errorf("login: %w", domain.ErrBadCredentials)
	}
	if err != nil {
		return domain.Token{}, fmt.Errorf("login: %w", err)
	}
	if err := a.hasher.Compare(ctx, user.AuthHash, key); err != nil {
		return domain.Token{}, fmt.Errorf("login: %w", err)
	}
	token, err := a.tokens.Issue(user.ID, a.clock.Now())
	if err != nil {
		return domain.Token{}, fmt.Errorf("login: %w", err)
	}
	return token, nil
}
