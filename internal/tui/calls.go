package tui

import (
	"context"
	"errors"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/crypto"
	"github.com/mgfan1/gophkeeper/internal/session"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

type caller struct {
	client Client
	keys   crypto.Keys
	sess   session.Session
	store  *session.Store
	now    func() time.Time
}

func (c caller) do(ctx context.Context, call func() error) (*session.Session, error) {
	var renewed *session.Session
	if !c.now().Before(c.sess.ExpiresAt) {
		sess, err := c.relogin(ctx)
		if err != nil {
			return nil, err
		}
		renewed = &sess
	}
	err := call()
	if !errors.Is(err, client.ErrSessionInvalid) || renewed != nil {
		return renewed, err
	}
	sess, err := c.relogin(ctx)
	if err != nil {
		return nil, err
	}
	return &sess, call()
}

func (c caller) relogin(ctx context.Context) (session.Session, error) {
	grant, err := c.client.Login(ctx, c.sess.Login, c.keys.AuthKey)
	if errors.Is(err, client.ErrBadCredentials) {
		return session.Session{}, client.ErrSessionInvalid
	}
	if err != nil {
		return session.Session{}, err
	}
	sess := c.sess
	sess.Token, sess.ExpiresAt = grant.Token, grant.ExpiresAt
	if err := c.store.Renew(c.sess, sess); err != nil {
		return session.Session{}, err
	}
	c.client.SetToken(grant.Token)
	return sess, nil
}

type listMsg struct {
	items []client.Item
	sess  *session.Session
	err   error
}

type savedMsg struct {
	created string
	sess    *session.Session
	err     error
}

type deletedMsg struct {
	id   string
	sess *session.Session
	err  error
}

type fetchPurpose int

const (
	fetchReread fetchPurpose = iota
	fetchOverlay
)

type fetchedMsg struct {
	item    client.Item
	purpose fetchPurpose
	sess    *session.Session
	err     error
}

func (m Model) loadList() tea.Cmd {
	c, ctx := m.caller(), m.deps.Ctx
	return func() tea.Msg {
		var items []client.Item
		sess, err := c.do(ctx, func() error {
			items = items[:0]
			for item, err := range c.client.ListRecords(ctx, c.keys.RecordKey, "") {
				if err != nil {
					return err
				}
				items = append(items, item)
			}
			return nil
		})
		return listMsg{items: items, sess: sess, err: err}
	}
}

func (m Model) create(record vault.Record) tea.Cmd {
	c, ctx := m.caller(), m.deps.Ctx
	return func() tea.Msg {
		var id string
		sess, err := c.do(ctx, func() (err error) {
			id, err = c.client.CreateRecord(ctx, c.keys.RecordKey, record)
			return err
		})
		return savedMsg{created: id, sess: sess, err: err}
	}
}

func (m Model) update(id string, expected int64, record vault.Record) tea.Cmd {
	c, ctx := m.caller(), m.deps.Ctx
	return func() tea.Msg {
		sess, err := c.do(ctx, func() error {
			_, err := c.client.UpdateRecord(ctx, c.keys.RecordKey, id, expected, record)
			return err
		})
		return savedMsg{sess: sess, err: err}
	}
}

func (m Model) remove(id string, expected int64) tea.Cmd {
	c, ctx := m.caller(), m.deps.Ctx
	return func() tea.Msg {
		sess, err := c.do(ctx, func() error { return c.client.DeleteRecord(ctx, id, expected) })
		return deletedMsg{id: id, sess: sess, err: err}
	}
}

func (m Model) fetch(id string, purpose fetchPurpose) tea.Cmd {
	c, ctx := m.caller(), m.deps.Ctx
	return func() tea.Msg {
		var item client.Item
		sess, err := c.do(ctx, func() (err error) {
			item, err = c.client.GetRecord(ctx, c.keys.RecordKey, id)
			return err
		})
		return fetchedMsg{item: item, purpose: purpose, sess: sess, err: err}
	}
}

func (m Model) listLoaded(msg listMsg) (tea.Model, tea.Cmd) {
	m.busy = false
	m.renew(msg.sess)
	if msg.err != nil {
		m.status = errorStyle.Render(msg.err.Error())
		return m, nil
	}
	m.items = msg.items
	m.cursor = min(m.cursor, max(len(m.visible())-1, 0))
	return m, nil
}
