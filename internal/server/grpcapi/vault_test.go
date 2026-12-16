package grpcapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/mgfan1/gophkeeper/internal/domain"
	pb "github.com/mgfan1/gophkeeper/internal/proto"
)

var (
	testItemID = domain.ItemID("3f2504e0-4f89-41d3-9a0c-0305e82c3301")
	testData   = bytes.Repeat([]byte{7}, 300)
)

func itemsOf(items []domain.Item, err error) iter.Seq2[domain.Item, error] {
	return func(yield func(domain.Item, error) bool) {
		for _, item := range items {
			if !yield(item, nil) {
				return
			}
		}
		if err != nil {
			yield(domain.Item{}, err)
		}
	}
}

func startVault(t *testing.T) (pb.VaultClient, *mockVaultService, logLines) {
	t.Helper()

	service := newMockVaultService(t)
	conn, logs := startServer(t, func(srv *grpc.Server) { pb.RegisterVaultServer(srv, NewVaultServer(service)) }, nil, nil)
	return pb.NewVaultClient(conn), service, logs
}

func requireStatus(t *testing.T, err error, code codes.Code, message string) {
	t.Helper()

	st, _ := status.FromError(err)
	assert.Equal(t, code, st.Code())
	assert.Equal(t, message, st.Message())
}

func testItem(n int) domain.Item {
	return domain.Item{
		ID:        domain.ItemID(fmt.Sprintf("3f2504e0-4f89-41d3-9a0c-0305e82c330%d", n)),
		Type:      domain.ItemCard,
		Data:      []byte(fmt.Sprint(n)),
		Version:   int64(n),
		FileSize:  0,
		UpdatedAt: time.Date(2026, 12, 15, 9, n, 0, 0, time.UTC),
	}
}

func TestCreateItemSaves(t *testing.T) {
	t.Parallel()

	client, service, _ := startVault(t)
	full := bytes.Repeat([]byte{1}, domain.MaxItemData)
	service.EXPECT().CreateItem(mock.Anything, testItemID, domain.ItemLogin, testData).Return(1, nil)
	service.EXPECT().CreateItem(mock.Anything, testItemID, domain.ItemOTP, full).Return(1, nil)

	resp, err := client.CreateItem(t.Context(), pb.CreateItemRequest_builder{
		Id: string(testItemID), Type: pb.ItemType_ITEM_TYPE_LOGIN, Data: testData,
	}.Build())
	require.NoError(t, err)
	assert.Equal(t, string(testItemID), resp.GetId())
	assert.Equal(t, int64(1), resp.GetVersion())

	_, err = client.CreateItem(t.Context(), pb.CreateItemRequest_builder{
		Id: string(testItemID), Type: pb.ItemType_ITEM_TYPE_OTP, Data: full,
	}.Build())
	require.NoError(t, err)
}

func TestCreateItemRejectsInput(t *testing.T) {
	t.Parallel()

	client, _, _ := startVault(t)
	valid := func() *pb.CreateItemRequest {
		return pb.CreateItemRequest_builder{Id: string(testItemID), Type: pb.ItemType_ITEM_TYPE_LOGIN, Data: testData}.Build()
	}
	tests := map[string]func(req *pb.CreateItemRequest){
		"id в верхнем регистре": func(req *pb.CreateItemRequest) { req.SetId(strings.ToUpper(string(testItemID))) },
		"id не UUID":            func(req *pb.CreateItemRequest) { req.SetId("abc") },
		"UUID без дефисов": func(req *pb.CreateItemRequest) {
			req.SetId(strings.ReplaceAll(string(testItemID), "-", ""))
		},
		"тип не задан":    func(req *pb.CreateItemRequest) { req.SetType(pb.ItemType_ITEM_TYPE_UNSPECIFIED) },
		"тип файл":        func(req *pb.CreateItemRequest) { req.SetType(pb.ItemType_ITEM_TYPE_FILE) },
		"неизвестный тип": func(req *pb.CreateItemRequest) { req.SetType(pb.ItemType(65537)) },
		"пустые данные":   func(req *pb.CreateItemRequest) { req.SetData(nil) },
		"данные 64 КиБ+1": func(req *pb.CreateItemRequest) { req.SetData(make([]byte, domain.MaxItemData+1)) },
	}
	for name, change := range tests {
		req := valid()
		change(req)
		_, err := client.CreateItem(t.Context(), req)
		assert.Equal(t, codes.InvalidArgument, status.Code(err), name)
	}
}

