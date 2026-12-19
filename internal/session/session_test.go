package session

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func sample(token string) Session {
	return Session{
		Server:    "localhost:3200",
		Login:     "alice",
		Token:     token,
		ExpiresAt: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC),
		Verifier:  []byte("0123456789abcdef"),
	}
}

func TestSaveAndLoad(t *testing.T) {
	t.Parallel()

	store := NewStore(filepath.Join(t.TempDir(), "gk"))
	require.NoError(t, store.Save(sample("first")))
	require.NoError(t, store.Save(sample("second")))

	got, err := store.Load()
	require.NoError(t, err)
	assert.Equal(t, sample("second"), got)

	entries, err := os.ReadDir(filepath.Dir(store.Path()))
	require.NoError(t, err)
	assert.Len(t, entries, 1)
}

func TestSessionPermissions(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("на Windows права 0600 и 0700 не проверяются")
	}
	dir := filepath.Join(t.TempDir(), "gk")
	store := NewStore(dir)
	require.NoError(t, store.Save(sample("token")))

	info, err := os.Stat(dir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())
	info, err = os.Stat(store.Path())
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestSaveFailureLeavesNoTempFiles(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, FileName), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, FileName, "keep"), []byte("x"), 0o600))

	err := NewStore(dir).Save(sample("token"))

	require.Error(t, err)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, FileName, entries[0].Name())
}

func TestLoadErrors(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	store := NewStore(dir)
	_, err := store.Load()
	require.ErrorIs(t, err, ErrNoSession)

	require.NoError(t, os.WriteFile(store.Path(), []byte("{not json"), 0o600))
	_, err = store.Load()
	require.ErrorIs(t, err, ErrCorrupted)

	require.NoError(t, os.WriteFile(store.Path(), []byte(`{"server":"localhost:3200"}`), 0o600))
	_, err = store.Load()
	require.ErrorIs(t, err, ErrCorrupted)
}

func TestDelete(t *testing.T) {
	t.Parallel()

	store := NewStore(t.TempDir())
	require.NoError(t, store.Save(sample("token")))

	require.NoError(t, store.Delete())
	_, err := store.Load()
	require.ErrorIs(t, err, ErrNoSession)
	require.NoError(t, store.Delete())
}

func TestDir(t *testing.T) {
	t.Parallel()

	dir, err := Dir(func(key string) string {
		if key == "GOPHKEEPER_HOME" {
			return "/tmp/gk"
		}
		return ""
	})
	require.NoError(t, err)
	assert.Equal(t, "/tmp/gk", dir)

	config, err := os.UserConfigDir()
	require.NoError(t, err)
	dir, err = Dir(func(string) string { return "" })
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(config, "gophkeeper"), dir)
}

func TestRenewKeepsOtherSession(t *testing.T) {
	t.Parallel()

	alice := Session{Server: "localhost:3200", Login: "alice", Token: "old", Verifier: []byte("v"), ExpiresAt: time.Now()}
	renewed := alice
	renewed.Token = "new"

	t.Run("та же сессия", func(t *testing.T) {
		t.Parallel()
		store := NewStore(t.TempDir())
		require.NoError(t, store.Save(alice))
		require.NoError(t, store.Renew(renewed))
		got, err := store.Load()
		require.NoError(t, err)
		assert.Equal(t, "new", got.Token)
	})

	t.Run("вошли другим логином", func(t *testing.T) {
		t.Parallel()
		store := NewStore(t.TempDir())
		bob := alice
		bob.Login, bob.Token = "bob", "bob-token"
		require.NoError(t, store.Save(bob))
		require.NoError(t, store.Renew(renewed))
		got, err := store.Load()
		require.NoError(t, err)
		assert.Equal(t, "bob-token", got.Token)
	})

	t.Run("вышли", func(t *testing.T) {
		t.Parallel()
		store := NewStore(t.TempDir())
		require.NoError(t, store.Renew(renewed))
		_, err := store.Load()
		require.ErrorIs(t, err, ErrNoSession)
	})
}
