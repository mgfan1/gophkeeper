package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/mgfan1/gophkeeper/internal/crypto"
	pb "github.com/mgfan1/gophkeeper/internal/proto"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

var (
	testRecordKey = bytes.Repeat([]byte{5}, 32)
	testAuthKey   = bytes.Repeat([]byte{6}, 32)
	testUpdatedAt = time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
)

type fakeServer struct {
	auth  *mockAuthServer
	vault *mockVaultServer
}

func startClient(t *testing.T, timeout time.Duration) (*Client, fakeServer) {
	t.Helper()

	bundle := issue(t, "localhost", "127.0.0.1", "::1")
	cert, err := bundle.ServerCertificate()
	require.NoError(t, err)
	s := fakeServer{auth: newMockAuthServer(t), vault: newMockVaultServer(t)}
	srv := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{
		Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12,
	})))
	pb.RegisterAuthServer(srv, s.auth)
	pb.RegisterVaultServer(srv, s.vault)
	lis := bufconn.Listen(4 << 20)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	c, err := New("localhost:3200", writeCA(t, bundle), timeout,
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Close() })
	return c, s
}

func loginRecord() vault.Record {
	return vault.Record{
		Type: vault.TypeLogin, Name: "почта",
		Login: &vault.Login{Username: "alice", Password: "hunter22", URL: "https://mail.example.com"},
	}
}

type stored struct {
	mu    sync.Mutex
	items map[string]*pb.Item
}

func (s *stored) create(_ context.Context, req *pb.CreateItemRequest) (*pb.ItemVersion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[req.GetId()] = pb.Item_builder{
		Id: req.GetId(), Type: req.GetType(), Data: req.GetData(), Version: 1, UpdatedAt: timestamppb.New(testUpdatedAt),
	}.Build()
	return pb.ItemVersion_builder{Id: req.GetId(), Version: 1}.Build(), nil
}

func (s *stored) get(_ context.Context, req *pb.GetItemRequest) (*pb.Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.items[req.GetId()]
	if !ok {
		return nil, status.Error(codes.NotFound, "запись не найдена")
	}
	return item, nil
}

func TestRegisterAndLogin(t *testing.T) {
	t.Parallel()

	c, s := startClient(t, time.Second)
	expires := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	resp := pb.TokenResponse_builder{Token: "tok", ExpiresAt: timestamppb.New(expires)}.Build()
	s.auth.EXPECT().Register(mock.Anything, mock.MatchedBy(func(req *pb.RegisterRequest) bool {
		return req.GetLogin() == "alice" && bytes.Equal(req.GetAuthKey(), testAuthKey)
	})).Return(resp, nil)
	s.auth.EXPECT().Login(mock.Anything, mock.MatchedBy(func(req *pb.LoginRequest) bool {
		return req.GetLogin() == "alice"
	})).Return(resp, nil)

	grant, err := c.Register(t.Context(), " Alice ", testAuthKey)
	require.NoError(t, err)
	assert.Equal(t, Grant{Token: "tok", ExpiresAt: expires}, grant)

	grant, err = c.Login(t.Context(), "ALICE", testAuthKey)
	require.NoError(t, err)
	assert.Equal(t, "tok", grant.Token)

	_, err = c.Login(t.Context(), "a", testAuthKey)
	require.Error(t, err)
}

const exampleKey = "JBSWY3DPEHPK3PXP"

