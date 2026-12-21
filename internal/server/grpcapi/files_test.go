package grpcapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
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
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/mgfan1/gophkeeper/internal/domain"
	pb "github.com/mgfan1/gophkeeper/internal/proto"
)

const testFileID = "3f2504e0-4f89-41d3-9a0c-0305e82c3301"

var testLimits = FileLimits{ChunkWait: 30 * time.Second, Uploads: 10}

func headerMsg(size int64) *pb.UploadFileRequest {
	return pb.UploadFileRequest_builder{
		Header: pb.FileHeader_builder{Id: testFileID, Data: []byte("meta"), Size: size}.Build(),
	}.Build()
}

func chunkMsg(n int) *pb.UploadFileRequest {
	return pb.UploadFileRequest_builder{Chunk: bytes.Repeat([]byte{1}, n)}.Build()
}

func upload(ctx context.Context, client pb.VaultClient, msgs ...*pb.UploadFileRequest) (*pb.ItemVersion, error) {
	stream, err := client.UploadFile(ctx)
	if err != nil {
		return nil, err
	}
	for _, msg := range msgs {
		if err := stream.Send(msg); err != nil {
			break
		}
	}
	return stream.CloseAndRecv()
}

func drainChunks(next func() ([]byte, error)) ([][]byte, error) {
	var got [][]byte
	for {
		chunk, err := next()
		if errors.Is(err, io.EOF) {
			return got, nil
		}
		if err != nil {
			return got, err
		}
		got = append(got, chunk)
	}
}

func drainAndReturn(version int64) func(context.Context, domain.FileHeader, func() ([]byte, error)) (int64, error) {
	return func(_ context.Context, _ domain.FileHeader, next func() ([]byte, error)) (int64, error) {
		if _, err := drainChunks(next); err != nil {
			return 0, err
		}
		return version, nil
	}
}

func TestUploadFileSaved(t *testing.T) {
	t.Parallel()

	client, service, _ := startVault(t)
	want := domain.FileHeader{ID: testFileID, Data: []byte("meta"), Size: 65568, Expected: 2}
	service.EXPECT().UploadFile(mock.Anything, want, mock.Anything).
		RunAndReturn(func(_ context.Context, _ domain.FileHeader, next func() ([]byte, error)) (int64, error) {
			got, err := drainChunks(next)
			assert.Equal(t, [][]byte{bytes.Repeat([]byte{1}, 65552), bytes.Repeat([]byte{1}, 16)}, got)
			return 3, err
		})

	header := headerMsg(65568)
	header.GetHeader().SetExpectedVersion(2)
	resp, err := upload(t.Context(), client, header, chunkMsg(65552), chunkMsg(16))

	require.NoError(t, err)
	assert.Equal(t, testFileID, resp.GetId())
	assert.Equal(t, int64(3), resp.GetVersion())
}

func TestUploadFileRejectedByTransport(t *testing.T) {
	t.Parallel()

	zeroVersion := headerMsg(16)
	zeroVersion.GetHeader().SetExpectedVersion(0)
	badID := headerMsg(16)
	badID.GetHeader().SetId("abc")
	tests := []struct {
		name string
		msgs []*pb.UploadFileRequest
	}{
		{name: "кусок до заголовка", msgs: []*pb.UploadFileRequest{chunkMsg(16), headerMsg(16)}},
		{name: "пустой стрим"},
		{name: "размер меньше 16", msgs: []*pb.UploadFileRequest{headerMsg(15), chunkMsg(15)}},
		{name: "версия 0", msgs: []*pb.UploadFileRequest{zeroVersion, chunkMsg(16)}},
		{name: "id не UUID", msgs: []*pb.UploadFileRequest{badID, chunkMsg(16)}},
		{name: "сообщение без части", msgs: []*pb.UploadFileRequest{{}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			client, _, _ := startVault(t)
			_, err := upload(t.Context(), client, tt.msgs...)
			assert.Equal(t, codes.InvalidArgument, status.Code(err))
		})
	}
}

func TestUploadFileServiceErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		msgs     []*pb.UploadFileRequest
		err      error
		wantCode codes.Code
		wantText string
	}{
		{
			name:     "второй заголовок",
			msgs:     []*pb.UploadFileRequest{headerMsg(32), chunkMsg(16), headerMsg(32)},
			wantCode: codes.InvalidArgument,
			wantText: "второй заголовок",
		},
		{
			name:     "больше предела",
			msgs:     []*pb.UploadFileRequest{headerMsg(1025), chunkMsg(1025)},
			err:      fmt.Errorf("upload file: %w", domain.ErrTooLarge),
			wantCode: codes.ResourceExhausted,
			wantText: "размер больше допустимого",
		},
		{
			name:     "id уже занят",
			msgs:     []*pb.UploadFileRequest{headerMsg(16), chunkMsg(16)},
			err:      domain.ErrAlreadyExists,
			wantCode: codes.AlreadyExists,
			wantText: "запись с таким id уже есть",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			client, service, _ := startVault(t)
			service.EXPECT().UploadFile(mock.Anything, mock.Anything, mock.Anything).
				RunAndReturn(func(_ context.Context, _ domain.FileHeader, next func() ([]byte, error)) (int64, error) {
					if tt.err != nil {
						return 0, tt.err
					}
					_, err := drainChunks(next)
					return 0, err
				})

			_, err := upload(t.Context(), client, tt.msgs...)
			assert.Equal(t, tt.wantCode, status.Code(err))
			assert.Contains(t, status.Convert(err).Message(), tt.wantText)
		})
	}
}

func TestUploadFileCanceledByClient(t *testing.T) {
	t.Parallel()

	client, service, _ := startVault(t)
	received := make(chan struct{})
	serviceErr := make(chan error, 1)
	service.EXPECT().UploadFile(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, _ domain.FileHeader, next func() ([]byte, error)) (int64, error) {
			for range 2 {
				if _, err := next(); err != nil {
					serviceErr <- err
					return 0, err
				}
			}
			close(received)
			_, err := next()
			serviceErr <- err
			return 0, err
		})

	ctx, cancel := context.WithCancel(t.Context())
	stream, err := client.UploadFile(ctx)
	require.NoError(t, err)
	require.NoError(t, stream.Send(headerMsg(3*65552)))
	require.NoError(t, stream.Send(chunkMsg(65552)))
	require.NoError(t, stream.Send(chunkMsg(65552)))
	<-received
	cancel()

	require.ErrorIs(t, <-serviceErr, context.Canceled)
}

type panicStream struct {
	grpc.ServerStream
	reads int
}

func (s *panicStream) RecvMsg(m any) error {
	s.reads++
	if s.reads == 2 {
		panic("сбой чтения куска")
	}
	return s.ServerStream.RecvMsg(m)
}

func TestUploadFilePanicInRecv(t *testing.T) {
	t.Parallel()

	service := newMockVaultService(t)
	panicky := func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		if info.FullMethod != pb.Vault_UploadFile_FullMethodName {
			return handler(srv, ss)
		}
		return handler(srv, &panicStream{ServerStream: ss})
	}
	conn, logs := startServerWith(t, func(srv *grpc.Server) { pb.RegisterVaultServer(srv, NewVaultServer(service, testLimits)) },
		nil, []grpc.StreamServerInterceptor{panicky}, nil)
	client := pb.NewVaultClient(conn)
	service.EXPECT().UploadFile(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(drainAndReturn(1))
	service.EXPECT().GetItem(mock.Anything, domain.ItemID(testFileID)).Return(domain.Item{ID: testFileID}, nil)

	_, err := upload(t.Context(), client, headerMsg(32), chunkMsg(16), chunkMsg(16))

	requireStatus(t, err, codes.Internal, "внутренняя ошибка сервера")
	line := logs.next(t, "вызов")
	assert.Equal(t, pb.Vault_UploadFile_FullMethodName, line["method"])
	assert.Contains(t, line["error"], "паника при чтении стрима загрузки: сбой чтения куска")
	_, err = client.GetItem(t.Context(), pb.GetItemRequest_builder{Id: testFileID}.Build())
	require.NoError(t, err, "сервер работает после паники")
}

