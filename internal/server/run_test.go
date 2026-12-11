package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"

	"github.com/mgfan1/gophkeeper/internal/buildinfo"
	"github.com/mgfan1/gophkeeper/internal/certgen"
	"github.com/mgfan1/gophkeeper/internal/pgtest"
	pb "github.com/mgfan1/gophkeeper/internal/proto"
)

const testSecret = "0123456789abcdef0123456789abcdef-jwt-secret"

func TestMain(m *testing.M) {
	pgtest.Main(m)
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func writeTLSFiles(t *testing.T, bundle *certgen.Bundle) (string, string) {
	t.Helper()

	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "server.crt"), filepath.Join(dir, "server.key")
	require.NoError(t, os.WriteFile(certFile, bundle.ServerCert, 0o600))
	require.NoError(t, os.WriteFile(keyFile, bundle.ServerKey, 0o600))
	return certFile, keyFile
}

func getenv(env map[string]string) func(string) string {
	return func(key string) string { return env[key] }
}

func TestRunReportsAllConfigErrors(t *testing.T) {
	t.Parallel()

	bundle, _ := issue(t)
	certFile, keyFile := writeTLSFiles(t, bundle)
	logs := make(logLines, 100)
	env := map[string]string{
		"JWT_SECRET":       testSecret,
		"TLS_CERT":         certFile,
		"TLS_KEY":          keyFile,
		"SHUTDOWN_TIMEOUT": "0s",
		"MAX_FILE_SIZE":    "100",
	}

	err := run(t.Context(), nil, getenv(env), logs, nil)

	require.Error(t, err)
	var errs []string
	for _, line := range logs.drain() {
		assert.NotEqual(t, "база не отвечает", line["msg"])
		if line["msg"] == "ошибка конфигурации" {
			assert.Equal(t, "ERROR", line["level"])
			errs = append(errs, line["error"].(string))
		}
	}
	require.Len(t, errs, 3)
	joined := strings.Join(errs, "\n")
	for _, param := range []string{"DATABASE_URI", "SHUTDOWN_TIMEOUT", "MAX_FILE_SIZE"} {
		assert.Contains(t, joined, param)
	}
}

func TestRunRejectsSecretFlag(t *testing.T) {
	t.Parallel()

	logs := make(logLines, 10)
	err := run(t.Context(), []string{"-jwt-secret", "abc"}, getenv(nil), logs, nil)

	require.Error(t, err)
	line := logs.next(t, "ошибка конфигурации")
	assert.Contains(t, line["error"], "flag provided but not defined: -jwt-secret")
}

func TestRunHelp(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	err := run(t.Context(), []string{"-h"}, getenv(nil), &out, nil)

	require.NoError(t, err)
	for _, name := range []string{"-a", "-d", "-jwt-secret-file", "-tls-cert", "-tls-key", "-max-file-size",
		"-shutdown-timeout", "-log-level", "JWT_SECRET"} {
		assert.Contains(t, out.String(), name)
	}
	assert.NotContains(t, out.String(), "ERROR")
}

func TestRunStopsWhileWaitingForDatabase(t *testing.T) {
	t.Parallel()

	bundle, _ := issue(t)
	certFile, keyFile := writeTLSFiles(t, bundle)
	env := map[string]string{
		"ADDRESS":      "127.0.0.1:0",
		"DATABASE_URI": "postgres://127.0.0.1:1/db?connect_timeout=1",
		"JWT_SECRET":   testSecret,
		"TLS_CERT":     certFile,
		"TLS_KEY":      keyFile,
	}
	ctx, cancel := context.WithCancel(t.Context())
	logs := make(logLines, 100)
	done := make(chan error, 1)
	go func() { done <- run(ctx, nil, getenv(env), logs, nil) }()

	logs.next(t, "база не отвечает")
	cancel()

	require.NoError(t, <-done)
	var messages []string
	for _, line := range logs.drain() {
		messages = append(messages, line["msg"].(string))
		assert.NotEqual(t, "ERROR", line["level"], line["msg"])
	}
	assert.Contains(t, messages, "остановка до старта")
	assert.NotContains(t, messages, "сервер запущен")
}