func TestRecordRoundTrip(t *testing.T) {
	t.Parallel()

	c, s := startClient(t, time.Second)
	db := &stored{items: map[string]*pb.Item{}}
	s.vault.EXPECT().CreateItem(mock.Anything, mock.Anything).RunAndReturn(db.create)
	s.vault.EXPECT().GetItem(mock.Anything, mock.Anything).RunAndReturn(db.get)
	c.SetToken("tok")

	records := []vault.Record{
		loginRecord(),
		{Type: vault.TypeText, Name: "заметка", Text: &vault.Text{Text: "текст"}},
		{Type: vault.TypeCard, Name: "карта", Card: &vault.Card{Number: "4111111111111111", Holder: "A", Expiry: "12/29"}},
		{Type: vault.TypeOTP, Name: "второй фактор", OTP: &vault.OTP{Secret: exampleKey, Issuer: "Почта", Digits: 6}},
	}
	for _, record := range records {
		id, err := c.CreateRecord(t.Context(), testRecordKey, record)
		require.NoError(t, err)
		assert.True(t, vault.ValidItemID(id))

		item, err := c.GetRecord(t.Context(), testRecordKey, id)
		require.NoError(t, err)
		assert.Equal(t, record, item.Record)
		assert.Equal(t, record.Type, item.Type)
		assert.Equal(t, int64(1), item.Version)
		assert.True(t, testUpdatedAt.Equal(item.UpdatedAt))
	}

	for _, item := range db.items {
		assert.NotContains(t, string(item.GetData()), "hunter22")
		assert.NotContains(t, string(item.GetData()), "почта")
		assert.NotContains(t, string(item.GetData()), exampleKey)
	}
	var otpItems int
	for _, item := range db.items {
		if item.GetType() == pb.ItemType_ITEM_TYPE_OTP {
			otpItems++
		}
	}
	assert.Equal(t, 1, otpItems)
}

func TestListOTPType(t *testing.T) {
	t.Parallel()

	c, s := startClient(t, time.Second)
	s.vault.EXPECT().ListItems(mock.MatchedBy(func(req *pb.ListItemsRequest) bool {
		return req.GetType() == pb.ItemType_ITEM_TYPE_OTP
	}), mock.Anything).Return(nil)

	items, err := listAll(t.Context(), c, vault.TypeOTP)

	require.NoError(t, err)
	assert.Empty(t, items)
}

func TestTokenInMetadata(t *testing.T) {
	t.Parallel()

	c, s := startClient(t, time.Second)
	var got []string
	s.vault.EXPECT().GetItem(mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, _ *pb.GetItemRequest) (*pb.Item, error) {
			md, _ := metadata.FromIncomingContext(ctx)
			got = md.Get("authorization")
			return nil, status.Error(codes.NotFound, "x")
		})
	c.SetToken("session-token")

	_, err := c.GetRecord(t.Context(), testRecordKey, vault.NewItemID())

	require.ErrorIs(t, err, ErrNotFound)
	assert.Equal(t, []string{"Bearer session-token"}, got)
}

func TestSwappedData(t *testing.T) {
	t.Parallel()

	c, s := startClient(t, time.Second)
	db := &stored{items: map[string]*pb.Item{}}
	s.vault.EXPECT().CreateItem(mock.Anything, mock.Anything).RunAndReturn(db.create)
	s.vault.EXPECT().GetItem(mock.Anything, mock.Anything).RunAndReturn(db.get)

	first, err := c.CreateRecord(t.Context(), testRecordKey, loginRecord())
	require.NoError(t, err)
	second, err := c.CreateRecord(t.Context(), testRecordKey, loginRecord())
	require.NoError(t, err)
	db.items[first].SetData(db.items[second].GetData())

	_, err = c.GetRecord(t.Context(), testRecordKey, first)
	require.ErrorIs(t, err, crypto.ErrDecrypt)
}

func TestRecordTooLarge(t *testing.T) {
	t.Parallel()

	c, _ := startClient(t, time.Second)
	record := vault.Record{Type: vault.TypeText, Name: "журнал", Text: &vault.Text{Text: strings.Repeat("x", 65500)}}

	_, err := c.CreateRecord(t.Context(), testRecordKey, record)

	require.ErrorIs(t, err, ErrRecordTooLarge)
}

