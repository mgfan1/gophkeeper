package client

import (
	"context"
	"crypto/tls"
	"net"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/test/bufconn"

	pb "github.com/mgfan1/gophkeeper/internal/proto"
)

type seenMetadata struct {
	mu   sync.Mutex
	byMD map[string]metadata.MD
}

func (s *seenMetadata) interceptor(ctx context.Context, req any, info *grpc.UnaryServerInfo,
	handler grpc.UnaryHandler,
) (any, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	s.mu.Lock()
	s.byMD[info.FullMethod] = md
	s.mu.Unlock()
	return handler(ctx, req)
}

func (s *seenMetadata) of(method string) metadata.MD {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byMD[method]
}

type bufServer struct {
	auth  *mockAuthServer
	vault *mockVaultServer
	seen  *seenMetadata
	lis   *bufconn.Listener
	ca    string
	dials atomic.Int32
}

func startBuf(t *testing.T) *bufServer {
	t.Helper()

	bundle := issue(t, "localhost", "127.0.0.1", "::1")
	cert, err := bundle.ServerCertificate()
	require.NoError(t, err)
	s := &bufServer{
		auth:  newMockAuthServer(t),
		vault: newMockVaultServer(t),
		seen:  &seenMetadata{byMD: map[string]metadata.MD{}},
		lis:   bufconn.Listen(1 << 20),
		ca:    writeCA(t, bundle),
	}
	srv := grpc.NewServer(
		grpc.Creds(credentials.NewTLS(&tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})),
		grpc.ChainUnaryInterceptor(s.seen.interceptor),
	)
	pb.RegisterAuthServer(srv, s.auth)
	pb.RegisterVaultServer(srv, s.vault)
	healthpb.RegisterHealthServer(srv, health.NewServer())
	go func() { _ = srv.Serve(s.lis) }()
	t.Cleanup(srv.Stop)
	return s
}

func (s *bufServer) connect(t *testing.T, token *Token) *grpc.ClientConn {
	t.Helper()

	endpoint, err := NewEndpoint("localhost:3200", s.ca)
	require.NoError(t, err)
	conn, err := grpc.NewClient(endpoint.Target,
		grpc.WithTransportCredentials(credentials.NewTLS(endpoint.TLS)),
		grpc.WithPerRPCCredentials(token),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			s.dials.Add(1)
			return s.lis.DialContext(ctx)
		}),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func TestTokenHeader(t *testing.T) {
	t.Parallel()

	s := startBuf(t)
	s.vault.EXPECT().GetItem(mock.Anything, mock.Anything).Return(&pb.Item{}, nil)
	token := NewToken("first-token")
	vault := pb.NewVaultClient(s.connect(t, token))

	_, err := vault.GetItem(t.Context(), &pb.GetItemRequest{})
	require.NoError(t, err)
	assert.Equal(t, []string{"Bearer first-token"}, s.seen.of(pb.Vault_GetItem_FullMethodName).Get("authorization"))

	token.Set("second-token")
	_, err = vault.GetItem(t.Context(), &pb.GetItemRequest{})
	require.NoError(t, err)
	assert.Equal(t, []string{"Bearer second-token"}, s.seen.of(pb.Vault_GetItem_FullMethodName).Get("authorization"))
	assert.Equal(t, int32(1), s.dials.Load())

	token.Set("")
	_, err = vault.GetItem(t.Context(), &pb.GetItemRequest{})
	require.NoError(t, err)
	assert.Empty(t, s.seen.of(pb.Vault_GetItem_FullMethodName).Get("authorization"))
}

func TestNoTokenForAuthAndHealth(t *testing.T) {
	t.Parallel()

	s := startBuf(t)
	s.auth.EXPECT().Login(mock.Anything, mock.Anything).Return(&pb.TokenResponse{}, nil)
	conn := s.connect(t, NewToken("token"))

	_, err := pb.NewAuthClient(conn).Login(t.Context(), &pb.LoginRequest{})
	require.NoError(t, err)
	_, err = healthpb.NewHealthClient(conn).Check(t.Context(), &healthpb.HealthCheckRequest{})
	require.NoError(t, err)

	assert.NotContains(t, s.seen.of(pb.Auth_Login_FullMethodName), "authorization")
	assert.NotContains(t, s.seen.of(healthpb.Health_Check_FullMethodName), "authorization")
}

func TestNoClientWithoutTLS(t *testing.T) {
	t.Parallel()

	var dials atomic.Int32
	conn, err := grpc.NewClient("passthrough:///localhost:3200",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithPerRPCCredentials(NewToken("token")),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) {
			dials.Add(1)
			return nil, net.ErrClosed
		}),
	)

	require.Error(t, err)
	assert.Nil(t, conn)
	assert.Zero(t, dials.Load())
}
