package grpcapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/mgfan1/gophkeeper/internal/domain"
	pb "github.com/mgfan1/gophkeeper/internal/proto"
)

const goodToken = "good-token-marker"

type protected struct {
	conn  *grpc.ClientConn
	logs  logLines
	auth  *mockAuthService
	vault *mockVaultService
	users map[string]domain.UserID
}

func startProtected(t *testing.T, probe *probeServer) protected {
	t.Helper()

	userA, userB := domain.NewUserID(), domain.NewUserID()
	tokens := newMockTokenVerifier(t)
	tokens.EXPECT().Verify(goodToken).Return(userA, nil).Maybe()
	tokens.EXPECT().Verify("forged").Return("", errors.New("signature is invalid")).Maybe()
	service := newMockAuthService(t)
	vault := newMockVaultService(t)

	conn, logs := startServer(t, func(srv *grpc.Server) {
		pb.RegisterAuthServer(srv, NewAuthServer(service))
		pb.RegisterVaultServer(srv, NewVaultServer(vault, testLimits))
		healthpb.RegisterHealthServer(srv, health.NewServer())
		if probe != nil {
			srv.RegisterService(&probeDesc, probe)
		}
	}, nil, tokens)
	return protected{
		conn:  conn,
		logs:  logs,
		auth:  service,
		vault: vault,
		users: map[string]domain.UserID{"A": userA, "B": userB},
	}
}

func withToken(ctx context.Context, token string) context.Context {
	return metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
}

func requireSessionInvalid(t *testing.T, err error) {
	t.Helper()

	st, _ := status.FromError(err)
	assert.Equal(t, codes.Unauthenticated, st.Code())
	assert.Equal(t, "сессия недействительна, выполните gophkeeper login", st.Message())
}

func TestVaultWithoutToken(t *testing.T) {
	t.Parallel()

	p := startProtected(t, nil)
	vault := pb.NewVaultClient(p.conn)

	_, err := vault.GetItem(t.Context(), &pb.GetItemRequest{})
	requireSessionInvalid(t, err)

	stream, err := vault.ListItems(t.Context(), &pb.ListItemsRequest{})
	require.NoError(t, err)
	_, err = stream.Recv()
	requireSessionInvalid(t, err)
}

func TestBadAuthorizationMetadata(t *testing.T) {
	t.Parallel()

	p := startProtected(t, nil)
	vault := pb.NewVaultClient(p.conn)
	contexts := map[string]context.Context{
		"без Bearer":       metadata.AppendToOutgoingContext(t.Context(), "authorization", goodToken),
		"два значения":     metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+goodToken, "authorization", "Bearer "+goodToken),
		"пустой токен":     metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "),
		"неверная подпись": withToken(t.Context(), "forged"),
	}
	for name, ctx := range contexts {
		t.Run(name, func(t *testing.T) {
			_, err := vault.GetItem(ctx, &pb.GetItemRequest{})
			requireSessionInvalid(t, err)
		})
	}
}

func TestPublicMethodsWithoutToken(t *testing.T) {
	t.Parallel()

	p := startProtected(t, nil)
	p.auth.EXPECT().Login(mock.Anything, "alice", testKey).Return(testToken, nil)

	resp, err := pb.NewAuthClient(p.conn).Login(t.Context(), pb.LoginRequest_builder{Login: "alice", AuthKey: testKey}.Build())
	require.NoError(t, err)
	assert.Equal(t, "token", resp.GetToken())

	check, err := healthpb.NewHealthClient(p.conn).Check(t.Context(), &healthpb.HealthCheckRequest{})
	require.NoError(t, err)
	assert.Equal(t, healthpb.HealthCheckResponse_SERVING, check.GetStatus())
}

func TestVaultWithTokenReachesHandler(t *testing.T) {
	t.Parallel()

	p := startProtected(t, nil)
	vault := pb.NewVaultClient(p.conn)
	ctx := withToken(t.Context(), goodToken)
	id := domain.ItemID(domain.NewUserID())
	p.vault.EXPECT().GetItem(mock.Anything, id).Return(domain.Item{}, domain.ErrNotFound)
	p.vault.EXPECT().ListItems(mock.Anything, domain.ItemType(0)).Return(itemsOf(nil, nil))

	_, err := vault.GetItem(ctx, pb.GetItemRequest_builder{Id: string(id)}.Build())
	assert.Equal(t, codes.NotFound, status.Code(err))

	stream, err := vault.ListItems(ctx, &pb.ListItemsRequest{})
	require.NoError(t, err)
	_, err = stream.Recv()
	assert.ErrorIs(t, err, io.EOF)
}

func TestHandlerGetsUserFromToken(t *testing.T) {
	t.Parallel()

	userFrom := func(ctx context.Context) string {
		id, _ := domain.UserIDFromContext(ctx)
		return string(id)
	}
	p := startProtected(t, &probeServer{
		call: func(ctx context.Context, _ *wrapperspb.StringValue) (*wrapperspb.StringValue, error) {
			return wrapperspb.String(userFrom(ctx)), nil
		},
		stream: func(_ *wrapperspb.StringValue, ss grpc.ServerStream) error {
			return ss.SendMsg(wrapperspb.String(userFrom(ss.Context())))
		},
	})
	ctx := metadata.AppendToOutgoingContext(withToken(t.Context(), goodToken), "x-user-id", string(p.users["B"]))

	resp, err := invoke(ctx, p.conn, "x")
	require.NoError(t, err)
	assert.Equal(t, string(p.users["A"]), resp.GetValue())

	stream, err := p.conn.NewStream(ctx, &probeDesc.Streams[0], streamMethod)
	require.NoError(t, err)
	require.NoError(t, stream.SendMsg(wrapperspb.String("x")))
	require.NoError(t, stream.CloseSend())
	got := new(wrapperspb.StringValue)
	require.NoError(t, stream.RecvMsg(got))
	assert.Equal(t, string(p.users["A"]), got.GetValue())
}

func TestCallLogHasUserID(t *testing.T) {
	t.Parallel()

	p := startProtected(t, nil)
	vault := pb.NewVaultClient(p.conn)

	_, err := vault.GetItem(withToken(t.Context(), goodToken), &pb.GetItemRequest{})
	require.Error(t, err)
	accepted := p.logs.next(t, "вызов")
	assert.Equal(t, string(p.users["A"]), accepted["user_id"])

	_, err = vault.GetItem(withToken(t.Context(), "forged"), &pb.GetItemRequest{})
	require.Error(t, err)
	rejected := p.logs.next(t, "вызов")
	assert.Equal(t, "Unauthenticated", rejected["code"])
	assert.NotContains(t, rejected, "user_id")

	p.vault.EXPECT().ListItems(mock.Anything, domain.ItemType(0)).Return(itemsOf(nil, nil))
	stream, err := vault.ListItems(withToken(t.Context(), goodToken), &pb.ListItemsRequest{})
	require.NoError(t, err)
	_, err = stream.Recv()
	require.ErrorIs(t, err, io.EOF)
	streamed := p.logs.next(t, "вызов")
	assert.Equal(t, pb.Vault_ListItems_FullMethodName, streamed["method"])
	assert.Equal(t, string(p.users["A"]), streamed["user_id"])

	for _, line := range []map[string]any{accepted, rejected, streamed} {
		raw, err := json.Marshal(line)
		require.NoError(t, err)
		assert.NotContains(t, string(raw), goodToken)
		assert.NotContains(t, string(raw), "forged")
	}
}
