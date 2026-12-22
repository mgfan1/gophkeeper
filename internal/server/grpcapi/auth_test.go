package grpcapi

import (
	"bytes"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/mgfan1/gophkeeper/internal/domain"
	pb "github.com/mgfan1/gophkeeper/internal/proto"
)

var (
	testKey   = bytes.Repeat([]byte{1}, 32)
	testToken = domain.Token{Value: "token", ExpiresAt: time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)}
)

func startAuth(t *testing.T) (pb.AuthClient, *mockAuthService) {
	t.Helper()

	service := newMockAuthService(t)
	conn, _ := startServer(t, func(srv *grpc.Server) { pb.RegisterAuthServer(srv, NewAuthServer(service)) }, nil, nil)
	return pb.NewAuthClient(conn), service
}

func register(t *testing.T, client pb.AuthClient, login string, key []byte) (*pb.TokenResponse, error) {
	t.Helper()

	return client.Register(t.Context(), pb.RegisterRequest_builder{Login: login, AuthKey: key}.Build())
}

func login(t *testing.T, client pb.AuthClient, login string, key []byte) (*pb.TokenResponse, error) {
	t.Helper()

	return client.Login(t.Context(), pb.LoginRequest_builder{Login: login, AuthKey: key}.Build())
}

func TestRegisterNewUser(t *testing.T) {
	t.Parallel()

	client, service := startAuth(t)
	service.EXPECT().Register(mock.Anything, "alice", testKey).Return(testToken, nil)

	resp, err := register(t, client, " Alice ", testKey)

	require.NoError(t, err)
	assert.Equal(t, "token", resp.GetToken())
	assert.True(t, testToken.ExpiresAt.Equal(resp.GetExpiresAt().AsTime()))
}

func TestRegisterRejectsInput(t *testing.T) {
	t.Parallel()

	client, _ := startAuth(t)
	tests := map[string]struct {
		login string
		key   []byte
	}{
		"ключ 31 байт":     {login: "alice", key: testKey[:31]},
		"ключ 33 байта":    {login: "alice", key: append(bytes.Clone(testKey), 0)},
		"короткий логин":   {login: "al", key: testKey},
		"логин кириллицей": {login: "алиса", key: testKey},
		"пробел в логине":  {login: "a b", key: testKey},
	}
	for name, tt := range tests {
		_, err := register(t, client, tt.login, tt.key)
		assert.Equal(t, codes.InvalidArgument, status.Code(err), name)
		_, err = login(t, client, tt.login, tt.key)
		assert.Equal(t, codes.InvalidArgument, status.Code(err), name)
	}
}

func TestRegisterLoginTaken(t *testing.T) {
	t.Parallel()

	client, service := startAuth(t)
	service.EXPECT().Register(mock.Anything, "alice", testKey).Return(domain.Token{}, domain.ErrAlreadyExists)

	_, err := register(t, client, "ALICE", testKey)

	st, _ := status.FromError(err)
	assert.Equal(t, codes.AlreadyExists, st.Code())
	assert.Equal(t, "логин занят", st.Message())
}

func TestLoginOutcomes(t *testing.T) {
	t.Parallel()

	client, service := startAuth(t)
	service.EXPECT().Login(mock.Anything, "alice", testKey).Return(testToken, nil)
	service.EXPECT().Login(mock.Anything, "alice", mock.Anything).Return(domain.Token{}, domain.ErrBadCredentials)
	service.EXPECT().Login(mock.Anything, "nobody", mock.Anything).Return(domain.Token{}, domain.ErrBadCredentials)

	resp, err := login(t, client, "alice", testKey)
	require.NoError(t, err)
	assert.Equal(t, "token", resp.GetToken())

	_, wrongKey := login(t, client, "alice", bytes.Repeat([]byte{2}, 32))
	_, unknown := login(t, client, "nobody", testKey)
	for _, err := range []error{wrongKey, unknown} {
		st, _ := status.FromError(err)
		assert.Equal(t, codes.Unauthenticated, st.Code())
		assert.Equal(t, "неверный логин или мастер-пароль", st.Message())
	}
}
