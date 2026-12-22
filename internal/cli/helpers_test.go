package cli

import (
	"bytes"
	"context"
	"iter"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/require"

	"github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/crypto"
	"github.com/mgfan1/gophkeeper/internal/session"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

const (
	testPassword = "correct horse 1"
	testServer   = "localhost:3200"
)

var (
	testKDF = crypto.KDFParams{Time: 1, Memory: 1024, Threads: 1}
	testNow = time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	testLoc = time.FixedZone("UTC+7", 7*60*60)
)

type harness struct {
	t       *testing.T
	client  *mockClient
	env     map[string]string
	now     time.Time
	term    *terminal
	runTUI  func(ctx context.Context, m tea.Model) error
	dials   []string
	ca      string
	timeout time.Duration
	stdout  bytes.Buffer
	stderr  bytes.Buffer
}

func newHarness(t *testing.T) *harness {
	t.Helper()

	h := &harness{
		t:      t,
		client: newMockClient(t),
		env:    map[string]string{session.EnvHome: t.TempDir()},
		now:    testNow,
	}
	h.client.EXPECT().Close().Return(nil).Maybe()
	return h
}

func (h *harness) deps() deps {
	return deps{
		newClient: func(addr, caFile string, timeout time.Duration) (Client, error) {
			h.dials = append(h.dials, addr)
			h.ca, h.timeout = caFile, timeout
			return h.client, nil
		},
		lookupEnv: func(key string) (string, bool) {
			v, ok := h.env[key]
			return v, ok
		},
		now:    func() time.Time { return h.now },
		loc:    testLoc,
		kdf:    testKDF,
		term:   h.term,
		runTUI: h.runTUI,
	}
}

func (h *harness) run(stdin string, args ...string) int {
	return h.runCtx(h.t.Context(), stdin, args...)
}

func (h *harness) runCtx(ctx context.Context, stdin string, args ...string) int {
	h.stdout.Reset()
	h.stderr.Reset()
	return newApp(strings.NewReader(stdin), &h.stdout, &h.stderr, h.deps()).run(ctx, args)
}

func (h *harness) store() *session.Store {
	return session.NewStore(h.env[session.EnvHome])
}

func (h *harness) sessionPath() string {
	return filepath.Join(h.env[session.EnvHome], session.FileName)
}

func (h *harness) keys() crypto.Keys {
	h.t.Helper()

	keys, err := crypto.DeriveKeys([]byte(testPassword), "alice", testKDF)
	require.NoError(h.t, err)
	return keys
}

func (h *harness) openSession(token string, expires time.Time) crypto.Keys {
	h.t.Helper()

	keys := h.keys()
	require.NoError(h.t, h.store().Save(session.Session{
		Server: testServer, Login: "alice", Token: token, ExpiresAt: expires, Verifier: keys.Verifier,
	}))
	return keys
}

func (h *harness) loggedIn() crypto.Keys {
	h.t.Helper()

	keys := h.openSession("token", testNow.Add(time.Hour))
	h.client.EXPECT().SetToken("token").Maybe()
	return keys
}

func itemsOf(items []client.Item, err error) iter.Seq2[client.Item, error] {
	return func(yield func(client.Item, error) bool) {
		for _, item := range items {
			if !yield(item, nil) {
				return
			}
		}
		if err != nil {
			yield(client.Item{}, err)
		}
	}
}

func loginItem(id, name string) client.Item {
	return client.Item{
		ID: id, Type: vault.TypeLogin, Version: 2, UpdatedAt: testNow,
		Record: vault.Record{
			Type: vault.TypeLogin, Name: name, Note: "заметка",
			Login: &vault.Login{Username: "alice", Password: "hunter22", URL: "https://mail.example.com"},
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