func TestForeignAndBadIDs(t *testing.T) {
	t.Parallel()

	c, s := startClient(t, time.Second)
	requested, other := vault.NewItemID(), vault.NewItemID()
	s.vault.EXPECT().GetItem(mock.Anything, mock.MatchedBy(func(req *pb.GetItemRequest) bool {
		return req.GetId() == requested
	})).Return(pb.Item_builder{Id: other, Type: pb.ItemType_ITEM_TYPE_LOGIN}.Build(), nil)
	evil := "\x1b]52;c;" + requested[8:]
	s.vault.EXPECT().GetItem(mock.Anything, mock.MatchedBy(func(req *pb.GetItemRequest) bool {
		return req.GetId() == other
	})).Return(pb.Item_builder{Id: evil, Type: pb.ItemType_ITEM_TYPE_LOGIN}.Build(), nil)
	s.vault.EXPECT().CreateItem(mock.Anything, mock.Anything).Return(pb.ItemVersion_builder{Id: evil, Version: 1}.Build(), nil)

	_, err := c.GetRecord(t.Context(), testRecordKey, requested)
	require.ErrorIs(t, err, ErrForeignItem)

	_, err = c.GetRecord(t.Context(), testRecordKey, other)
	require.ErrorIs(t, err, ErrBadID)
	assert.NotContains(t, err.Error(), "\x1b")

	_, err = c.CreateRecord(t.Context(), testRecordKey, loginRecord())
	require.ErrorIs(t, err, ErrBadID)
}

func TestRetryOnUnavailable(t *testing.T) {
	t.Parallel()

	c, s := startClient(t, 5*time.Second)
	resp := pb.TokenResponse_builder{Token: "tok"}.Build()
	s.auth.EXPECT().Login(mock.Anything, mock.Anything).Return(nil, status.Error(codes.Unavailable, "restart")).Once()
	s.auth.EXPECT().Login(mock.Anything, mock.Anything).Return(resp, nil).Once()
	s.auth.EXPECT().Register(mock.Anything, mock.Anything).Return(nil, status.Error(codes.Unavailable, "restart")).Once()

	grant, err := c.Login(t.Context(), "alice", testAuthKey)
	require.NoError(t, err)
	assert.Equal(t, "tok", grant.Token)

	_, err = c.Register(t.Context(), "alice", testAuthKey)
	require.ErrorIs(t, err, ErrUnavailable)
}

func TestResponseOverLimit(t *testing.T) {
	t.Parallel()

	c, s := startClient(t, time.Second)
	id := vault.NewItemID()
	s.vault.EXPECT().GetItem(mock.Anything, mock.Anything).
		Return(pb.Item_builder{Id: id, Type: pb.ItemType_ITEM_TYPE_TEXT, Data: make([]byte, 2<<20)}.Build(), nil)

	_, err := c.GetRecord(t.Context(), testRecordKey, id)

	require.ErrorIs(t, err, ErrTooLarge)
}

type lostFirst struct {
	mu    sync.Mutex
	calls int
	data  [][]byte
}

func (l *lostFirst) call(ctx context.Context, data []byte) bool {
	l.mu.Lock()
	l.calls++
	first := l.calls == 1
	l.data = append(l.data, data)
	l.mu.Unlock()
	if first {
		<-ctx.Done()
	}
	return first
}

func (l *lostFirst) snapshot() (int, [][]byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.calls, l.data
}

