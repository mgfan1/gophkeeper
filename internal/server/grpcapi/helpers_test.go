package grpcapi

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"log/slog"
	"net"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/test/bufconn"

	"github.com/mgfan1/gophkeeper/internal/certgen"
)

type logLines chan map[string]any

func (l logLines) Write(p []byte) (int, error) {
	var line map[string]any
	if err := json.Unmarshal(p, &line); err != nil {
		return 0, err
	}
	l <- line
	return len(p), nil
}

func (l logLines) next(t *testing.T, msg string) map[string]any {
	t.Helper()

	for {
		select {
		case line := <-l:
			if line["msg"] == msg {
				return line
			}
		case <-t.Context().Done():
			require.FailNow(t, "нет строки лога "+msg)
			return nil
		}
	}
}

func startServer(t *testing.T, register func(srv *grpc.Server), inner []grpc.UnaryServerInterceptor,
	tokens TokenVerifier,
) (*grpc.ClientConn, logLines) {
	t.Helper()

	return startServerWith(t, register, inner, nil, tokens)
}

func startServerWith(t *testing.T, register func(srv *grpc.Server), inner []grpc.UnaryServerInterceptor,
	streamInner []grpc.StreamServerInterceptor, tokens TokenVerifier,
) (*grpc.ClientConn, logLines) {
	t.Helper()

	bundle, err := certgen.Issue([]string{"localhost"})
	require.NoError(t, err)
	cert, err := bundle.ServerCertificate()
	require.NoError(t, err)

	logs := make(logLines, 100)
	logger := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	unary := append([]grpc.UnaryServerInterceptor{UnaryLogging(logger), UnaryRecovery(logger)}, inner...)
	stream := []grpc.StreamServerInterceptor{StreamLogging(logger), StreamRecovery(logger)}
	if tokens != nil {
		unary = append(unary, UnaryAuth(tokens, logger))
		stream = append(stream, StreamAuth(tokens, logger))
	}
	stream = append(stream, streamInner...)
	srv := grpc.NewServer(
		grpc.Creds(credentials.NewTLS(&tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})),
		grpc.ChainUnaryInterceptor(unary...),
		grpc.ChainStreamInterceptor(stream...),
	)
	register(srv)
	lis := bufconn.Listen(1 << 20)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{
			RootCAs:    bundle.CertPool(),
			ServerName: "localhost",
			MinVersion: tls.VersionTLS12,
		})),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return conn, logs
}