func TestUploadFileConcurrencyLimit(t *testing.T) {
	t.Parallel()

	client, service, _ := startVault(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	service.EXPECT().UploadFile(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, h domain.FileHeader, next func() ([]byte, error)) (int64, error) {
			entered <- struct{}{}
			<-release
			return drainAndReturn(1)(ctx, h, next)
		})

	results := make(chan error, 12)
	for range 10 {
		go func() {
			_, err := upload(t.Context(), client, headerMsg(16), chunkMsg(16))
			results <- err
		}()
	}
	for range 10 {
		<-entered
	}

	_, err := upload(t.Context(), client, headerMsg(16), chunkMsg(16))
	requireStatus(t, err, codes.ResourceExhausted, "слишком много одновременных загрузок, повторите позже")

	release <- struct{}{}
	require.NoError(t, <-results)
	go func() {
		_, err := upload(t.Context(), client, headerMsg(16), chunkMsg(16))
		results <- err
	}()
	<-entered
	once.Do(func() { close(release) })
	for range 10 {
		require.NoError(t, <-results)
	}
}

func TestUploadFileSilentClient(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		client, service, _ := startVault(t)
		serviceErr := make(chan error, 1)
		service.EXPECT().UploadFile(mock.Anything, mock.Anything, mock.Anything).
			RunAndReturn(func(_ context.Context, _ domain.FileHeader, next func() ([]byte, error)) (int64, error) {
				_, err := drainChunks(next)
				serviceErr <- err
				return 0, err
			})

		stream, err := client.UploadFile(t.Context())
		require.NoError(t, err)
		require.NoError(t, stream.Send(headerMsg(2*65552)))
		require.NoError(t, stream.Send(chunkMsg(65552)))
		start := time.Now()
		err = stream.RecvMsg(new(pb.ItemVersion))

		assert.Equal(t, 30*time.Second, time.Since(start))
		requireStatus(t, err, codes.DeadlineExceeded, "срок запроса истёк")
		require.ErrorIs(t, <-serviceErr, context.DeadlineExceeded)
	})
}

func ownerFromMetadata(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
	md, _ := metadata.FromIncomingContext(ss.Context())
	owner := domain.UserID(strings.Join(md.Get("owner"), ""))
	return handler(srv, &serverStream{ServerStream: ss, ctx: domain.ContextWithUserID(ss.Context(), owner)})
}

func startLimitedVault(t *testing.T, limits FileLimits) (pb.VaultClient, *mockVaultService) {
	t.Helper()

	service := newMockVaultService(t)
	conn, _ := startServerWith(t, func(srv *grpc.Server) { pb.RegisterVaultServer(srv, NewVaultServer(service, limits)) },
		nil, []grpc.StreamServerInterceptor{ownerFromMetadata}, nil)
	return pb.NewVaultClient(conn), service
}

func asOwner(ctx context.Context, owner string) context.Context {
	return metadata.AppendToOutgoingContext(ctx, "owner", owner)
}

func TestUploadFileOwnerLimit(t *testing.T) {
	t.Parallel()

	client, service := startLimitedVault(t, FileLimits{ChunkWait: 30 * time.Second, Uploads: 10, PerOwner: 1})
	entered := make(chan struct{})
	release := make(chan struct{})
	service.EXPECT().UploadFile(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, h domain.FileHeader, next func() ([]byte, error)) (int64, error) {
			entered <- struct{}{}
			<-release
			return drainAndReturn(1)(ctx, h, next)
		})

	results := make(chan error, 2)
	for _, owner := range []string{"alice", "bob"} {
		go func() {
			_, err := upload(asOwner(t.Context(), owner), client, headerMsg(16), chunkMsg(16))
			results <- err
		}()
		<-entered
	}

	_, err := upload(asOwner(t.Context(), "alice"), client, headerMsg(16), chunkMsg(16))
	requireStatus(t, err, codes.ResourceExhausted, "слишком много одновременных загрузок, повторите позже")

	close(release)
	require.NoError(t, <-results)
	require.NoError(t, <-results)
}

func TestUploadFileTotalDeadline(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		client, service := startLimitedVault(t, FileLimits{ChunkWait: 30 * time.Second, Uploads: 10, MinRate: 65552})
		serviceErr := make(chan error, 1)
		service.EXPECT().UploadFile(mock.Anything, mock.Anything, mock.Anything).
			RunAndReturn(func(_ context.Context, _ domain.FileHeader, next func() ([]byte, error)) (int64, error) {
				_, err := drainChunks(next)
				serviceErr <- err
				return 0, err
			})

		stream, err := client.UploadFile(asOwner(t.Context(), "alice"))
		require.NoError(t, err)
		start := time.Now()
		require.NoError(t, stream.Send(headerMsg(3*65552)))
		for range 2 {
			require.NoError(t, stream.Send(chunkMsg(65552)))
			time.Sleep(20 * time.Second)
		}
		err = stream.RecvMsg(new(pb.ItemVersion))

		assert.Equal(t, 40*time.Second, time.Since(start), "срок 30 сек плюс 3 сек на объявленный размер, ответ после второй паузы")
		requireStatus(t, err, codes.DeadlineExceeded, "срок запроса истёк")
		require.ErrorIs(t, <-serviceErr, context.DeadlineExceeded)
	})
}

