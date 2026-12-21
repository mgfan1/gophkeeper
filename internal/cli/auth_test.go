package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/encoding/charmap"

	"github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/session"
)

var testGrant = client.Grant{Token: "new-token", ExpiresAt: testNow.Add(24 * time.Hour)}

func TestRegisterNewOwner(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	keys := h.keys()
	h.client.EXPECT().Register(mock.Anything, "alice", keys.AuthKey).Return(testGrant, nil)

	code := h.run(testPassword+"\n"+testPassword+"\n", "register", "-login", "Alice")

	require.Equal(t, 0, code, h.stderr.String())
	assert.Empty(t, h.stdout.String())
	assert.Contains(t, h.stderr.String(), "Мастер-пароль: ")
	sess, err := h.store().Load()
	require.NoError(t, err)
	assert.Equal(t, "new-token", sess.Token)
	assert.Equal(t, keys.Verifier, sess.Verifier)
	assert.Equal(t, testServer, sess.Server)
	raw, err := os.ReadFile(h.sessionPath())
	require.NoError(t, err)
	assert.NotContains(t, string(raw), testPassword)
}

func TestRegisterRejectsPassword(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		stdin string
		want  string
	}{
		"короткий мастер-пароль": {"абвгдежзи\nабвгдежзи\n", "мастер-пароль короче 10 символов"},
		"пароли не совпали":      {testPassword + "\n" + testPassword + "x\n", "пароли не совпадают"},
		"ввод закончился":        {testPassword + "\n", "ввод закончился"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t)
			code := h.run(tt.stdin, "register", "-login", "alice")

			assert.Equal(t, 1, code)
			assert.Contains(t, h.stderr.String(), tt.want)
			assert.Empty(t, h.dials)
			assert.NoFileExists(t, h.sessionPath())
		})
	}
}

func TestRegisterLoginTaken(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.openSession("old-token", testNow.Add(time.Hour))
	before, err := os.ReadFile(h.sessionPath())
	require.NoError(t, err)
	h.client.EXPECT().Register(mock.Anything, "alice", mock.Anything).Return(client.Grant{}, client.ErrLoginTaken)

	code := h.run(testPassword+"\n"+testPassword+"\n", "register", "-login", "alice")

	assert.Equal(t, 1, code)
	assert.Contains(t, h.stderr.String(), "логин занят")
	after, err := os.ReadFile(h.sessionPath())
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

func TestRegisterHelp(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	code := h.run("", "register", "-h")

	assert.Equal(t, 0, code)
	assert.Contains(t, h.stdout.String(), "забытый мастер-пароль восстановить нельзя")
}

func TestHelpForEveryCommand(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"register", "login", "logout", "add", "list", "show", "edit", "delete", "download", "otp", "tui", "version"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t)
			require.Equal(t, 0, h.run("", "help", name), h.stderr.String())
			assert.True(t, strings.HasPrefix(h.stdout.String(), "Использование: gophkeeper "+name), h.stdout.String())
		})
	}
}

func TestLogin(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	keys := h.keys()
	h.client.EXPECT().Login(mock.Anything, "alice", keys.AuthKey).Return(testGrant, nil)

	code := h.run(testPassword+"\r\n", "login", "-login", "alice")

	require.Equal(t, 0, code, h.stderr.String())
	assert.Empty(t, h.stdout.String())
	assert.Contains(t, h.stderr.String(), "Мастер-пароль: ")
	sess, err := h.store().Load()
	require.NoError(t, err)
	assert.Equal(t, "new-token", sess.Token)
}

