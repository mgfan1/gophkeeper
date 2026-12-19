package proto

import (
	"context"
	"errors"
	"io"
	"net"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	protobuf "google.golang.org/protobuf/proto"
)

var errStorage = status.Error(codes.Internal, "storage")

func startServer(t *testing.T, auth AuthServer, vault VaultServer, opts ...grpc.ServerOption) (AuthClient, VaultClient) {
	t.Helper()

	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer(opts...)
	RegisterAuthServer(srv, auth)
	RegisterVaultServer(srv, vault)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	return NewAuthClient(conn), NewVaultClient(conn)
}

func passUnary(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	return handler(ctx, req)
}

func passStream(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
	return handler(srv, ss)
}

func TestServices(t *testing.T) {
	t.Parallel()

	variants := map[string][]grpc.ServerOption{
		"без перехватчиков": nil,
		"с перехватчиками":  {grpc.UnaryInterceptor(passUnary), grpc.StreamInterceptor(passStream)},
	}
	for name, opts := range variants {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			t.Run("ответы", func(t *testing.T) {
				t.Parallel()
				checkSuccess(t, opts)
			})
			t.Run("ошибки", func(t *testing.T) {
				t.Parallel()
				checkErrors(t, opts)
			})
		})
	}
}

func checkSuccess(t *testing.T, opts []grpc.ServerOption) {
	t.Helper()

	auth := newMockAuthServer(t)
	vault := newMockVaultServer(t)
	authClient, vaultClient := startServer(t, auth, vault, opts...)
	ctx := t.Context()
	token := TokenResponse_builder{Token: "token"}.Build()
	version := ItemVersion_builder{Id: sampleID, Version: 2}.Build()

	auth.EXPECT().Register(mock.Anything, mock.Anything).Return(token, nil)
	auth.EXPECT().Login(mock.Anything, mock.Anything).Return(token, nil)
	vault.EXPECT().CreateItem(mock.Anything, mock.Anything).Return(version, nil)
	vault.EXPECT().UpdateItem(mock.Anything, mock.Anything).Return(version, nil)
	vault.EXPECT().DeleteItem(mock.Anything, mock.Anything).Return(&DeleteItemResponse{}, nil)
	vault.EXPECT().GetItem(mock.Anything, mock.Anything).Return(sampleItem(), nil)
	vault.EXPECT().ListItems(mock.Anything, mock.Anything).RunAndReturn(
		func(_ *ListItemsRequest, stream grpc.ServerStreamingServer[Item]) error {
			for range 3 {
				if err := stream.Send(sampleItem()); err != nil {
					return err
				}
			}
			return nil
		})
	vault.EXPECT().UploadFile(mock.Anything).RunAndReturn(
		func(stream grpc.ClientStreamingServer[UploadFileRequest, ItemVersion]) error {
			var parts []case_UploadFileRequest_Part
			for {
				req, err := stream.Recv()
				if errors.Is(err, io.EOF) {
					return stream.SendAndClose(ItemVersion_builder{Id: sampleID, Version: int64(len(parts))}.Build())
				}
				if err != nil {
					return err
				}
				parts = append(parts, req.WhichPart())
			}
		})
	vault.EXPECT().DownloadFile(mock.Anything, mock.Anything).RunAndReturn(
		func(_ *DownloadFileRequest, stream grpc.ServerStreamingServer[DownloadFileResponse]) error {
			if err := stream.Send(DownloadFileResponse_builder{Header: sampleItem()}.Build()); err != nil {
				return err
			}
			for range 2 {
				if err := stream.Send(DownloadFileResponse_builder{Chunk: sampleData}.Build()); err != nil {
					return err
				}
			}
			return nil
		})

	got, err := authClient.Register(ctx, &RegisterRequest{})
	require.NoError(t, err)
	assert.Equal(t, "token", got.GetToken())
	got, err = authClient.Login(ctx, &LoginRequest{})
	require.NoError(t, err)
	assert.Equal(t, "token", got.GetToken())

	v, err := vaultClient.CreateItem(ctx, &CreateItemRequest{})
	require.NoError(t, err)
	assert.Equal(t, int64(2), v.GetVersion())
	v, err = vaultClient.UpdateItem(ctx, &UpdateItemRequest{})
	require.NoError(t, err)
	assert.Equal(t, sampleID, v.GetId())
	_, err = vaultClient.DeleteItem(ctx, &DeleteItemRequest{})
	require.NoError(t, err)
	item, err := vaultClient.GetItem(ctx, &GetItemRequest{})
	require.NoError(t, err)
	assert.True(t, protobuf.Equal(sampleItem(), item))

	list, err := vaultClient.ListItems(ctx, &ListItemsRequest{})
	require.NoError(t, err)
	assert.Len(t, receiveAll(t, list), 3)

	upload, err := vaultClient.UploadFile(ctx)
	require.NoError(t, err)
	require.NoError(t, upload.Send(UploadFileRequest_builder{Header: &FileHeader{}}.Build()))
	require.NoError(t, upload.Send(UploadFileRequest_builder{Chunk: sampleData}.Build()))
	require.NoError(t, upload.Send(UploadFileRequest_builder{Chunk: sampleData}.Build()))
	v, err = upload.CloseAndRecv()
	require.NoError(t, err)
	assert.Equal(t, int64(3), v.GetVersion())

	download, err := vaultClient.DownloadFile(ctx, &DownloadFileRequest{})
	require.NoError(t, err)
	parts := receiveAll(t, download)
	require.Len(t, parts, 3)
	assert.Equal(t, DownloadFileResponse_Header_case, parts[0].WhichPart())
	assert.Equal(t, DownloadFileResponse_Chunk_case, parts[2].WhichPart())
}

