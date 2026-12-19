package server

import (
	"crypto/tls"
	"encoding/json"
	"log/slog"
	"net"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/mgfan1/gophkeeper/internal/certgen"
)

func startTCPServer(t *testing.T) (string, *certgen.Bundle, logLines) {
	t.Helper()

	bundle, cert := issue(t)
	logs := make(logLines, 1000)
	srv, _ := newGRPCServer(cert, slog.New(slog.NewJSONHandler(logs, nil)), nil)
	lis, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	return lis.Addr().String(), bundle, logs
}

func healthClient(t *testing.T, addr string, creds credentials.TransportCredentials) healthpb.HealthClient {
	t.Helper()

	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(creds))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return healthpb.NewHealthClient(conn)
}

func check(t *testing.T, client healthpb.HealthClient, service string) (*healthpb.HealthCheckResponse, error) {
	t.Helper()

	return client.Check(t.Context(), &healthpb.HealthCheckRequest{Service: service})
}

func callLines(lines []map[string]any) []map[string]any {
	var calls []map[string]any
	for _, line := range lines {
		if line["msg"] == "вызов" {
			calls = append(calls, line)
		}
	}
	return calls
}

func TestTrustedClient(t *testing.T) {
	t.Parallel()

	addr, bundle, logs := startTCPServer(t)
	resp, err := check(t, healthClient(t, addr, clientCreds(bundle)), "")

	require.NoError(t, err)
	assert.Equal(t, healthpb.HealthCheckResponse_SERVING, resp.GetStatus())
	line := logs.next(t, "вызов")
	assert.Equal(t, "/grpc.health.v1.Health/Check", line["method"])
	assert.Equal(t, "OK", line["code"])
	assert.IsType(t, float64(0), line["duration_ms"])
	assert.NotContains(t, line, "user_id")
}

func TestCallLineHidesMetadataAndPayload(t *testing.T) {
	t.Parallel()

	addr, bundle, logs := startTCPServer(t)
	client := healthClient(t, addr, clientCreds(bundle))
	ctx := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer token-marker")

	_, err := client.Check(ctx, &healthpb.HealthCheckRequest{Service: "payload-marker"})

	assert.Equal(t, codes.NotFound, status.Code(err))
	line := logs.next(t, "вызов")
	raw, err := json.Marshal(line)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "token-marker")
	assert.NotContains(t, string(raw), "payload-marker")
}

func TestClientWithoutTLS(t *testing.T) {
	t.Parallel()

	addr, bundle, logs := startTCPServer(t)

	_, err := check(t, healthClient(t, addr, insecure.NewCredentials()), "")
	assert.Equal(t, codes.Unavailable, status.Code(err))

	_, err = check(t, healthClient(t, addr, clientCreds(bundle)), "")
	require.NoError(t, err)
	calls := callLines(append([]map[string]any{logs.next(t, "вызов")}, logs.drain()...))
	require.Len(t, calls, 1)
	assert.Equal(t, "OK", calls[0]["code"])
}

func TestOldTLSClient(t *testing.T) {
	t.Parallel()

	addr, bundle, _ := startTCPServer(t)
	oldTLS := func(maxVersion uint16) credentials.TransportCredentials {
		return credentials.NewTLS(&tls.Config{
			RootCAs:    bundle.CertPool(),
			ServerName: "localhost",
			MinVersion: tls.VersionTLS10,
			MaxVersion: maxVersion,
			CipherSuites: []uint16{
				tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA, //nolint:gosec // тест проверяет отказ старому TLS
				tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
			},
		})
	}

	_, err := check(t, healthClient(t, addr, oldTLS(tls.VersionTLS11)), "")
	assert.Equal(t, codes.Unavailable, status.Code(err))
	assert.Contains(t, err.Error(), "protocol version")

	resp, err := check(t, healthClient(t, addr, oldTLS(tls.VersionTLS12)), "")
	require.NoError(t, err)
	assert.Equal(t, healthpb.HealthCheckResponse_SERVING, resp.GetStatus())
}

func TestMessageSizeLimit(t *testing.T) {
	t.Parallel()

	addr, bundle, _ := startTCPServer(t)
	client := healthClient(t, addr, clientCreds(bundle))

	_, err := check(t, client, strings.Repeat("x", 1048573))
	assert.Equal(t, codes.ResourceExhausted, status.Code(err))

	_, err = check(t, client, strings.Repeat("x", 1048572))
	assert.Equal(t, codes.NotFound, status.Code(err))
}

func TestHeaderListLimit(t *testing.T) {
	t.Parallel()

	addr, bundle, logs := startTCPServer(t)
	client := healthClient(t, addr, clientCreds(bundle))
	_, err := check(t, client, "")
	require.NoError(t, err)

	ctx := metadata.AppendToOutgoingContext(t.Context(), "authorization", strings.Repeat("x", 9<<10))
	_, err = client.Check(ctx, &healthpb.HealthCheckRequest{})
	assert.Equal(t, codes.Internal, status.Code(err))

	resp, err := check(t, client, "")
	require.NoError(t, err)
	assert.Equal(t, healthpb.HealthCheckResponse_SERVING, resp.GetStatus())

	calls := callLines(append([]map[string]any{logs.next(t, "вызов"), logs.next(t, "вызов")}, logs.drain()...))
	require.Len(t, calls, 2)
	for _, call := range calls {
		assert.Equal(t, "OK", call["code"])
	}
}