func TestUpdateAndDeleteRejectInput(t *testing.T) {
	t.Parallel()

	client, _, _ := startVault(t)
	updates := map[string]*pb.UpdateItemRequest{
		"нет ожидаемой версии": pb.UpdateItemRequest_builder{Id: string(testItemID), Data: testData}.Build(),
		"версия 0": pb.UpdateItemRequest_builder{
			Id: string(testItemID), ExpectedVersion: proto.Int64(0), Data: testData,
		}.Build(),
		"id в верхнем регистре": pb.UpdateItemRequest_builder{
			Id: strings.ToUpper(string(testItemID)), ExpectedVersion: proto.Int64(1), Data: testData,
		}.Build(),
		"пустые данные": pb.UpdateItemRequest_builder{Id: string(testItemID), ExpectedVersion: proto.Int64(1)}.Build(),
	}
	for name, req := range updates {
		_, err := client.UpdateItem(t.Context(), req)
		assert.Equal(t, codes.InvalidArgument, status.Code(err), name)
	}

	deletes := map[string]*pb.DeleteItemRequest{
		"нет ожидаемой версии": pb.DeleteItemRequest_builder{Id: string(testItemID)}.Build(),
		"версия -1":            pb.DeleteItemRequest_builder{Id: string(testItemID), ExpectedVersion: proto.Int64(-1)}.Build(),
		"id не UUID":           pb.DeleteItemRequest_builder{Id: "abc", ExpectedVersion: proto.Int64(1)}.Build(),
	}
	for name, req := range deletes {
		_, err := client.DeleteItem(t.Context(), req)
		assert.Equal(t, codes.InvalidArgument, status.Code(err), name)
	}

	_, err := client.GetItem(t.Context(), pb.GetItemRequest_builder{Id: strings.ToUpper(string(testItemID))}.Build())
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestUpdateAndDeleteItem(t *testing.T) {
	t.Parallel()

	client, service, _ := startVault(t)
	service.EXPECT().UpdateItem(mock.Anything, testItemID, int64(3), testData).Return(4, nil)
	service.EXPECT().DeleteItem(mock.Anything, testItemID, int64(4)).Return(nil)

	resp, err := client.UpdateItem(t.Context(), pb.UpdateItemRequest_builder{
		Id: string(testItemID), ExpectedVersion: proto.Int64(3), Data: testData,
	}.Build())
	require.NoError(t, err)
	assert.Equal(t, int64(4), resp.GetVersion())

	_, err = client.DeleteItem(t.Context(), pb.DeleteItemRequest_builder{
		Id: string(testItemID), ExpectedVersion: proto.Int64(4),
	}.Build())
	require.NoError(t, err)
}

func TestVaultServiceErrors(t *testing.T) {
	t.Parallel()

	client, service, logs := startVault(t)
	update := pb.UpdateItemRequest_builder{Id: string(testItemID), ExpectedVersion: proto.Int64(1), Data: testData}.Build()
	remove := pb.DeleteItemRequest_builder{Id: string(testItemID), ExpectedVersion: proto.Int64(1)}.Build()
	create := pb.CreateItemRequest_builder{Id: string(testItemID), Type: pb.ItemType_ITEM_TYPE_TEXT, Data: testData}.Build()

	service.EXPECT().CreateItem(mock.Anything, testItemID, domain.ItemText, testData).
		Return(0, domain.ErrAlreadyExists).Once()
	_, err := client.CreateItem(t.Context(), create)
	requireStatus(t, err, codes.AlreadyExists, "запись с таким id уже есть")

	service.EXPECT().CreateItem(mock.Anything, testItemID, domain.ItemText, testData).
		Return(0, domain.ErrUnauthenticated).Once()
	_, err = client.CreateItem(t.Context(), create)
	requireStatus(t, err, codes.Unauthenticated, "сессия недействительна, выполните gophkeeper login")

	service.EXPECT().UpdateItem(mock.Anything, testItemID, int64(1), testData).Return(0, domain.ErrConflict).Once()
	_, err = client.UpdateItem(t.Context(), update)
	requireStatus(t, err, codes.Aborted, "запись изменили на другом устройстве, повторите команду")

	service.EXPECT().UpdateItem(mock.Anything, testItemID, int64(1), testData).Return(0, domain.ErrBusy).Once()
	_, err = client.UpdateItem(t.Context(), update)
	requireStatus(t, err, codes.Aborted, "запись сейчас меняется на другом устройстве, повторите позже")

	service.EXPECT().DeleteItem(mock.Anything, testItemID, int64(1)).Return(domain.ErrNotFound).Once()
	_, err = client.DeleteItem(t.Context(), remove)
	requireStatus(t, err, codes.NotFound, "запись не найдена")

	service.EXPECT().GetItem(mock.Anything, testItemID).Return(domain.Item{}, errors.New("pool closed")).Once()
	_, err = client.GetItem(t.Context(), pb.GetItemRequest_builder{Id: string(testItemID)}.Build())
	requireStatus(t, err, codes.Internal, "внутренняя ошибка сервера")
	for {
		line := logs.next(t, "вызов")
		if line["code"] == "Internal" {
			assert.Equal(t, "pool closed", line["error"])
			break
		}
	}
}

func TestGetItem(t *testing.T) {
	t.Parallel()

	client, service, _ := startVault(t)
	item := testItem(3)
	item.Type, item.FileSize = domain.ItemFile, 1<<20
	service.EXPECT().GetItem(mock.Anything, item.ID).Return(item, nil)

	got, err := client.GetItem(t.Context(), pb.GetItemRequest_builder{Id: string(item.ID)}.Build())

	require.NoError(t, err)
	assert.Equal(t, string(item.ID), got.GetId())
	assert.Equal(t, pb.ItemType_ITEM_TYPE_FILE, got.GetType())
	assert.Equal(t, item.Data, got.GetData())
	assert.Equal(t, int64(3), got.GetVersion())
	assert.Equal(t, int64(1<<20), got.GetFileSize())
	assert.True(t, item.UpdatedAt.Equal(got.GetUpdatedAt().AsTime()))
}

func receiveAll(t *testing.T, stream grpc.ServerStreamingClient[pb.Item]) ([]string, error) {
	t.Helper()

	var ids []string
	for {
		item, err := stream.Recv()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return ids, nil
			}
			return ids, err
		}
		ids = append(ids, item.GetId())
	}
}