func TestLoginErrors(t *testing.T) {
	t.Parallel()

	t.Run("неверный мастер-пароль", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.client.EXPECT().Login(mock.Anything, "alice", mock.Anything).Return(client.Grant{}, client.ErrBadCredentials)

		assert.Equal(t, 1, h.run(testPassword+"\n", "login", "-login", "alice"))
		assert.Contains(t, h.stderr.String(), "неверный логин или мастер-пароль")
	})

	t.Run("пароль в кодовой странице консоли", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		cp866, err := charmap.CodePage866.NewEncoder().String("Пароль-2026")
		require.NoError(t, err)

		assert.Equal(t, 1, h.run(cp866+"\n", "login", "-login", "alice"))
		assert.Contains(t, h.stderr.String(), "мастер-пароль не в UTF-8, введите его в терминале")
		assert.Empty(t, h.dials)
	})

	t.Run("сбой записи сессии", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		require.NoError(t, os.Mkdir(h.sessionPath(), 0o700))
		h.client.EXPECT().Login(mock.Anything, "alice", mock.Anything).Return(testGrant, nil)

		assert.Equal(t, 1, h.run(testPassword+"\n", "login", "-login", "alice"))
		tmp, err := filepath.Glob(filepath.Join(h.env[session.EnvHome], "session-*.tmp"))
		require.NoError(t, err)
		assert.Empty(t, tmp)
	})

	t.Run("неверный логин", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		assert.Equal(t, 2, h.run("", "login", "-login", "a"))
		assert.Equal(t, 2, h.run("", "login"))
		assert.Equal(t, 2, h.run("", "login", "-login", "alice", "extra"))
	})
}

func TestLogout(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.openSession("token", testNow.Add(time.Hour))

	assert.Equal(t, 0, h.run("", "logout"))
	assert.NoFileExists(t, h.sessionPath())
	assert.Equal(t, 0, h.run("", "logout"))

	assert.Equal(t, 1, h.run(testPassword+"\n", "list"))
	assert.Contains(t, h.stderr.String(), "нет сессии, выполните gophkeeper login")
	assert.Empty(t, h.dials)
}

func TestGlobalSettings(t *testing.T) {
	t.Parallel()

	keys := func(h *harness) {
		h.client.EXPECT().Login(mock.Anything, "alice", mock.Anything).Return(testGrant, nil)
	}

	t.Run("окружение важнее флага", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys(h)
		h.env[envServer] = "vault.local:3200"
		h.env[envCA] = "env-ca.pem"
		h.env[envTimeout] = "5s"

		code := h.run(testPassword+"\n", "-server", "other:3200", "-ca", "flag-ca.pem", "-timeout", "9s",
			"login", "-login", "alice")

		require.Equal(t, 0, code, h.stderr.String())
		assert.Equal(t, []string{"vault.local:3200"}, h.dials)
		assert.Equal(t, "env-ca.pem", h.ca)
		assert.Equal(t, 5*time.Second, h.timeout)
	})

	t.Run("пустая переменная не считается", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys(h)
		h.env[envCA] = ""
		h.env[envServer] = ""

		require.Equal(t, 0, h.run(testPassword+"\n", "-ca", "certs/ca.pem", "login", "-login", "alice"))
		assert.Equal(t, "certs/ca.pem", h.ca)
		assert.Equal(t, []string{testServer}, h.dials)
		assert.Equal(t, 30*time.Second, h.timeout)
	})

	t.Run("пустой GOPHKEEPER_CA", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys(h)
		h.env[envCA] = ""

		require.Equal(t, 0, h.run(testPassword+"\n", "login", "-login", "alice"))
		assert.Empty(t, h.ca)
	})

	for name, env := range map[string]map[string]string{
		"неверный срок":   {envTimeout: "abc"},
		"нулевой срок":    {envTimeout: "0s"},
		"адрес без порта": {envServer: "localhost"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t)
			for k, v := range env {
				h.env[k] = v
			}
			assert.Equal(t, 2, h.run(testPassword+"\n", "login", "-login", "alice"))
			for k := range env {
				assert.Contains(t, h.stderr.String(), k)
			}
			assert.NotContains(t, h.stderr.String(), "Мастер-пароль")
		})
	}
}

func TestFlagNotUTF8(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	cp1251, err := charmap.Windows1251.NewEncoder().String("алиса")
	require.NoError(t, err)

	code := h.run("", "add", "login", "-name", "почта", "-username", cp1251)

	assert.Equal(t, 2, code)
	assert.Contains(t, h.stderr.String(), "флаг -username не в UTF-8")
	assert.Contains(t, h.stderr.String(), "Использование")
	assert.NotContains(t, h.stderr.String(), "Мастер-пароль")
	assert.False(t, bytes.Contains(h.stdout.Bytes(), []byte(cp1251)))
	assert.True(t, strings.HasPrefix(h.stderr.String(), "флаг"))
}
