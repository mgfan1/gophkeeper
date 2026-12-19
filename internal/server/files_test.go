package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"iter"
	"log/slog"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/mgfan1/gophkeeper/internal/domain"
	"github.com/mgfan1/gophkeeper/internal/pgtest"
	pb "github.com/mgfan1/gophkeeper/internal/proto"
	"github.com/mgfan1/gophkeeper/internal/server/app"
	"github.com/mgfan1/gophkeeper/internal/server/auth"
	"github.com/mgfan1/gophkeeper/internal/server/grpcapi"
	"github.com/mgfan1/gophkeeper/internal/server/storage/postgres"
)

const fileID = "3f2504e0-4f89-41d3-9a0c-0305e82c3301"

func uploadHeader(id string, size int64) *pb.UploadFileRequest {
	return pb.UploadFileRequest_builder{
		Header: pb.FileHeader_builder{Id: id, Data: []byte("meta"), Size: size}.Build(),
	}.Build()
}

func uploadChunk(n int) *pb.UploadFileRequest {
	return pb.UploadFileRequest_builder{Chunk: bytes.Repeat([]byte{1}, n)}.Build()
}

type stuckFiles struct {
	grpcapi.VaultService
	poolClosed               <-chan struct{}
	uploading, downloading   chan struct{}
	uploadDone, downloadDone atomic.Bool
}

func (f *stuckFiles) UploadFile(_ context.Context, _ domain.FileHeader, next func() ([]byte, error)) (int64, error) {
	if _, err := next(); err != nil {
		return 0, err
	}
	close(f.uploading)
	_, err := next()
	f.uploadDone.Store(!finished(f.poolClosed))
	return 0, err
}

func (f *stuckFiles) DownloadFile(_ context.Context, id domain.ItemID) iter.Seq2[domain.FilePart, error] {
	return func(yield func(domain.FilePart, error) bool) {
		defer func() { f.downloadDone.Store(!finished(f.poolClosed)) }()
		if !yield(domain.FilePart{Item: &domain.Item{ID: id, Type: domain.ItemFile}}, nil) {
			return
		}
		close(f.downloading)
		chunk := make([]byte, domain.MaxChunk)
		for yield(domain.FilePart{Chunk: chunk}, nil) {
		}
	}
}

func TestFileLimits(t *testing.T) {
	t.Parallel()

	assert.Equal(t, grpcapi.FileLimits{ChunkWait: 30 * time.Second, Uploads: 10, PerOwner: 2, MinRate: 64 << 10}, fileLimits(20))
}

func TestShutdownWaitsForFileStreams(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		files := &stuckFiles{uploading: make(chan struct{}), downloading: make(chan struct{})}
		limits := grpcapi.FileLimits{ChunkWait: 30 * time.Second, Uploads: 10}
		b := startBubbleWith(t, func(srv *grpc.Server) {
			pb.RegisterVaultServer(srv, grpcapi.NewVaultServer(files, limits))
		}, time.Second, nil, nil)
		files.poolClosed = b.poolClosed
		client := pb.NewVaultClient(b.conn)

		up, err := client.UploadFile(context.Background())
		require.NoError(t, err)
		require.NoError(t, up.Send(uploadHeader(fileID, 2*domain.MaxChunk)))
		require.NoError(t, up.Send(uploadChunk(domain.MaxChunk)))
		<-files.uploading
		down, err := client.DownloadFile(context.Background(), pb.DownloadFileRequest_builder{Id: fileID}.Build())
		require.NoError(t, err)
		<-files.downloading
		synctest.Wait()

		start := time.Now()
		b.stop()
		require.NoError(t, b.wait())

		assert.Equal(t, time.Second, time.Since(start))
		assert.True(t, files.uploadDone.Load(), "загрузка вышла до закрытия пула")
		assert.True(t, files.downloadDone.Load(), "скачивание вышло до закрытия пула")
		assert.True(t, finished(b.poolClosed))
		assert.Equal(t, codes.Unavailable, status.Code(up.RecvMsg(new(pb.ItemVersion))))
		for {
			if _, err := down.Recv(); err != nil {
				assert.Equal(t, codes.Unavailable, status.Code(err))
				break
			}
		}
	})
}

type fileStack struct {
	client pb.VaultClient
	pool   *pgxpool.Pool
	ctx    context.Context
}

