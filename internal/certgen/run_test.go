package certgen

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func parseCert(t *testing.T, dir, name string) *x509.Certificate {
	t.Helper()

	data, err := fs.ReadFile(os.DirFS(dir), name)
	require.NoError(t, err)
	block, _ := pem.Decode(data)
	require.NotNil(t, block, name)
	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)
	return cert
}

func run(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := Run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestRunFirstTime(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "certs")
	code, stdout, stderr := run("-out", dir, "-hosts", "keeper.test, 10.0.0.7", "-days", "30")
	require.Equal(t, 0, code, stderr)
	assert.Contains(t, stdout, dir)

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	assert.ElementsMatch(t, []string{CAFile, ServerCertFile, ServerKeyFile}, names)

	ca := parseCert(t, dir, CAFile)
	assert.True(t, ca.IsCA)
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	server := parseCert(t, dir, ServerCertFile)
	for _, name := range []string{"localhost", "127.0.0.1", "::1", "keeper.test", "10.0.0.7"} {
		_, err := server.Verify(x509.VerifyOptions{DNSName: name, Roots: roots})
		require.NoError(t, err, name)
	}
	assert.WithinDuration(t, time.Now().Add(30*24*time.Hour), server.NotAfter, time.Minute)

	key, err := os.Stat(filepath.Join(dir, ServerKeyFile))
	require.NoError(t, err)
	if runtime.GOOS != "windows" {
		assert.Equal(t, os.FileMode(0o600), key.Mode().Perm())
	}
}

func TestRunTwice(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	code, _, stderr := run("-out", dir)
	require.Equal(t, 0, code, stderr)
	before, err := fs.ReadFile(os.DirFS(dir), CAFile)
	require.NoError(t, err)

	code, _, stderr = run("-out", dir)

	assert.Equal(t, 1, code)
	assert.Contains(t, stderr, CAFile)
	after, err := fs.ReadFile(os.DirFS(dir), CAFile)
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

func TestRunKeepsDirWithOneFile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, ServerKeyFile), []byte("old"), 0o600))

	code, _, stderr := run("-out", dir)

	assert.Equal(t, 1, code)
	assert.Contains(t, stderr, ServerKeyFile)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1)
}

func TestRunBadFlags(t *testing.T) {
	t.Parallel()

	tests := map[string][]string{
		"неизвестный флаг": {"-bogus"},
		"срок 0 дней":      {"-days", "0"},
		"лишний аргумент":  {"-out", t.TempDir(), "extra"},
	}
	for name, args := range tests {
		code, _, stderr := run(args...)
		assert.Equal(t, 2, code, name)
		assert.NotEmpty(t, stderr, name)
	}
	_, _, stderr := run("-bogus")
	assert.Contains(t, stderr, "certgen: неизвестный флаг -bogus")
	assert.Contains(t, stderr, "Использование: certgen [флаги]")
	assert.Contains(t, stderr, "-out")
	assert.NotContains(t, stderr, "flag provided")
	assert.NotContains(t, stderr, "Usage of")

	_, _, stderr = run("-days", "abc")
	assert.Contains(t, stderr, `неверное значение "abc" у флага -days`)

	code, _, stderr := run("-h")
	assert.Equal(t, 0, code)
	assert.Contains(t, stderr, "Использование: certgen [флаги]")
}

func TestIssueValidRejectsZeroValidity(t *testing.T) {
	t.Parallel()

	_, err := IssueValid([]string{"localhost"}, 0)
	require.Error(t, err)
}
