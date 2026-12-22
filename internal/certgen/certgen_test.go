package certgen

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/pem"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIssue(t *testing.T) {
	t.Parallel()

	bundle, err := Issue([]string{"localhost", "127.0.0.1", "::1"})
	require.NoError(t, err)

	block, _ := pem.Decode(bundle.ServerCert)
	require.NotNil(t, block)
	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)

	for _, name := range []string{"localhost", "127.0.0.1", "::1"} {
		_, err := cert.Verify(x509.VerifyOptions{DNSName: name, Roots: bundle.CertPool()})
		require.NoError(t, err, name)
	}
	_, err = cert.Verify(x509.VerifyOptions{DNSName: "example.com", Roots: bundle.CertPool()})
	require.Error(t, err)

	key, ok := cert.PublicKey.(*ecdsa.PublicKey)
	require.True(t, ok)
	assert.Equal(t, elliptic.P256(), key.Curve)

	tlsCert, err := bundle.ServerCertificate()
	require.NoError(t, err)
	assert.NotEmpty(t, tlsCert.Certificate)
}

func TestIssueWithoutHosts(t *testing.T) {
	t.Parallel()

	_, err := Issue(nil)
	require.Error(t, err)
}

func TestCertsFromDifferentIssuesDoNotTrustEachOther(t *testing.T) {
	t.Parallel()

	first, err := Issue([]string{"localhost"})
	require.NoError(t, err)
	second, err := Issue([]string{"localhost"})
	require.NoError(t, err)

	block, _ := pem.Decode(first.ServerCert)
	require.NotNil(t, block)
	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)

	_, err = cert.Verify(x509.VerifyOptions{DNSName: "localhost", Roots: second.CertPool()})
	require.Error(t, err)
}
