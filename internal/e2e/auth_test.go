package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/mgfan1/gophkeeper/internal/certgen"
	"github.com/mgfan1/gophkeeper/internal/domain"
	"github.com/mgfan1/gophkeeper/internal/pgtest"
	pb "github.com/mgfan1/gophkeeper/internal/proto"
	"github.com/mgfan1/gophkeeper/internal/server"
)

func TestMain(m *testing.M) {
	pgtest.Main(m)
}

type logLines chan map[string]any

func (l logLines) Write(p []byte) (int, error) {
	var line map[string]any
	if err := json.Unmarshal(p, &line); err != nil {
		return 0, err
	}
	select {
	case l <- line:
	default:
	}
	return len(p), nil
}

type client struct {
	auth  pb.AuthClient
	vault pb.VaultClient
}

type testServer struct {
	addr   string
	bundle *certgen.Bundle
	stop   func() error
}

func startServer(t *testing.T, dsn string) client {
	t.Helper()

	return launch(t, dsn).connect(t)
}

func launch(t *testing.T, dsn string) testServer {
	t.Helper()

	return launchWith(t, dsn, nil)
}

func launchWith(t *testing.T, dsn string, extra map[string]string) testServer {
	t.Helper()

	bundle, err := certgen.Issue([]string{"localhost", "127.0.0.1"})
	require.NoError(t, err)
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "server.crt"), filepath.Join(dir, "server.key")
	require.NoError(t, os.WriteFile(certFile, bundle.ServerCert, 0o600))
	require.NoError(t, os.WriteFile(keyFile, bundle.ServerKey, 0o600))
	env := map[string]string{
		"ADDRESS":          "127.0.0.1:0",
		"DATABASE_URI":     dsn,
		"JWT_SECRET":       strings.Repeat("e2e-secret-", 4),
		"TLS_CERT":         certFile,
		"TLS_KEY":          keyFile,
		"SHUTDOWN_TIMEOUT": "2s",
	}
	maps.Copy(env, extra)

	logs := make(logLines, 1000)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- server.Run(ctx, nil, func(key string) string { return env[key] }, logs) }()
	wait := sync.OnceValue(func() error { return <-done })
	stop := func() error {
		cancel()
		return wait()
	}
	t.Cleanup(func() {
		if err := stop(); err != nil {
			t.Errorf("server.Run: %v", err)
		}
	})

	var addr string
	for addr == "" {
		select {
		case line := <-logs:
			if line["msg"] == "сервер запущен" {
				addr, _ = line["addr"].(string)
			}
		case err := <-done:
			done <- err
			require.FailNow(t, "сервер не запустился", "%v", err)
		case <-t.Context().Done():
			require.FailNow(t, "сервер не запустился")
		}
	}

	return testServer{addr: addr, bundle: bundle, stop: stop}
}

func (s testServer) connect(t *testing.T) client {
	t.Helper()

	conn, err := grpc.NewClient(s.addr, grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{
		RootCAs:    s.bundle.CertPool(),
		ServerName: "localhost",
		MinVersion: tls.VersionTLS12,
	})))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return client{auth: pb.NewAuthClient(conn), vault: pb.NewVaultClient(conn)}
}

func randomLogin(t *testing.T) string {
	t.Helper()

	b := make([]byte, 6)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return "e2e-" + hex.EncodeToString(b)
}

func authKey(b byte) []byte {
	return bytes.Repeat([]byte{b}, 32)
}

func withToken(ctx context.Context, token string) context.Context {
	return metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
}

func (c client) register(t *testing.T, login string, key []byte) (*pb.TokenResponse, error) {
	t.Helper()

	return c.auth.Register(t.Context(), pb.RegisterRequest_builder{Login: login, AuthKey: key}.Build())
}

func (c client) login(t *testing.T, login string, key []byte) (*pb.TokenResponse, error) {
	t.Helper()

	return c.auth.Login(t.Context(), pb.LoginRequest_builder{Login: login, AuthKey: key}.Build())
}

