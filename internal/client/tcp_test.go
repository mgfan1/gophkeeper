package client

import (
	"context"
	"crypto/tls"
	"net"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	"github.com/mgfan1/gophkeeper/internal/certgen"
)

type tcpServer struct {
	port  string
	calls atomic.Int32
}

func startTCP(t *testing.T, host string, cfg *tls.Config) *tcpServer {
	t.Helper()

	lis, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", net.JoinHostPort(host, "0"))
	if err != nil && host == "::1" {
		t.Skipf("нет IPv6: %v", err)
	}
	require.NoError(t, err)
	s := &tcpServer{port: strconv.Itoa(lis.Addr().(*net.TCPAddr).Port)}
	srv := grpc.NewServer(grpc.Creds(credentials.NewTLS(cfg)), grpc.ChainUnaryInterceptor(
		func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
			s.calls.Add(1)
			return handler(ctx, req)
		}))
	healthpb.RegisterHealthServer(srv, health.NewServer())
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	return s
}

func serverTLS(t *testing.T, bundle *certgen.Bundle) *tls.Config {
	t.Helper()

	cert, err := bundle.ServerCertificate()
	require.NoError(t, err)
	return &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
}

func check(t *testing.T, addr, caFile string) (*peer.Peer, error) {
	t.Helper()

	endpoint, err := NewEndpoint(addr, caFile)
	require.NoError(t, err)
	conn, err := grpc.NewClient(endpoint.Target,
		grpc.WithTransportCredentials(credentials.NewTLS(endpoint.TLS)),
		grpc.WithPerRPCCredentials(NewToken("token")),
	)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	var p peer.Peer
	_, err = healthpb.NewHealthClient(conn).Check(t.Context(), &healthpb.HealthCheckRequest{}, grpc.Peer(&p))
	return &p, err
}

func requireTLS(t *testing.T, p *peer.Peer, err error) {
	t.Helper()

	require.NoError(t, err)
	info, ok := p.AuthInfo.(credentials.TLSInfo)
	require.True(t, ok)
	assert.GreaterOrEqual(t, info.State.Version, uint16(tls.VersionTLS12))
}

func TestTrustedCA(t *testing.T) {
	t.Parallel()

	bundle := issue(t, "localhost", "127.0.0.1", "::1")
	s := startTCP(t, "127.0.0.1", serverTLS(t, bundle))

	p, err := check(t, "127.0.0.1:"+s.port, writeCA(t, bundle))

	requireTLS(t, p, err)
}

func TestUntrustedServer(t *testing.T) {
	t.Parallel()

	bundle := issue(t, "localhost", "127.0.0.1", "::1")
	s := startTCP(t, "127.0.0.1", serverTLS(t, bundle))
	otherName := issue(t, "other.test")
	named := startTCP(t, "127.0.0.1", serverTLS(t, otherName))

	t.Run("чужой CA", func(t *testing.T) {
		_, err := check(t, "127.0.0.1:"+s.port, writeCA(t, issue(t, "localhost")))
		assert.Equal(t, codes.Unavailable, status.Code(err))
		assert.Contains(t, err.Error(), "certificate")
	})

	t.Run("без файла CA", func(t *testing.T) {
		_, err := check(t, "127.0.0.1:"+s.port, "")
		assert.Equal(t, codes.Unavailable, status.Code(err))
	})

	t.Run("сертификат на другое имя", func(t *testing.T) {
		_, err := check(t, "127.0.0.1:"+named.port, writeCA(t, otherName))
		assert.Equal(t, codes.Unavailable, status.Code(err))
	})

	assert.Zero(t, s.calls.Load())
	assert.Zero(t, named.calls.Load())
}

func TestLocalhostBothFamilies(t *testing.T) {
	t.Parallel()

	bundle := issue(t, "localhost", "127.0.0.1", "::1")
	caFile := writeCA(t, bundle)

	t.Run("сервер только на 127.0.0.1", func(t *testing.T) {
		s := startTCP(t, "127.0.0.1", serverTLS(t, bundle))
		for _, addr := range []string{"localhost:" + s.port, "127.0.0.1:" + s.port} {
			p, err := check(t, addr, caFile)
			requireTLS(t, p, err)
		}
	})

	t.Run("сервер только на ::1", func(t *testing.T) {
		s := startTCP(t, "::1", serverTLS(t, bundle))
		for _, addr := range []string{"localhost:" + s.port, "[::1]:" + s.port} {
			p, err := check(t, addr, caFile)
			requireTLS(t, p, err)
		}
	})
}

func TestOldTLSRejected(t *testing.T) {
	t.Parallel()

	bundle := issue(t, "localhost", "127.0.0.1", "::1")
	cert, err := bundle.ServerCertificate()
	require.NoError(t, err)
	old := &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS10,
		MaxVersion:   tls.VersionTLS11,
		CipherSuites: []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA}, //nolint:gosec // тест проверяет отказ старому TLS
	}
	s := startTCP(t, "127.0.0.1", old)
	addr := "127.0.0.1:" + s.port

	control := &tls.Config{
		RootCAs:      bundle.CertPool(),
		ServerName:   "127.0.0.1",
		MinVersion:   tls.VersionTLS10,
		MaxVersion:   tls.VersionTLS11,
		CipherSuites: []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA}, //nolint:gosec // тест проверяет отказ старому TLS
	}
	conn, err := grpc.NewClient("passthrough:///"+addr, grpc.WithTransportCredentials(credentials.NewTLS(control)))
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	_, err = healthpb.NewHealthClient(conn).Check(t.Context(), &healthpb.HealthCheckRequest{})
	require.NoError(t, err)

	_, err = check(t, addr, writeCA(t, bundle))
	assert.Equal(t, codes.Unavailable, status.Code(err))
}