func TestListItems(t *testing.T) {
	t.Parallel()

	client, service, logs := startVault(t)
	items := []domain.Item{testItem(3), testItem(2), testItem(1)}

	t.Run("все записи", func(t *testing.T) {
		service.EXPECT().ListItems(mock.Anything, domain.ItemType(0)).Return(itemsOf(items, nil)).Once()
		stream, err := client.ListItems(t.Context(), &pb.ListItemsRequest{})
		require.NoError(t, err)

		ids, err := receiveAll(t, stream)
		require.NoError(t, err)
		assert.Equal(t, []string{string(items[0].ID), string(items[1].ID), string(items[2].ID)}, ids)
	})

	t.Run("ошибка на второй записи", func(t *testing.T) {
		service.EXPECT().ListItems(mock.Anything, domain.ItemCard).
			Return(itemsOf(items[:1], errors.New("conn reset"))).Once()
		stream, err := client.ListItems(t.Context(), pb.ListItemsRequest_builder{Type: pb.ItemType_ITEM_TYPE_CARD}.Build())
		require.NoError(t, err)

		ids, err := receiveAll(t, stream)
		assert.Equal(t, []string{string(items[0].ID)}, ids)
		requireStatus(t, err, codes.Internal, "внутренняя ошибка сервера")
		for {
			line := logs.next(t, "вызов")
			if line["code"] == "Internal" {
				assert.Equal(t, pb.Vault_ListItems_FullMethodName, line["method"])
				assert.Equal(t, "conn reset", line["error"])
				break
			}
		}
	})

	t.Run("неизвестный тип", func(t *testing.T) {
		stream, err := client.ListItems(t.Context(), pb.ListItemsRequest_builder{Type: pb.ItemType(9)}.Build())
		require.NoError(t, err)
		_, err = stream.Recv()
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
	})
}

func TestListItemsCanceledByClient(t *testing.T) {
	t.Parallel()

	client, service, logs := startVault(t)
	stopped := make(chan struct{})
	service.EXPECT().ListItems(mock.Anything, domain.ItemType(0)).
		RunAndReturn(func(ctx context.Context, _ domain.ItemType) iter.Seq2[domain.Item, error] {
			return func(yield func(domain.Item, error) bool) {
				defer close(stopped)
				if !yield(testItem(1), nil) {
					return
				}
				<-ctx.Done()
				yield(domain.Item{}, ctx.Err())
			}
		})

	ctx, cancel := context.WithCancel(t.Context())
	stream, err := client.ListItems(ctx, &pb.ListItemsRequest{})
	require.NoError(t, err)
	_, err = stream.Recv()
	require.NoError(t, err)
	cancel()
	_, err = stream.Recv()
	assert.Equal(t, codes.Canceled, status.Code(err))

	select {
	case <-stopped:
	case <-t.Context().Done():
		require.FailNow(t, "итератор не завершился после отмены")
	}
	assert.Equal(t, "Canceled", logs.next(t, "вызов")["code"])
}

func TestUploadFileUnimplemented(t *testing.T) {
	t.Parallel()

	client, _, _ := startVault(t)
	stream, err := client.UploadFile(t.Context())
	require.NoError(t, err)
	_, err = stream.CloseAndRecv()
	assert.Equal(t, codes.Unimplemented, status.Code(err))
}