func fileParts(item *domain.Item, chunks [][]byte, err error, errAfter int) iter.Seq2[domain.FilePart, error] {
	return func(yield func(domain.FilePart, error) bool) {
		if errAfter == 0 && err != nil {
			yield(domain.FilePart{}, err)
			return
		}
		if !yield(domain.FilePart{Item: item}, nil) {
			return
		}
		for i, chunk := range chunks {
			if i == errAfter-1 && err != nil {
				yield(domain.FilePart{}, err)
				return
			}
			if !yield(domain.FilePart{Chunk: chunk}, nil) {
				return
			}
		}
	}
}

func downloadAll(ctx context.Context, client pb.VaultClient, id string) ([]*pb.DownloadFileResponse, error) {
	stream, err := client.DownloadFile(ctx, pb.DownloadFileRequest_builder{Id: id}.Build())
	if err != nil {
		return nil, err
	}
	var msgs []*pb.DownloadFileResponse
	for {
		msg, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return msgs, nil
		}
		if err != nil {
			return msgs, err
		}
		msgs = append(msgs, msg)
	}
}

func TestDownloadFileOrder(t *testing.T) {
	t.Parallel()

	client, service, _ := startVault(t)
	item := &domain.Item{
		ID: testFileID, Type: domain.ItemFile, Data: []byte("meta"), Version: 2, FileSize: 48,
		UpdatedAt: time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC),
	}
	chunks := [][]byte{[]byte("0123456789abcdef"), []byte("fedcba9876543210"), []byte("ffffffffffffffff")}
	service.EXPECT().DownloadFile(mock.Anything, domain.ItemID(testFileID)).Return(fileParts(item, chunks, nil, 0))

	msgs, err := downloadAll(t.Context(), client, testFileID)

	require.NoError(t, err)
	require.Len(t, msgs, 4)
	header := msgs[0].GetHeader()
	require.NotNil(t, header)
	assert.Equal(t, pb.ItemType_ITEM_TYPE_FILE, header.GetType())
	assert.Equal(t, int64(2), header.GetVersion())
	assert.Equal(t, int64(48), header.GetFileSize())
	for i, chunk := range chunks {
		assert.Equal(t, pb.DownloadFileResponse_Chunk_case, msgs[i+1].WhichPart())
		assert.Equal(t, chunk, msgs[i+1].GetChunk())
	}
}

func TestDownloadFileErrors(t *testing.T) {
	t.Parallel()

	item := &domain.Item{ID: testFileID, Type: domain.ItemFile, Version: 1}
	chunks := [][]byte{[]byte("0123456789abcdef"), []byte("fedcba9876543210")}
	tests := []struct {
		name     string
		err      error
		errAfter int
		wantMsgs int
		wantCode codes.Code
		wantText string
	}{
		{
			name: "запись не файл", err: domain.Invalidf("запись не файл"),
			wantCode: codes.InvalidArgument, wantText: "неверный запрос: запись не файл",
		},
		{name: "записи нет", err: domain.ErrNotFound, wantCode: codes.NotFound, wantText: "запись не найдена"},
		{
			name: "замена посреди стрима", err: domain.ErrConflict, errAfter: 2, wantMsgs: 2,
			wantCode: codes.Aborted, wantText: "запись изменили на другом устройстве, повторите команду",
		},
		{
			name: "сбой базы посреди стрима", err: errors.New("conn closed 10.0.0.5"), errAfter: 2, wantMsgs: 2,
			wantCode: codes.Internal, wantText: "внутренняя ошибка сервера",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			client, service, _ := startVault(t)
			service.EXPECT().DownloadFile(mock.Anything, domain.ItemID(testFileID)).
				Return(fileParts(item, chunks, tt.err, tt.errAfter))

			msgs, err := downloadAll(t.Context(), client, testFileID)

			assert.Len(t, msgs, tt.wantMsgs)
			requireStatus(t, err, tt.wantCode, tt.wantText)
		})
	}

	t.Run("id не UUID", func(t *testing.T) {
		t.Parallel()

		client, _, _ := startVault(t)
		_, err := downloadAll(t.Context(), client, "abc")
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
	})
}

