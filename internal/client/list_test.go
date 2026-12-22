package client

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/mgfan1/gophkeeper/internal/crypto"
	pb "github.com/mgfan1/gophkeeper/internal/proto"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

func sealedItem(t *testing.T, record vault.Record) *pb.Item {
	t.Helper()

	id := vault.NewItemID()
	plaintext, err := vault.Marshal(record)
	require.NoError(t, err)
	sealed, err := crypto.SealRecord(testRecordKey, id, string(record.Type), plaintext)
	require.NoError(t, err)
	return pb.Item_builder{
		Id: id, Type: protoTypes[record.Type], Data: sealed, Version: 1, UpdatedAt: timestamppb.New(testUpdatedAt),
	}.Build()
}

func listAll(ctx context.Context, c *Client, typ vault.Type) ([]Item, error) {
	var items []Item
	for item, err := range c.ListRecords(ctx, testRecordKey, typ) {
		if err != nil {
			return items, err
		}
		items = append(items, item)
	}
	return items, nil
}

func sendAll(items ...*pb.Item) func(*pb.ListItemsRequest, grpc.ServerStreamingServer[pb.Item]) error {
	return func(_ *pb.ListItemsRequest, stream grpc.ServerStreamingServer[pb.Item]) error {
		for _, item := range items {
			if err := stream.Send(item); err != nil {
				return err
			}
		}
		return nil
	}
}

func TestListRecords(t *testing.T) {
	t.Parallel()

	c, s := startClient(t, time.Second)
	good := sealedItem(t, loginRecord())
	broken := sealedItem(t, loginRecord())
	broken.SetData(sealedItem(t, loginRecord()).GetData())
	evil := sealedItem(t, loginRecord())
	evil.SetId("\x1b]52;c;" + evil.GetId()[8:])

	s.vault.EXPECT().ListItems(mock.MatchedBy(func(req *pb.ListItemsRequest) bool {
		return req.GetType() == pb.ItemType_ITEM_TYPE_LOGIN
	}), mock.Anything).RunAndReturn(sendAll(good, broken)).Once()
	s.vault.EXPECT().ListItems(mock.MatchedBy(func(req *pb.ListItemsRequest) bool {
		return req.GetType() == pb.ItemType_ITEM_TYPE_UNSPECIFIED
	}), mock.Anything).RunAndReturn(sendAll(good, evil, good)).Once()

	items, err := listAll(t.Context(), c, vault.TypeLogin)
	require.NoError(t, err)
	require.Len(t, items, 2)
	require.NoError(t, items[0].Err)
	assert.Equal(t, loginRecord(), items[0].Record)
	require.ErrorIs(t, items[1].Err, crypto.ErrDecrypt)
	assert.Equal(t, broken.GetId(), items[1].ID)

	items, err = listAll(t.Context(), c, "")
	require.ErrorIs(t, err, ErrBadID)
	assert.Len(t, items, 1)
	assert.NotContains(t, err.Error(), "\x1b")

	_, err = listAll(t.Context(), c, "photo")
	require.Error(t, err)
}

func TestListIdleTimer(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		c, s := startClient(t, 5*time.Second)
		item := sealedItem(t, loginRecord())
		s.vault.EXPECT().ListItems(mock.Anything, mock.Anything).
			RunAndReturn(func(_ *pb.ListItemsRequest, stream grpc.ServerStreamingServer[pb.Item]) error {
				for range 40 {
					time.Sleep(2 * time.Second)
					if err := stream.Send(item); err != nil {
						return err
					}
				}
				return nil
			}).Once()
		s.vault.EXPECT().ListItems(mock.Anything, mock.Anything).
			RunAndReturn(func(_ *pb.ListItemsRequest, stream grpc.ServerStreamingServer[pb.Item]) error {
				if err := sendAll(item, item)(nil, stream); err != nil {
					return err
				}
				<-stream.Context().Done()
				return stream.Context().Err()
			}).Once()

		start := time.Now()
		items, err := listAll(t.Context(), c, "")
		require.NoError(t, err)
		assert.Len(t, items, 40)
		assert.Equal(t, 80*time.Second, time.Since(start))

		start = time.Now()
		items, err = listAll(t.Context(), c, "")
		require.ErrorIs(t, err, ErrTimeout)
		assert.Len(t, items, 2)
		assert.Equal(t, 5*time.Second, time.Since(start))
	})
}