func startFileStack(t *testing.T, maxFileSize int64, chunkWait time.Duration) fileStack {
	t.Helper()

	pool, err := pgxpool.New(t.Context(), pgtest.DSN(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	storage := postgres.New(pool)
	user := domain.User{
		ID: domain.NewUserID(), Login: "files-" + strings.ToLower(string(domain.NewUserID())[:8]),
		AuthHash: []byte("$2a$04$hash"), CreatedAt: time.Now(),
	}
	require.NoError(t, storage.CreateUser(t.Context(), user))
	tokens, err := auth.NewTokens(bytes.Repeat([]byte("s"), 32))
	require.NoError(t, err)
	token, err := tokens.Issue(user.ID, time.Now())
	require.NoError(t, err)

	bundle, cert := issue(t)
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	srv, _ := newGRPCServer(cert, logger, tokens)
	vault := app.NewVault(storage, storage, systemClock{}, maxFileSize)
	pb.RegisterVaultServer(srv, grpcapi.NewVaultServer(vault, grpcapi.FileLimits{ChunkWait: chunkWait, Uploads: 10}))
	lis := bufconn.Listen(1 << 20)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(clientCreds(bundle)),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	ctx := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+token.Value)
	return fileStack{client: pb.NewVaultClient(conn), pool: pool, ctx: ctx}
}

func (s fileStack) upload(msgs ...*pb.UploadFileRequest) error {
	stream, err := s.client.UploadFile(s.ctx)
	if err != nil {
		return err
	}
	for _, msg := range msgs {
		if err := stream.Send(msg); err != nil {
			break
		}
	}
	_, err = stream.CloseAndRecv()
	return err
}

func (s fileStack) requireNoFile(t *testing.T, id string) {
	t.Helper()

	var items, chunks int
	require.NoError(t, s.pool.QueryRow(t.Context(), `SELECT count(*) FROM items WHERE id = $1`, id).Scan(&items))
	require.NoError(t, s.pool.QueryRow(t.Context(), `SELECT count(*) FROM file_chunks WHERE item_id = $1`, id).Scan(&chunks))
	assert.Zero(t, items, "запись файла осталась")
	assert.Zero(t, chunks, "куски файла остались")
}

func TestUploadRulesOnDatabase(t *testing.T) {
	t.Parallel()

	s := startFileStack(t, 70000, 30*time.Second)
	full := domain.MaxChunk
	tests := []struct {
		name   string
		size   int64
		chunks []int
		want   codes.Code
	}{
		{name: "заголовок без кусков", size: 16, want: codes.InvalidArgument},
		{name: "размер меньше 16", size: 15, chunks: []int{15}, want: codes.InvalidArgument},
		{name: "кусок после короткого", size: 200, chunks: []int{100, 100}, want: codes.InvalidArgument},
		{name: "пустой кусок", size: 16, chunks: []int{0}, want: codes.InvalidArgument},
		{name: "кусок 15 байт", size: 16, chunks: []int{15}, want: codes.InvalidArgument},
		{name: "кусок 65553 байта", size: int64(full + 1), chunks: []int{full + 1}, want: codes.InvalidArgument},
		{name: "на байт больше предела", size: 70001, chunks: []int{full, 4449}, want: codes.ResourceExhausted},
		{name: "кусков больше объявленного", size: int64(full), chunks: []int{full, full}, want: codes.ResourceExhausted},
		{name: "кусков меньше объявленного", size: 200, chunks: []int{100}, want: codes.InvalidArgument},
		{name: "ровно предел", size: 70000, chunks: []int{full, 4448}, want: codes.OK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id := string(domain.NewUserID())
			msgs := []*pb.UploadFileRequest{uploadHeader(id, tt.size)}
			for _, n := range tt.chunks {
				msgs = append(msgs, uploadChunk(n))
			}

			err := s.upload(msgs...)

			assert.Equal(t, tt.want, status.Code(err), status.Convert(err).Message())
			if tt.want != codes.OK {
				s.requireNoFile(t, id)
			}
		})
	}
}

func TestSilentUploadReleasesConnection(t *testing.T) {
	t.Parallel()

	s := startFileStack(t, 1<<20, 200*time.Millisecond)
	id := string(domain.NewUserID())
	stream, err := s.client.UploadFile(s.ctx)
	require.NoError(t, err)
	require.NoError(t, stream.Send(uploadHeader(id, 2*domain.MaxChunk)))
	require.NoError(t, stream.Send(uploadChunk(domain.MaxChunk)))

	err = stream.RecvMsg(new(pb.ItemVersion))

	assert.Equal(t, codes.DeadlineExceeded, status.Code(err))
	require.Eventually(t, func() bool { return s.pool.Stat().AcquiredConns() == 0 },
		5*time.Second, 10*time.Millisecond, "соединение не вернулось в пул")
	s.requireNoFile(t, id)
}

func TestCanceledUploadOnDatabase(t *testing.T) {
	t.Parallel()

	s := startFileStack(t, 1<<20, 30*time.Second)
	id := string(domain.NewUserID())
	ctx, cancel := context.WithCancel(s.ctx)
	stream, err := s.client.UploadFile(ctx)
	require.NoError(t, err)
	require.NoError(t, stream.Send(uploadHeader(id, 3*domain.MaxChunk)))
	require.NoError(t, stream.Send(uploadChunk(domain.MaxChunk)))
	require.NoError(t, stream.Send(uploadChunk(domain.MaxChunk)))
	require.Eventually(t, func() bool { return s.pool.Stat().AcquiredConns() == 1 },
		5*time.Second, 10*time.Millisecond, "загрузка не дошла до базы")

	cancel()

	require.Eventually(t, func() bool { return s.pool.Stat().AcquiredConns() == 0 },
		5*time.Second, 10*time.Millisecond, "соединение не вернулось в пул")
	s.requireNoFile(t, id)
	_, err = stream.CloseAndRecv()
	require.True(t, errors.Is(err, context.Canceled) || status.Code(err) == codes.Canceled, err)
}