func TestRunFailsOnDirtySchema(t *testing.T) {
	t.Parallel()

	dsn := pgtest.EmptyDSN(t)
	conn, err := pgx.Connect(t.Context(), dsn)
	require.NoError(t, err)
	defer func() { _ = conn.Close(context.WithoutCancel(t.Context())) }()
	_, err = conn.Exec(t.Context(), `CREATE TABLE schema_migrations (version bigint PRIMARY KEY, dirty boolean NOT NULL)`)
	require.NoError(t, err)
	_, err = conn.Exec(t.Context(), `INSERT INTO schema_migrations VALUES (1, true)`)
	require.NoError(t, err)

	bundle, _ := issue(t)
	certFile, keyFile := writeTLSFiles(t, bundle)
	env := map[string]string{
		"ADDRESS":      "127.0.0.1:0",
		"DATABASE_URI": dsn,
		"JWT_SECRET":   testSecret,
		"TLS_CERT":     certFile,
		"TLS_KEY":      keyFile,
	}
	logs := make(logLines, 100)

	err = run(t.Context(), nil, getenv(env), logs, nil)

	require.Error(t, err)
	failed := logs.next(t, "миграции не применились")
	assert.Equal(t, "ERROR", failed["level"])
	for _, line := range logs.drain() {
		assert.NotEqual(t, "сервер запущен", line["msg"])
	}
}

func TestRunEndToEnd(t *testing.T) {
	t.Parallel()

	dsn := pgtest.DSN(t)
	bundle, _ := issue(t)
	certFile, keyFile := writeTLSFiles(t, bundle)
	env := map[string]string{
		"ADDRESS":          "127.0.0.1:0",
		"DATABASE_URI":     dsn,
		"JWT_SECRET":       testSecret,
		"TLS_CERT":         certFile,
		"TLS_KEY":          keyFile,
		"SHUTDOWN_TIMEOUT": "5s",
		"LOG_LEVEL":        "debug",
	}

	entered, release := make(chan struct{}), make(chan struct{})
	queried := make(chan error, 1)
	register := func(srv grpc.ServiceRegistrar, pool *pgxpool.Pool) {
		srv.RegisterService(&probeDesc, &probe{wait: func(ctx context.Context) error {
			close(entered)
			<-release
			var one int
			err := pool.QueryRow(context.WithoutCancel(ctx), "SELECT 1").Scan(&one)
			queried <- err
			return err
		}})
	}

	var raw lockedBuffer
	logs := make(logLines, 1000)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"-a", "127.0.0.1:1"}, getenv(env), io.MultiWriter(&raw, logs), register)
	}()

	started := logs.next(t, "сервер запущен")
	addr, _ := started["addr"].(string)
	assert.True(t, strings.HasPrefix(addr, "127.0.0.1:"), addr)
	assert.NotEqual(t, "127.0.0.1:1", addr)
	assert.Equal(t, buildinfo.Version, started["version"])

	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(clientCreds(bundle)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	resp, err := healthpb.NewHealthClient(conn).Check(t.Context(), &healthpb.HealthCheckRequest{})
	require.NoError(t, err)
	assert.Equal(t, healthpb.HealthCheckResponse_SERVING, resp.GetStatus())

	token, err := pb.NewAuthClient(conn).Register(t.Context(),
		pb.RegisterRequest_builder{Login: "run-" + strings.ToLower(rand.Text()[:12]), AuthKey: bytes.Repeat([]byte{7}, 32)}.Build())
	require.NoError(t, err)
	callCtx := metadata.AppendToOutgoingContext(context.Background(), "authorization", "Bearer "+token.GetToken())

	const forged = "forged-token-marker"
	forgedCtx := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+forged)
	_, err = pb.NewVaultClient(conn).GetItem(forgedCtx, &pb.GetItemRequest{})
	require.Error(t, err)
	assert.Equal(t, "DEBUG", logs.next(t, "токен отклонён")["level"])
	assert.NotContains(t, raw.String(), forged)

	callErr := make(chan error, 1)
	go func() { callErr <- callWait(callCtx, conn) }()
	<-entered
	cancel()
	logs.next(t, "остановка")
	close(release)

	require.NoError(t, <-queried)
	require.NoError(t, <-callErr)
	require.NoError(t, <-done)
	for _, secret := range []string{dsn, testSecret, certFile, keyFile, filepath.Dir(certFile), token.GetToken()} {
		assert.NotContains(t, raw.String(), secret)
	}
}
