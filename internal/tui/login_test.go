package tui

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

var _ Client = (*client.Client)(nil)

func TestLoginWithSession(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	m := h.loggedIn(loginItem(idA, "почта", 1))

	assert.Equal(t, 1, h.derives)
	assert.Contains(t, m.View(), "почта")
	assert.NotEmpty(t, m.keys.RecordKey)
}

func TestWrongPassword(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	m := New(h.deps(), h.session(testServer))
	m, _ = press(t, m, "не тот пароль")
	m, cmd := press(t, m, "enter")
	m = settle(t, m, cmd)

	assert.Equal(t, screenLogin, m.screen)
	assert.Contains(t, m.View(), "неверный мастер-пароль")
	assert.Empty(t, m.keys.RecordKey)
}

func TestPasswordFieldCleared(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.client.EXPECT().SetToken("token").Once()
	h.expectList()
	m := New(h.deps(), h.session(testServer))
	m, _ = press(t, m, testPassword)
	require.Equal(t, testPassword, m.login.password.Value())

	m, cmd := press(t, m, "enter")
	assert.Empty(t, m.login.password.Value(), "поле очищено сразу после ввода")
	m = settle(t, m, cmd)

	assert.Empty(t, m.login.password.Value())
	assert.NotEmpty(t, m.keys.AuthKey)
	assert.NotContains(t, m.View(), testPassword)
}

func TestLoginOnOtherServer(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	grant := client.Grant{Token: "new-token", ExpiresAt: testNow.Add(24 * time.Hour)}
	h.client.EXPECT().Login(mock.Anything, "alice", h.keys().AuthKey).Return(grant, nil).Once()
	h.client.EXPECT().SetToken("new-token").Once()
	h.expectList()

	m := New(h.deps(), h.session("other:3200"))
	assert.Contains(t, m.View(), "логин: ")
	m, _ = press(t, m, "Alice", "tab", testPassword)
	m, cmd := press(t, m, "enter")
	m = settle(t, m, cmd)

	require.Equal(t, screenList, m.screen, m.View())
	saved, err := h.store.Load()
	require.NoError(t, err)
	assert.Equal(t, testServer, saved.Server)
	assert.Equal(t, "new-token", saved.Token)
}

func TestLoginRejected(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.client.EXPECT().Login(mock.Anything, "alice", mock.Anything).Return(client.Grant{}, client.ErrBadCredentials).Once()

	m := New(h.deps(), nil)
	m, _ = press(t, m, "alice", "enter", "wrong password")
	m, cmd := press(t, m, "enter")
	m = settle(t, m, cmd)

	assert.Equal(t, screenLogin, m.screen)
	assert.Contains(t, m.View(), "неверный логин или мастер-пароль")

	m, _ = press(t, m, "enter")
	assert.Contains(t, m.View(), "введите мастер-пароль")
}

func TestTokenExpiredDuringSession(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	keys := h.keys()
	h.client.EXPECT().SetToken("token").Once()
	h.client.EXPECT().ListRecords(mock.Anything, keys.RecordKey, vault.Type("")).Return(failing(client.ErrSessionInvalid)).Once()
	grant := client.Grant{Token: "new-token", ExpiresAt: testNow.Add(24 * time.Hour)}
	h.client.EXPECT().Login(mock.Anything, "alice", keys.AuthKey).Return(grant, nil).Once()
	h.client.EXPECT().SetToken("new-token").Once()
	h.expectList(loginItem(idA, "почта", 1))

	m := New(h.deps(), h.session(testServer))
	m, _ = press(t, m, testPassword)
	m, cmd := press(t, m, "enter")
	m = settle(t, m, cmd)

	assert.Contains(t, m.View(), "почта")
	assert.Equal(t, 1, h.derives, "пароль заново не спрашивается")
	assert.Equal(t, "new-token", m.sess.Token)
}

func TestExpiredSessionRelogsBeforeCall(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	keys := h.keys()
	sess := h.session(testServer)
	sess.ExpiresAt = testNow.Add(-time.Minute)
	grant := client.Grant{Token: "new-token", ExpiresAt: testNow.Add(24 * time.Hour)}
	h.client.EXPECT().Login(mock.Anything, "alice", keys.AuthKey).Return(grant, nil).Once()
	h.client.EXPECT().SetToken("new-token").Once()
	h.expectList()

	m := New(h.deps(), sess)
	m, _ = press(t, m, testPassword)
	m, cmd := press(t, m, "enter")
	m = settle(t, m, cmd)

	assert.Equal(t, screenList, m.screen)
	assert.Contains(t, m.View(), "записей нет")
}