func checkErrors(t *testing.T, opts []grpc.ServerOption) {
	t.Helper()

	auth := newMockAuthServer(t)
	vault := newMockVaultServer(t)
	authClient, vaultClient := startServer(t, auth, vault, opts...)
	ctx := t.Context()

	auth.EXPECT().Register(mock.Anything, mock.Anything).Return(nil, status.Error(codes.AlreadyExists, "логин занят"))
	auth.EXPECT().Login(mock.Anything, mock.Anything).Return(nil, status.Error(codes.Unauthenticated, "нет"))
	vault.EXPECT().CreateItem(mock.Anything, mock.Anything).Return(nil, errStorage)
	vault.EXPECT().UpdateItem(mock.Anything, mock.Anything).Return(nil, errStorage)
	vault.EXPECT().DeleteItem(mock.Anything, mock.Anything).Return(nil, errStorage)
	vault.EXPECT().GetItem(mock.Anything, mock.Anything).Return(nil, errStorage)
	vault.EXPECT().ListItems(mock.Anything, mock.Anything).RunAndReturn(
		func(_ *ListItemsRequest, stream grpc.ServerStreamingServer[Item]) error {
			if err := stream.Send(sampleItem()); err != nil {
				return err
			}
			return errStorage
		})
	vault.EXPECT().UploadFile(mock.Anything).Return(errStorage)
	vault.EXPECT().DownloadFile(mock.Anything, mock.Anything).Return(errStorage)

	_, err := authClient.Register(ctx, &RegisterRequest{})
	assert.Equal(t, codes.AlreadyExists, status.Code(err))
	_, err = authClient.Login(ctx, &LoginRequest{})
	assert.Equal(t, codes.Unauthenticated, status.Code(err))
	_, err = vaultClient.CreateItem(ctx, &CreateItemRequest{})
	assert.Equal(t, codes.Internal, status.Code(err))
	_, err = vaultClient.UpdateItem(ctx, &UpdateItemRequest{})
	assert.Equal(t, codes.Internal, status.Code(err))
	_, err = vaultClient.DeleteItem(ctx, &DeleteItemRequest{})
	assert.Equal(t, codes.Internal, status.Code(err))
	_, err = vaultClient.GetItem(ctx, &GetItemRequest{})
	assert.Equal(t, codes.Internal, status.Code(err))

	list, err := vaultClient.ListItems(ctx, &ListItemsRequest{})
	require.NoError(t, err)
	_, err = list.Recv()
	require.NoError(t, err)
	_, err = list.Recv()
	assert.Equal(t, codes.Internal, status.Code(err))

	upload, err := vaultClient.UploadFile(ctx)
	require.NoError(t, err)
	_, err = upload.CloseAndRecv()
	assert.Equal(t, codes.Internal, status.Code(err))

	download, err := vaultClient.DownloadFile(ctx, &DownloadFileRequest{})
	require.NoError(t, err)
	_, err = download.Recv()
	assert.Equal(t, codes.Internal, status.Code(err))
}

