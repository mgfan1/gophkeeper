package e2e

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gkclient "github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/crypto"
	"github.com/mgfan1/gophkeeper/internal/pgtest"
	"github.com/mgfan1/gophkeeper/internal/session"
	"github.com/mgfan1/gophkeeper/internal/tui"
)

func pressKeys(t *testing.T, m tea.Model, keys ...string) tea.Model {
	t.Helper()

	special := map[string]tea.KeyType{"enter": tea.KeyEnter, "tab": tea.KeyTab, "ctrl+s": tea.KeyCtrlS}
	for _, k := range keys {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		if typ, ok := special[k]; ok {
			msg = tea.KeyMsg{Type: typ}
		}
		var cmd tea.Cmd
		m, cmd = m.Update(msg)
		for cmd != nil {
			m, cmd = m.Update(cmd())
		}
	}
	return m
}

func TestTUIRecordInCLI(t *testing.T) {
	srv := launch(t, pgtest.DSN(t))
	d := newDevice(t, srv)
	store := session.NewStore(d.home)
	sess, err := store.Load()
	require.NoError(t, err)
	c, err := gkclient.New(srv.addr, d.ca, 10*time.Second)
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Close() })

	m := tea.Model(tui.New(tui.Deps{
		Ctx: t.Context(), Client: c, Store: store, Server: srv.addr, Now: time.Now,
		Derive: func(password []byte, login string) (crypto.Keys, error) {
			return crypto.DeriveKeys(password, login, crypto.DefaultKDFParams)
		},
	}, &sess))
	m = pressKeys(t, m, filePassword, "enter")
	require.Contains(t, m.View(), "записей нет", m.View())
	m = pressKeys(t, m, "a", "c", "зарплатная", "tab", "4111 1111 1111 1111", "tab", "IVAN PETROV", "tab", "12/29",
		"tab", "123", "ctrl+s")
	require.Contains(t, m.View(), "запись сохранена", m.View())

	list := d.ok(filePassword+"\n", "list", "-type", "card")
	lines := strings.Split(strings.TrimSpace(list), "\n")
	require.Len(t, lines, 2)
	shown := d.ok(filePassword+"\n", "show", strings.Fields(lines[1])[0])
	assert.Contains(t, shown, "название: зарплатная")
	assert.Contains(t, shown, "держатель: IVAN PETROV")
	assert.Contains(t, shown, "номер: **** 1111")
}