func TestUploadRejectedHeaderAnswersAtOnce(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		client, service, _ := startVault(t)
		service.EXPECT().UploadFile(mock.Anything, mock.Anything, mock.Anything).Return(0, domain.ErrTooLarge)

		stream, err := client.UploadFile(t.Context())
		require.NoError(t, err)
		require.NoError(t, stream.Send(headerMsg(1<<40)))
		start := time.Now()
		err = stream.RecvMsg(new(pb.ItemVersion))

		requireStatus(t, err, codes.ResourceExhausted, "размер больше допустимого")
		assert.Zero(t, time.Since(start), "отказ по заголовку не ждёт срока куска")
	})
}

type countingStream struct {
	grpc.ServerStream
	reads *atomic.Int32
}

func (s countingStream) RecvMsg(m any) error {
	err := s.ServerStream.RecvMsg(m)
	if err == nil {
		s.reads.Add(1)
	}
	return err
}

func TestUploadRejectedHeaderReadsNothingMore(t *testing.T) {
	t.Parallel()

	var reads atomic.Int32
	service := newMockVaultService(t)
	counting := func(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		return handler(srv, countingStream{ServerStream: ss, reads: &reads})
	}
	conn, _ := startServerWith(t, func(srv *grpc.Server) { pb.RegisterVaultServer(srv, NewVaultServer(service, testLimits)) },
		nil, []grpc.StreamServerInterceptor{counting}, nil)
	service.EXPECT().UploadFile(mock.Anything, mock.Anything, mock.Anything).Return(0, domain.ErrTooLarge)

	_, err := upload(t.Context(), pb.NewVaultClient(conn), headerMsg(1<<40), chunkMsg(65552))

	requireStatus(t, err, codes.ResourceExhausted, "размер больше допустимого")
	assert.Equal(t, int32(1), reads.Load(), "после отказа по заголовку куски не читаются")
}

type pendingRecvStream struct {
	grpc.ServerStream
	reads    *atomic.Int32
	entered  chan struct{}
	returned *atomic.Bool
	left     chan bool
}

func (s pendingRecvStream) RecvMsg(m any) error {
	if s.reads.Add(1) != 2 {
		return s.ServerStream.RecvMsg(m)
	}
	close(s.entered)
	err := s.ServerStream.RecvMsg(m)
	s.left <- s.returned.Load()
	return err
}

func TestUploadFileRecvOutlivesHandler(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var reads atomic.Int32
		var returned atomic.Bool
		entered := make(chan struct{})
		left := make(chan bool, 1)
		pending := func(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
			err := handler(srv, pendingRecvStream{ServerStream: ss, reads: &reads, entered: entered, returned: &returned, left: left})
			returned.Store(true)
			return err
		}
		service := newMockVaultService(t)
		conn, _ := startServerWith(t, func(srv *grpc.Server) { pb.RegisterVaultServer(srv, NewVaultServer(service, testLimits)) },
			nil, []grpc.StreamServerInterceptor{pending}, nil)
		service.EXPECT().UploadFile(mock.Anything, mock.Anything, mock.Anything).
			RunAndReturn(func(_ context.Context, _ domain.FileHeader, next func() ([]byte, error)) (int64, error) {
				go func() { _, _ = next() }()
				<-entered
				return 0, errors.New("сбой записи в базу")
			})

		stream, err := pb.NewVaultClient(conn).UploadFile(t.Context())
		require.NoError(t, err)
		require.NoError(t, stream.Send(headerMsg(32)))
		start := time.Now()
		err = stream.RecvMsg(new(pb.ItemVersion))

		assert.Equal(t, codes.Internal, status.Code(err))
		assert.Equal(t, testLimits.ChunkWait, time.Since(start), "обработчик ждёт читателя не дольше срока куска")
		assert.True(t, <-left, "при молчащем клиенте начатый Recv вернулся только после выхода из обработчика")
	})
}