func receiveAll[T any](t *testing.T, stream grpc.ServerStreamingClient[T]) []*T {
	t.Helper()

	var got []*T
	for {
		msg, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return got
		}
		require.NoError(t, err)
		got = append(got, msg)
	}
}

func TestUnimplementedServers(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	var auth UnimplementedAuthServer
	var vault UnimplementedVaultServer
	auth.testEmbeddedByValue()
	vault.testEmbeddedByValue()

	errs := []error{
		second(auth.Register(ctx, nil)),
		second(auth.Login(ctx, nil)),
		second(vault.CreateItem(ctx, nil)),
		second(vault.UpdateItem(ctx, nil)),
		second(vault.DeleteItem(ctx, nil)),
		second(vault.GetItem(ctx, nil)),
		vault.ListItems(nil, nil),
		vault.UploadFile(nil),
		vault.DownloadFile(nil, nil),
	}
	for _, err := range errs {
		assert.Equal(t, codes.Unimplemented, status.Code(err))
	}
}

func second[T any](_ T, err error) error {
	return err
}

func TestAccessors(t *testing.T) {
	t.Parallel()

	for _, tt := range sampleMessages() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			callReaders(reflect.Zero(reflect.TypeOf(tt.msg)))
			callAll(t, protobuf.Clone(tt.msg))
			callAll(t, tt.msg.ProtoReflect().New().Interface())
		})
	}

	for _, typ := range []ItemType{ItemType_ITEM_TYPE_UNSPECIFIED, ItemType_ITEM_TYPE_OTP} {
		assert.NotEmpty(t, typ.String())
		assert.Equal(t, typ, *typ.Enum())
		assert.Equal(t, typ.Descriptor(), typ.Type().Descriptor())
		assert.EqualValues(t, typ, typ.Number())
	}
}

func callReaders(v reflect.Value) {
	for i := range v.NumMethod() {
		name := v.Type().Method(i).Name
		if strings.HasPrefix(name, "Get") || strings.HasPrefix(name, "Has") || strings.HasPrefix(name, "Which") {
			v.Method(i).Call(nil)
		}
	}
}

func callAll(t *testing.T, msg protobuf.Message) {
	t.Helper()

	v := reflect.ValueOf(msg)
	callReaders(v)
	for i := range v.NumMethod() {
		method := v.Method(i)
		name := v.Type().Method(i).Name
		switch {
		case strings.HasPrefix(name, "Set"):
			method.Call([]reflect.Value{reflect.Zero(method.Type().In(0))})
		case strings.HasPrefix(name, "Clear"), name == "String", name == "ProtoMessage", name == "ProtoReflect":
			method.Call(nil)
		}
	}
	callReaders(v)
	protobuf.Reset(msg)
	assert.Empty(t, mustMarshal(t, msg))
}

func mustMarshal(t *testing.T, msg protobuf.Message) []byte {
	t.Helper()

	b, err := protobuf.Marshal(msg)
	require.NoError(t, err)
	return b
}
