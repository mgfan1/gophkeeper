package tui

import (
	"iter"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/crypto"
	"github.com/mgfan1/gophkeeper/internal/session"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

const (
	testPassword = "correct horse 1"
	testServer   = "localhost:3200"
	idA          = "3f2a9c10-5b7e-4d21-9a0c-1e2f3a4b5c6d"
	idB          = "3f2a0d44-8e1a-4c3b-b2d9-7a6f5e4d3c2b"
	idC          = "7c1e5d20-1a2b-4c3d-8e9f-0a1b2c3d4e5f"
)

var (
	testKDF = crypto.KDFParams{Time: 1, Memory: 1024, Threads: 1}
	testNow = time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
)

type harness struct {
	t       *testing.T
	client  *mockClient
	store   *session.Store
	now     time.Time
	derives int
}

func newHarness(t *testing.T) *harness {
	t.Helper()

	return &harness{t: t, client: newMockClient(t), store: session.NewStore(t.TempDir()), now: testNow}
}

func (h *harness) deps() Deps {
	return Deps{
		Ctx: h.t.Context(), Client: h.client, Store: h.store, Server: testServer,
		Now: func() time.Time { return h.now },
		Derive: func(password []byte, login string) (crypto.Keys, error) {
			h.derives++
			return crypto.DeriveKeys(password, login, testKDF)
		},
	}
}

func (h *harness) keys() crypto.Keys {
	h.t.Helper()

	keys, err := crypto.DeriveKeys([]byte(testPassword), "alice", testKDF)
	require.NoError(h.t, err)
	return keys
}

func (h *harness) session(server string) *session.Session {
	return &session.Session{
		Server: server, Login: "alice", Token: "token", ExpiresAt: testNow.Add(time.Hour), Verifier: h.keys().Verifier,
	}
}

func itemsOf(items ...client.Item) iter.Seq2[client.Item, error] {
	return func(yield func(client.Item, error) bool) {
		for _, item := range items {
			if !yield(item, nil) {
				return
			}
		}
	}
}

func failing(err error) iter.Seq2[client.Item, error] {
	return func(yield func(client.Item, error) bool) { yield(client.Item{}, err) }
}

func keyMsg(k string) tea.KeyMsg {
	special := map[string]tea.KeyType{
		"enter": tea.KeyEnter, "esc": tea.KeyEsc, "tab": tea.KeyTab, "shift+tab": tea.KeyShiftTab,
		"down": tea.KeyDown, "up": tea.KeyUp, "ctrl+c": tea.KeyCtrlC, "ctrl+s": tea.KeyCtrlS,
	}
	if t, ok := special[k]; ok {
		return tea.KeyMsg{Type: t}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
}

func step(t *testing.T, m Model, msg tea.Msg) (Model, tea.Cmd) {
	t.Helper()

	next, cmd := m.Update(msg)
	model, ok := next.(Model)
	require.True(t, ok)
	return model, cmd
}

func press(t *testing.T, m Model, keys ...string) (Model, tea.Cmd) {
	t.Helper()

	var cmd tea.Cmd
	for _, k := range keys {
		m, cmd = step(t, m, keyMsg(k))
	}
	return m, cmd
}

func settle(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()

	for cmd != nil {
		m, cmd = step(t, m, cmd())
	}
	return m
}

func requireQuit(t *testing.T, cmd tea.Cmd) {
	t.Helper()

	require.NotNil(t, cmd)
	require.IsType(t, tea.QuitMsg{}, cmd())
}

func loginItem(id, name string, version int64) client.Item {
	return client.Item{
		ID: id, Type: vault.TypeLogin, Version: version, UpdatedAt: testNow,
		Record: vault.Record{
			Type: vault.TypeLogin, Name: name,
			Login: &vault.Login{Username: "alice", Password: "s3cret-pass", URL: "https://mail.example.com"},
		},
	}
}

func cardItem(id string) client.Item {
	return client.Item{
		ID: id, Type: vault.TypeCard, Version: 1, UpdatedAt: testNow,
		Record: vault.Record{
			Type: vault.TypeCard, Name: "зарплатная",
			Card: &vault.Card{Number: "4111111111111111", Holder: "IVAN PETROV", Expiry: "12/29", CVV: "123"},
		},
	}
}

func otpItem(id string) client.Item {
	return client.Item{
		ID: id, Type: vault.TypeOTP, Version: 1, UpdatedAt: testNow,
		Record: vault.Record{
			Type: vault.TypeOTP, Name: "второй фактор",
			OTP: &vault.OTP{Secret: rfcKey, Digits: 8, Period: 30, Algorithm: "SHA1"},
		},
	}
}

const (
	rfcKey     = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	exampleKey = "JBSWY3DPEHPK3PXP"
)

func (h *harness) loggedIn(items ...client.Item) Model {
	h.t.Helper()

	h.client.EXPECT().SetToken("token").Once()
	h.client.EXPECT().ListRecords(mock.Anything, h.keys().RecordKey, vault.Type("")).Return(itemsOf(items...)).Once()
	m := New(h.deps(), h.session(testServer))
	m, _ = press(h.t, m, testPassword)
	m, cmd := press(h.t, m, "enter")
	m = settle(h.t, m, cmd)
	require.Equal(h.t, screenList, m.screen, m.View())
	return m
}

func (h *harness) expectList(items ...client.Item) {
	h.client.EXPECT().ListRecords(mock.Anything, mock.Anything, vault.Type("")).Return(itemsOf(items...)).Once()
}
