package cli

import (
	"bytes"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mgfan1/gophkeeper/internal/crypto"
	"github.com/mgfan1/gophkeeper/internal/session"
)

func TestRunWithPipeAndUnavailableServer(t *testing.T) {
	home := t.TempDir()
	t.Setenv(envHome, home)
	t.Setenv(envServer, "")
	t.Setenv(envCA, "")
	t.Setenv(envTimeout, "10s")
	keys, err := crypto.DeriveKeys([]byte(testPassword), "alice", crypto.DefaultKDFParams)
	require.NoError(t, err)
	require.NoError(t, session.NewStore(home).Save(session.Session{
		Server: "127.0.0.1:1", Login: "alice", Token: "token", ExpiresAt: time.Now().Add(time.Hour),
		Verifier: keys.Verifier,
	}))

	r, w, err := os.Pipe()
	require.NoError(t, err)
	_, err = w.WriteString(testPassword + "\n")
	require.NoError(t, err)
	require.NoError(t, w.Close())
	defer func() { _ = r.Close() }()

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), []string{"-server", "127.0.0.1:1", "list"}, r, &stdout, &stderr)

	assert.Equal(t, 1, code)
	assert.Contains(t, stderr.String(), "Мастер-пароль: ")
	assert.Contains(t, stderr.String(), "сервер недоступен")
	assert.Empty(t, stdout.String())
}
