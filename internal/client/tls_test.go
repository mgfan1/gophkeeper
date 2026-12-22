package client

import (
	"crypto/tls"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mgfan1/gophkeeper/internal/certgen"
)

func writeCA(t *testing.T, bundle *certgen.Bundle) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "ca.pem")
	require.NoError(t, os.WriteFile(path, bundle.CACert, 0o600))
	return path
}

func issue(t *testing.T, hosts ...string) *certgen.Bundle {
	t.Helper()

	bundle, err := certgen.Issue(hosts)
	require.NoError(t, err)
	return bundle
}

func TestNewEndpoint(t *testing.T) {
	t.Parallel()

	caFile := writeCA(t, issue(t, "localhost"))
	tests := map[string]string{
		"localhost:3200": "localhost",
		"127.0.0.1:3200": "127.0.0.1",
		"[::1]:3200":     "::1",
	}
	for addr, serverName := range tests {
		endpoint, err := NewEndpoint(addr, caFile)
		require.NoError(t, err, addr)
		assert.Equal(t, serverName, endpoint.TLS.ServerName, addr)
		assert.Equal(t, uint16(tls.VersionTLS12), endpoint.TLS.MinVersion, addr)
		assert.NotNil(t, endpoint.TLS.RootCAs, addr)
		assert.Equal(t, "passthrough:///"+addr, endpoint.Target, addr)
	}

	for _, addr := range []string{"localhost", "", ":3200", "localhost:"} {
		_, err := NewEndpoint(addr, caFile)
		require.Error(t, err, addr)
	}
}

func TestNewEndpointSystemRoots(t *testing.T) {
	t.Parallel()

	endpoint, err := NewEndpoint("localhost:3200", "")

	require.NoError(t, err)
	assert.Nil(t, endpoint.TLS.RootCAs)
}

func TestNewEndpointFileWithoutCert(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	keyFile := filepath.Join(dir, "server-key.pem")
	require.NoError(t, os.WriteFile(keyFile, issue(t, "localhost").ServerKey, 0o600))
	emptyFile := filepath.Join(dir, "empty.pem")
	require.NoError(t, os.WriteFile(emptyFile, nil, 0o600))

	for _, caFile := range []string{keyFile, emptyFile, filepath.Join(dir, "missing.pem")} {
		_, err := NewEndpoint("localhost:3200", caFile)
		require.Error(t, err, caFile)
		assert.Contains(t, err.Error(), "-ca", caFile)
	}
}
