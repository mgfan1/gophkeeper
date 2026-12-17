package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"

	"github.com/mgfan1/gophkeeper/internal/account"
	"github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/crypto"
	"github.com/mgfan1/gophkeeper/internal/session"
)

func (a *app) registerCommand() *command {
	return &command{
		name:    "register",
		summary: "регистрация владельца и вход",
		help: "Мастер-пароль спрашивается дважды и на сервер не уходит: из него выводятся ключи шифрования.\n" +
			"Внимание: забытый мастер-пароль восстановить нельзя, без него записи не открыть.",
		setup: func(fs *flag.FlagSet) action {
			login := fs.String("login", "", "логин: от 3 до 64 символов a-z, 0-9, точка, подчёркивание или дефис")
			return func(ctx context.Context, args []string) error {
				canonical, err := loginArg(*login, args)
				if err != nil {
					return err
				}
				cfg, err := a.settings()
				if err != nil {
					return err
				}
				password, err := a.in.secret(ctx, "Мастер-пароль: ")
				if err != nil {
					return err
				}
				repeat, err := a.in.secret(ctx, "Повторите мастер-пароль: ")
				if err != nil {
					clear(password)
					return err
				}
				same := bytes.Equal(password, repeat)
				clear(repeat)
				if !same {
					clear(password)
					return errors.New("пароли не совпадают")
				}
				keys, err := a.deriveKeys(password, canonical)
				if err != nil {
					return err
				}

				err = a.signIn(cfg, canonical, keys, func(c Client) (client.Grant, error) {
					return c.Register(ctx, canonical, keys.AuthKey)
				})
				if err != nil {
					return err
				}
				fmt.Fprintf(a.stderr, "владелец %s зарегистрирован, вход выполнен\n", canonical)
				return nil
			}
		},
	}
}

func (a *app) loginCommand() *command {
	return &command{
		name:    "login",
		summary: "вход на этом устройстве",
		setup: func(fs *flag.FlagSet) action {
			login := fs.String("login", "", "логин, указанный при регистрации")
			return func(ctx context.Context, args []string) error {
				canonical, err := loginArg(*login, args)
				if err != nil {
					return err
				}
				cfg, err := a.settings()
				if err != nil {
					return err
				}
				password, err := a.in.secret(ctx, "Мастер-пароль: ")
				if err != nil {
					return err
				}
				keys, err := a.deriveKeys(password, canonical)
				if err != nil {
					return err
				}

				err = a.signIn(cfg, canonical, keys, func(c Client) (client.Grant, error) {
					return c.Login(ctx, canonical, keys.AuthKey)
				})
				if err != nil {
					return err
				}
				fmt.Fprintf(a.stderr, "вход выполнен: %s\n", canonical)
				return nil
			}
		},
	}
}

func (a *app) logoutCommand() *command {
	return &command{
		name:    "logout",
		summary: "выход на этом устройстве: удаляет файл сессии, токен действует до своего срока",
		setup: func(*flag.FlagSet) action {
			return func(_ context.Context, args []string) error {
				if len(args) > 0 {
					return usageErrorf("лишний аргумент %q", args[0])
				}
				store, err := a.store()
				if err != nil {
					return err
				}
				if err := store.Delete(); err != nil {
					return err
				}
				fmt.Fprintln(a.stderr, "выход выполнен")
				return nil
			}
		},
	}
}

func (a *app) signIn(cfg settings, login string, keys crypto.Keys, call func(Client) (client.Grant, error)) error {
	store, err := a.store()
	if err != nil {
		return err
	}
	c, err := a.deps.newClient(cfg.server, cfg.ca, cfg.timeout)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	grant, err := call(c)
	if err != nil {
		return err
	}
	return store.Save(session.Session{
		Server: cfg.server, Login: login, Token: grant.Token, ExpiresAt: grant.ExpiresAt, Verifier: keys.Verifier,
	})
}

func loginArg(login string, args []string) (string, error) {
	if len(args) > 0 {
		return "", usageErrorf("лишний аргумент %q", args[0])
	}
	if login == "" {
		return "", usageErrorf("укажите -login")
	}
	canonical, err := account.Canonical(login)
	if err != nil {
		return "", usageErrorf("%v", err)
	}
	return canonical, nil
}