func TestRetryAfterLostResponse(t *testing.T) {
	t.Parallel()

	t.Run("создание", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c, s := startClient(t, time.Second)
			var lost lostFirst
			var mu sync.Mutex
			var ids []string
			s.vault.EXPECT().CreateItem(mock.Anything, mock.Anything).
				RunAndReturn(func(ctx context.Context, req *pb.CreateItemRequest) (*pb.ItemVersion, error) {
					mu.Lock()
					ids = append(ids, req.GetId())
					mu.Unlock()
					if lost.call(ctx, req.GetData()) {
						return nil, ctx.Err()
					}
					return pb.ItemVersion_builder{Id: req.GetId(), Version: 1}.Build(), nil
				})

			id, err := c.CreateRecord(t.Context(), testRecordKey, loginRecord())

			require.NoError(t, err)
			calls, data := lost.snapshot()
			require.Equal(t, 2, calls)
			assert.Equal(t, data[0], data[1])
			mu.Lock()
			defer mu.Unlock()
			assert.Equal(t, []string{id, id}, ids)
		})
	})

	t.Run("правка", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c, s := startClient(t, time.Second)
			var lost lostFirst
			s.vault.EXPECT().UpdateItem(mock.Anything, mock.Anything).
				RunAndReturn(func(ctx context.Context, req *pb.UpdateItemRequest) (*pb.ItemVersion, error) {
					if lost.call(ctx, req.GetData()) {
						return nil, ctx.Err()
					}
					return pb.ItemVersion_builder{Id: req.GetId(), Version: 2}.Build(), nil
				})

			version, err := c.UpdateRecord(t.Context(), testRecordKey, vault.NewItemID(), 1, loginRecord())

			require.NoError(t, err)
			assert.Equal(t, int64(2), version)
			calls, data := lost.snapshot()
			require.Equal(t, 2, calls)
			assert.Equal(t, data[0], data[1])
		})
	})

	t.Run("удаление", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c, s := startClient(t, time.Second)
			var lost lostFirst
			s.vault.EXPECT().DeleteItem(mock.Anything, mock.Anything).
				RunAndReturn(func(ctx context.Context, _ *pb.DeleteItemRequest) (*pb.DeleteItemResponse, error) {
					if lost.call(ctx, nil) {
						return nil, ctx.Err()
					}
					return nil, status.Error(codes.NotFound, "запись не найдена")
				})

			require.NoError(t, c.DeleteRecord(t.Context(), vault.NewItemID(), 1))
			calls, _ := lost.snapshot()
			assert.Equal(t, 2, calls)
		})
	})

	t.Run("удаление без записи", func(t *testing.T) {
		c, s := startClient(t, time.Second)
		s.vault.EXPECT().DeleteItem(mock.Anything, mock.Anything).
			Return(nil, status.Error(codes.NotFound, "запись не найдена")).Once()

		require.ErrorIs(t, c.DeleteRecord(t.Context(), vault.NewItemID(), 1), ErrNotFound)
	})

	t.Run("срок истёк", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c, s := startClient(t, 500*time.Millisecond)
			var calls atomic.Int32
			s.vault.EXPECT().CreateItem(mock.Anything, mock.Anything).
				RunAndReturn(func(ctx context.Context, _ *pb.CreateItemRequest) (*pb.ItemVersion, error) {
					calls.Add(1)
					<-ctx.Done()
					return nil, ctx.Err()
				})

			id, err := c.CreateRecord(t.Context(), testRecordKey, loginRecord())

			require.ErrorIs(t, err, ErrTimeout)
			assert.True(t, vault.ValidItemID(id))
			assert.Equal(t, int32(2), calls.Load())
		})
	})
}

