package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/crypto"
	"github.com/mgfan1/gophkeeper/internal/session"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

const idPrefixLen = 8

var errPasswordNotUTF8 = errors.New("мастер-пароль не в UTF-8, введите его в терминале")

type vaultSession struct {
	client   Client
	keys     crypto.Keys
	sess     session.Session
	store    *session.Store
	now      func() time.Time
	relogged bool
}

func (a *app) store() (*session.Store, error) {
	dir, err := session.Dir(a.getenv)
	if err != nil {
		return nil, err
	}
	return session.NewStore(dir), nil
}

func (a *app) deriveKeys(password []byte, login string) (crypto.Keys, error) {
	defer clear(password)
	keys, err := crypto.DeriveKeys(password, login, a.deps.kdf)
	if errors.Is(err, crypto.ErrPasswordNotUTF8) {
		return crypto.Keys{}, errPasswordNotUTF8
	}
	return keys, err
}

func (a *app) openVault(ctx context.Context) (*vaultSession, error) {
	cfg, err := a.settings()
	if err != nil {
		return nil, err
	}
	store, err := a.store()
	if err != nil {
		return nil, err
	}
	sess, err := store.Load()
	if err != nil {
		return nil, err
	}
	if sess.Server != cfg.server {
		return nil, fmt.Errorf("сессия открыта для сервера %s, выполните gophkeeper login", sess.Server)
	}
	password, err := a.in.secret(ctx, "Мастер-пароль: ")
	if err != nil {
		return nil, err
	}
	keys, err := a.deriveKeys(password, sess.Login)
	if err != nil {
		return nil, err
	}
	if err := keys.CheckVerifier(sess.Verifier); err != nil {
		return nil, err
	}

	c, err := a.deps.newClient(cfg.server, cfg.ca, cfg.timeout)
	if err != nil {
		return nil, err
	}
	v := &vaultSession{client: c, keys: keys, sess: sess, store: store, now: a.deps.now}
	if !v.expired() {
		c.SetToken(sess.Token)
		return v, nil
	}
	if err := v.relogin(ctx); err != nil {
		_ = c.Close()
		return nil, err
	}
	return v, nil
}

func (v *vaultSession) close() {
	_ = v.client.Close()
}

func (v *vaultSession) expired() bool {
	return !v.now().Before(v.sess.ExpiresAt)
}

func (v *vaultSession) relogin(ctx context.Context) error {
	v.relogged = true
	grant, err := v.client.Login(ctx, v.sess.Login, v.keys.AuthKey)
	if errors.Is(err, client.ErrBadCredentials) {
		return client.ErrSessionInvalid
	}
	if err != nil {
		return err
	}
	renewed := v.sess
	renewed.Token, renewed.ExpiresAt = grant.Token, grant.ExpiresAt
	if err := v.store.Renew(v.sess, renewed); err != nil {
		return err
	}
	v.sess = renewed
	v.client.SetToken(grant.Token)
	return nil
}

func (v *vaultSession) do(ctx context.Context, call func() error) error {
	if v.expired() && !v.relogged {
		if err := v.relogin(ctx); err != nil {
			return err
		}
	}
	err := call()
	if !errors.Is(err, client.ErrSessionInvalid) || v.relogged {
		return err
	}
	if err := v.relogin(ctx); err != nil {
		return err
	}
	return call()
}

func (v *vaultSession) list(ctx context.Context, typ vault.Type) ([]client.Item, error) {
	var items []client.Item
	err := v.do(ctx, func() error {
		items = items[:0]
		for item, err := range v.client.ListRecords(ctx, v.keys.RecordKey, typ) {
			if err != nil {
				return err
			}
			items = append(items, item)
		}
		return nil
	})
	return items, err
}

func (v *vaultSession) find(ctx context.Context, id string) (client.Item, error) {
	if vault.ValidItemID(id) {
		var item client.Item
		err := v.do(ctx, func() (err error) {
			item, err = v.client.GetRecord(ctx, v.keys.RecordKey, id)
			return err
		})
		return item, err
	}

	items, err := v.list(ctx, "")
	if err != nil {
		return client.Item{}, err
	}
	var found []client.Item
	for _, item := range items {
		if strings.HasPrefix(item.ID, id) {
			found = append(found, item)
		}
	}
	switch len(found) {
	case 0:
		return client.Item{}, client.ErrNotFound
	case 1:
		return found[0], found[0].Err
	default:
		var b strings.Builder
		fmt.Fprintf(&b, "префикс %s подходит к нескольким записям:", id)
		for _, item := range found {
			fmt.Fprintf(&b, "\n  %s  %s  %s", item.ID[:idPrefixLen], item.Type, itemName(item))
		}
		return client.Item{}, errors.New(b.String())
	}
}

func itemName(item client.Item) string {
	if item.Err != nil {
		return "<не расшифровано>"
	}
	return vault.Line(item.Record.Name)
}

func idArg(args []string) (string, error) {
	if len(args) == 0 {
		return "", usageErrorf("укажите id записи")
	}
	if len(args) > 1 {
		return "", usageErrorf("лишний аргумент %q", args[1])
	}
	id := strings.ToLower(args[0])
	if len(id) < 4 {
		return "", usageErrorf("id короче 4 символов")
	}
	return id, nil
}