func subject(t *testing.T, token string) string {
	t.Helper()

	parts := strings.Split(token, ".")
	require.Len(t, parts, 3)
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(t, err)
	var claims struct {
		Sub string `json:"sub"`
	}
	require.NoError(t, json.Unmarshal(payload, &claims))
	return claims.Sub
}

func TestRegisterLoginAndToken(t *testing.T) {
	t.Parallel()

	c := startServer(t, pgtest.DSN(t))
	login := randomLogin(t)

	registered, err := c.register(t, login, authKey(1))
	require.NoError(t, err)
	assert.NotEmpty(t, registered.GetToken())

	loggedIn, err := c.login(t, " "+strings.ToUpper(login)+" ", authKey(1))
	require.NoError(t, err)
	assert.Equal(t, subject(t, registered.GetToken()), subject(t, loggedIn.GetToken()))

	_, err = c.login(t, login, authKey(2))
	st, _ := status.FromError(err)
	assert.Equal(t, codes.Unauthenticated, st.Code())
	assert.Equal(t, "неверный логин или мастер-пароль", st.Message())

	repeated, err := c.register(t, login, authKey(1))
	require.NoError(t, err)
	assert.Equal(t, subject(t, registered.GetToken()), subject(t, repeated.GetToken()))

	_, err = c.register(t, login, authKey(3))
	st, _ = status.FromError(err)
	assert.Equal(t, codes.AlreadyExists, st.Code())
	assert.Equal(t, "логин занят", st.Message())

	_, err = c.vault.GetItem(t.Context(), &pb.GetItemRequest{})
	st, _ = status.FromError(err)
	assert.Equal(t, codes.Unauthenticated, st.Code())
	assert.Equal(t, "сессия недействительна, выполните gophkeeper login", st.Message())

	id := string(domain.NewUserID())
	_, err = c.vault.GetItem(withToken(t.Context(), loggedIn.GetToken()), pb.GetItemRequest_builder{Id: id}.Build())
	assert.Equal(t, codes.NotFound, status.Code(err))
}

func TestRandomUserIDs(t *testing.T) {
	t.Parallel()

	c := startServer(t, pgtest.DSN(t))
	first, err := c.register(t, randomLogin(t), authKey(1))
	require.NoError(t, err)
	second, err := c.register(t, randomLogin(t), authKey(1))
	require.NoError(t, err)

	firstSub, secondSub := subject(t, first.GetToken()), subject(t, second.GetToken())
	assert.NotEqual(t, firstSub, secondSub)
	for _, sub := range []string{firstSub, secondSub} {
		id, err := domain.ParseUserID(sub)
		require.NoError(t, err)
		assert.Equal(t, byte('4'), id[14])
	}
}

func TestRecreatedDatabaseGivesNewSubject(t *testing.T) {
	t.Parallel()

	login := randomLogin(t)
	first, err := startServer(t, pgtest.DSN(t)).register(t, login, authKey(1))
	require.NoError(t, err)
	second, err := startServer(t, pgtest.EmptyDSN(t)).register(t, login, authKey(1))
	require.NoError(t, err)

	assert.NotEqual(t, subject(t, first.GetToken()), subject(t, second.GetToken()))
}

func TestAuthHashStored(t *testing.T) {
	t.Parallel()

	c := startServer(t, pgtest.DSN(t))
	login := randomLogin(t)
	_, err := c.register(t, login, authKey(1))
	require.NoError(t, err)

	var hash []byte
	err = pgtest.Pool(t).QueryRow(t.Context(), `SELECT auth_hash FROM users WHERE login = $1`, login).Scan(&hash)
	require.NoError(t, err)
	cost, err := bcrypt.Cost(hash)
	require.NoError(t, err)
	assert.Equal(t, 12, cost)
	require.NoError(t, bcrypt.CompareHashAndPassword(hash, authKey(1)))
}