func TestRetryPolicyByMethod(t *testing.T) {
	t.Parallel()

	unavailable := status.Error(codes.Unavailable, "restart")

	t.Run("удаление без повтора по Unavailable", func(t *testing.T) {
		t.Parallel()

		c, s := startClient(t, 5*time.Second)
		s.vault.EXPECT().DeleteItem(mock.Anything, mock.Anything).Return(nil, unavailable).Once()

		require.ErrorIs(t, c.DeleteRecord(t.Context(), vault.NewItemID(), 1), ErrUnavailable)
	})

	t.Run("чтение с тремя попытками", func(t *testing.T) {
		t.Parallel()

		c, s := startClient(t, 5*time.Second)
		db := &stored{items: map[string]*pb.Item{}}
		s.vault.EXPECT().CreateItem(mock.Anything, mock.Anything).RunAndReturn(db.create)
		id, err := c.CreateRecord(t.Context(), testRecordKey, loginRecord())
		require.NoError(t, err)
		s.vault.EXPECT().GetItem(mock.Anything, mock.Anything).Return(nil, unavailable).Twice()
		s.vault.EXPECT().GetItem(mock.Anything, mock.Anything).RunAndReturn(db.get).Once()

		item, err := c.GetRecord(t.Context(), testRecordKey, id)

		require.NoError(t, err)
		assert.Equal(t, "почта", item.Record.Name)
	})

	t.Run("чтение без повтора после срока", func(t *testing.T) {
		t.Parallel()

		c, s := startClient(t, 300*time.Millisecond)
		var calls atomic.Int32
		s.vault.EXPECT().GetItem(mock.Anything, mock.Anything).
			RunAndReturn(func(ctx context.Context, _ *pb.GetItemRequest) (*pb.Item, error) {
				calls.Add(1)
				<-ctx.Done()
				return nil, ctx.Err()
			})

		_, err := c.GetRecord(t.Context(), testRecordKey, vault.NewItemID())

		require.ErrorIs(t, err, ErrTimeout)
		assert.Equal(t, int32(1), calls.Load())
	})
}

func TestUpdateRecordChecksID(t *testing.T) {
	t.Parallel()

	c, s := startClient(t, time.Second)
	id := vault.NewItemID()
	s.vault.EXPECT().UpdateItem(mock.Anything, mock.Anything).
		Return(pb.ItemVersion_builder{Id: "\x1b]52;c;" + id[8:], Version: 2}.Build(), nil)

	_, err := c.UpdateRecord(t.Context(), testRecordKey, id, 1, loginRecord())

	require.ErrorIs(t, err, ErrBadID)
	assert.NotContains(t, err.Error(), "\x1b")
}

func TestRetryRejectedAfterTimeout(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		c, s := startClient(t, 500*time.Millisecond)
		var calls atomic.Int32
		s.vault.EXPECT().CreateItem(mock.Anything, mock.Anything).
			RunAndReturn(func(ctx context.Context, _ *pb.CreateItemRequest) (*pb.ItemVersion, error) {
				if calls.Add(1) == 1 {
					<-ctx.Done()
					return nil, ctx.Err()
				}
				return nil, status.Error(codes.Unauthenticated, "сессия недействительна, выполните gophkeeper login")
			})

		id, err := c.CreateRecord(t.Context(), testRecordKey, loginRecord())

		require.ErrorIs(t, err, ErrTimeout, "исход первой попытки неизвестен, вход заново создал бы дубль")
		assert.True(t, vault.ValidItemID(id))
		assert.Equal(t, int32(2), calls.Load())
	})
}

func TestGetRecordKeepsIDOnDecryptError(t *testing.T) {
	t.Parallel()

	c, s := startClient(t, time.Second)
	db := &stored{items: map[string]*pb.Item{}}
	s.vault.EXPECT().CreateItem(mock.Anything, mock.Anything).RunAndReturn(db.create)
	s.vault.EXPECT().GetItem(mock.Anything, mock.Anything).RunAndReturn(db.get)
	id, err := c.CreateRecord(t.Context(), testRecordKey, loginRecord())
	require.NoError(t, err)

	item, err := c.GetRecord(t.Context(), make([]byte, 32), id)

	require.ErrorIs(t, err, crypto.ErrDecrypt)
	assert.Equal(t, id, item.ID)
	assert.Equal(t, int64(1), item.Version)
	assert.Equal(t, vault.TypeLogin, item.Type)
}

func TestNewRejectsBadSettings(t *testing.T) {
	t.Parallel()

	_, err := New("localhost:3200", "", 0)
	require.Error(t, err)
	_, err = New("localhost", "", time.Second)
	require.Error(t, err)
}
