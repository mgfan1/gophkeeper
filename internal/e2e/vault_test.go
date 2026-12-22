package e2e

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/mgfan1/gophkeeper/internal/certgen"
	"github.com/mgfan1/gophkeeper/internal/domain"
	"github.com/mgfan1/gophkeeper/internal/pgtest"
	pb "github.com/mgfan1/gophkeeper/internal/proto"
)

func newOwner(t *testing.T, c client) context.Context {
	t.Helper()

	resp, err := c.register(t, randomLogin(t), authKey(1))
	require.NoError(t, err)
	return withToken(t.Context(), resp.GetToken())
}

func createRecord(ctx context.Context, t *testing.T, c client, data []byte) string {
	t.Helper()

	id := string(domain.NewUserID())
	resp, err := c.vault.CreateItem(ctx, pb.CreateItemRequest_builder{
		Id: id, Type: pb.ItemType_ITEM_TYPE_LOGIN, Data: data,
	}.Build())
	require.NoError(t, err)
	require.Equal(t, int64(1), resp.GetVersion())
	return id
}

func updateRequest(id string, expected int64, data []byte) *pb.UpdateItemRequest {
	return pb.UpdateItemRequest_builder{Id: id, ExpectedVersion: proto.Int64(expected), Data: data}.Build()
}

func TestTwoClientsConflict(t *testing.T) {
	t.Parallel()

	srv := launch(t, pgtest.DSN(t))
	first, second := srv.connect(t), srv.connect(t)
	login := randomLogin(t)
	registered, err := first.register(t, login, authKey(1))
	require.NoError(t, err)
	loggedIn, err := second.login(t, login, authKey(1))
	require.NoError(t, err)
	firstCtx := withToken(t.Context(), registered.GetToken())
	secondCtx := withToken(t.Context(), loggedIn.GetToken())
	id := createRecord(firstCtx, t, first, []byte("v1"))

	item, err := second.vault.GetItem(secondCtx, pb.GetItemRequest_builder{Id: id}.Build())
	require.NoError(t, err)
	require.Equal(t, int64(1), item.GetVersion())

	resp, err := first.vault.UpdateItem(firstCtx, updateRequest(id, 1, []byte("first")))
	require.NoError(t, err)
	assert.Equal(t, int64(2), resp.GetVersion())

	_, err = second.vault.UpdateItem(secondCtx, updateRequest(id, item.GetVersion(), []byte("second")))
	st, _ := status.FromError(err)
	assert.Equal(t, codes.Aborted, st.Code())
	assert.Equal(t, "запись изменили на другом устройстве, повторите команду", st.Message())

	item, err = second.vault.GetItem(secondCtx, pb.GetItemRequest_builder{Id: id}.Build())
	require.NoError(t, err)
	assert.Equal(t, int64(2), item.GetVersion())
	assert.Equal(t, []byte("first"), item.GetData())

	resp, err = second.vault.UpdateItem(secondCtx, updateRequest(id, item.GetVersion(), []byte("second")))
	require.NoError(t, err)
	assert.Equal(t, int64(3), resp.GetVersion())

	stranger := newOwner(t, first)
	stream, err := first.vault.ListItems(stranger, &pb.ListItemsRequest{})
	require.NoError(t, err)
	_, err = stream.Recv()
	require.ErrorIs(t, err, io.EOF)

	_, err = first.vault.GetItem(stranger, pb.GetItemRequest_builder{Id: id}.Build())
	assert.Equal(t, codes.NotFound, status.Code(err))

	stream, err = second.vault.ListItems(secondCtx, &pb.ListItemsRequest{})
	require.NoError(t, err)
	listed, err := stream.Recv()
	require.NoError(t, err)
	assert.Equal(t, id, listed.GetId())
}

type forwarder struct {
	pb.UnimplementedVaultServer
	target pb.VaultClient

	mu        sync.Mutex
	calls     int
	first     *pb.ItemVersion
	firstErr  error
	forwarded chan struct{}
}

func (f *forwarder) UpdateItem(ctx context.Context, req *pb.UpdateItemRequest) (*pb.ItemVersion, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	out := metadata.NewOutgoingContext(ctx, metadata.Pairs("authorization", md.Get("authorization")[0]))

	f.mu.Lock()
	f.calls++
	firstCall := f.calls == 1
	f.mu.Unlock()
	if !firstCall {
		return f.target.UpdateItem(out, req)
	}

	<-ctx.Done()
	resp, err := f.target.UpdateItem(context.WithoutCancel(out), req)
	f.mu.Lock()
	f.first, f.firstErr = resp, err
	f.mu.Unlock()
	close(f.forwarded)
	return resp, err
}

func startForwarder(t *testing.T, target pb.VaultClient) (pb.VaultClient, *forwarder) {
	t.Helper()

	bundle, err := certgen.Issue([]string{"localhost"})
	require.NoError(t, err)
	cert, err := bundle.ServerCertificate()
	require.NoError(t, err)
	srv := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	})))
	fwd := &forwarder{target: target, forwarded: make(chan struct{})}
	pb.RegisterVaultServer(srv, fwd)
	lis, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{
		RootCAs:    bundle.CertPool(),
		ServerName: "localhost",
		MinVersion: tls.VersionTLS12,
	})))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return pb.NewVaultClient(conn), fwd
}

func TestLostUpdateResponse(t *testing.T) {
	t.Parallel()

	target := startServer(t, pgtest.DSN(t))
	ctx := newOwner(t, target)
	id := createRecord(ctx, t, target, []byte("v1"))
	proxy, fwd := startForwarder(t, target.vault)
	data := bytes.Repeat([]byte("v2"), 100)

	short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	_, err := proxy.UpdateItem(short, updateRequest(id, 1, data))
	require.Equal(t, codes.DeadlineExceeded, status.Code(err))

	select {
	case <-fwd.forwarded:
	case <-t.Context().Done():
		require.FailNow(t, "первый вызов не дошёл до сервера")
	}
	require.NoError(t, fwd.firstErr)
	item, err := target.vault.GetItem(ctx, pb.GetItemRequest_builder{Id: id}.Build())
	require.NoError(t, err)
	require.Equal(t, int64(2), item.GetVersion())

	retry, err := proxy.UpdateItem(ctx, updateRequest(id, 1, data))
	require.NoError(t, err)
	assert.True(t, proto.Equal(fwd.first, retry), "повтор %v, первый ответ %v", retry, fwd.first)

	item, err = target.vault.GetItem(ctx, pb.GetItemRequest_builder{Id: id}.Build())
	require.NoError(t, err)
	assert.Equal(t, int64(2), item.GetVersion())
	assert.Equal(t, data, item.GetData())

	other := bytes.Repeat([]byte("v3"), 100)
	_, err = proxy.UpdateItem(ctx, updateRequest(id, 1, other))
	assert.Equal(t, codes.Aborted, status.Code(err))
}
