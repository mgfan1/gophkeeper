package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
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
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/mgfan1/gophkeeper/internal/crypto"
	pb "github.com/mgfan1/gophkeeper/internal/proto"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

var testKeys = crypto.Keys{RecordKey: testRecordKey, FileRootKey: bytes.Repeat([]byte{7}, 32)}

type uploadStream = grpc.ClientStreamingServer[pb.UploadFileRequest, pb.ItemVersion]

type downloadStream = grpc.ServerStreamingServer[pb.DownloadFileResponse]

type fileStore struct {
	mu      sync.Mutex
	headers []*pb.FileHeader
	chunks  [][][]byte
}

func (f *fileStore) upload(stream uploadStream) error {
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	header := first.GetHeader()
	var chunks [][]byte
	for {
		msg, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		chunks = append(chunks, msg.GetChunk())
	}
	f.mu.Lock()
	f.headers = append(f.headers, header)
	f.chunks = append(f.chunks, chunks)
	version := int64(len(f.headers))
	f.mu.Unlock()
	return stream.SendAndClose(pb.ItemVersion_builder{Id: header.GetId(), Version: version}.Build())
}

func (f *fileStore) last() (*pb.FileHeader, [][]byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.headers[len(f.headers)-1], f.chunks[len(f.chunks)-1]
}

func headerItem(h *pb.FileHeader, chunks [][]byte) *pb.DownloadFileResponse {
	var size int64
	for _, chunk := range chunks {
		size += int64(len(chunk))
	}
	item := pb.Item_builder{
		Id: h.GetId(), Type: pb.ItemType_ITEM_TYPE_FILE, Data: h.GetData(), Version: 1,
		UpdatedAt: timestamppb.New(testUpdatedAt), FileSize: size,
	}.Build()
	return pb.DownloadFileResponse_builder{Header: item}.Build()
}

func chunkMsg(chunk []byte) *pb.DownloadFileResponse {
	return pb.DownloadFileResponse_builder{Chunk: chunk}.Build()
}

func (f *fileStore) download(_ *pb.DownloadFileRequest, stream downloadStream) error {
	header, chunks := f.last()
	if err := stream.Send(headerItem(header, chunks)); err != nil {
		return err
	}
	for _, chunk := range chunks {
		if err := stream.Send(chunkMsg(chunk)); err != nil {
			return err
		}
	}
	return nil
}

func randomContent(t *testing.T, n int) []byte {
	t.Helper()

	b := make([]byte, n)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return b
}

func fileRecord(name string) vault.Record {
	return vault.Record{Type: vault.TypeFile, Name: "отчёт", File: &vault.File{FileName: name}}
}

func uploadBytes(t *testing.T, c *Client, content []byte) (string, error) {
	t.Helper()

	id, _, err := c.UploadFile(t.Context(), testKeys, FileUpload{
		Record: fileRecord("report.pdf"), Content: bytes.NewReader(content), Size: int64(len(content)),
	})
	return id, err
}

func TestFileRoundTrip(t *testing.T) {
	t.Parallel()

	c, s := startClient(t, 5*time.Second)
	store := &fileStore{}
	s.vault.EXPECT().UploadFile(mock.Anything).RunAndReturn(store.upload)
	s.vault.EXPECT().DownloadFile(mock.Anything, mock.Anything).RunAndReturn(store.download)

	for _, size := range []int{0, 100, crypto.ChunkSize, 2*crypto.ChunkSize + 1} {
		content := randomContent(t, size)
		id, err := uploadBytes(t, c, content)
		require.NoError(t, err, size)

		header, chunks := store.last()
		assert.Equal(t, SealedFileSize(int64(size)), header.GetSize(), size)
		assert.False(t, header.HasExpectedVersion())

		var got bytes.Buffer
		item, err := c.DownloadFile(t.Context(), testKeys, id, &got)
		require.NoError(t, err, size)
		assert.True(t, bytes.Equal(content, got.Bytes()), "содержимое %d байт", size)
		assert.Equal(t, "report.pdf", item.Record.File.FileName)
		assert.Equal(t, int64(size), item.Record.File.Size)
		assert.NotEmpty(t, chunks)
	}
}

func TestSealedFileSize(t *testing.T) {
	t.Parallel()

	assert.Equal(t, int64(16), SealedFileSize(0))
	assert.Equal(t, int64(116), SealedFileSize(100))
	assert.Equal(t, int64(65552), SealedFileSize(65536))
	assert.Equal(t, int64(200064), SealedFileSize(200000))
}

func TestReplaceUsesNewSalt(t *testing.T) {
	t.Parallel()

	c, s := startClient(t, 5*time.Second)
	store := &fileStore{}
	s.vault.EXPECT().UploadFile(mock.Anything).RunAndReturn(store.upload)
	content := randomContent(t, 1000)

	id, err := uploadBytes(t, c, content)
	require.NoError(t, err)
	firstHeader, firstChunks := store.last()
	_, version, err := c.UploadFile(t.Context(), testKeys, FileUpload{
		ID: id, Expected: 1, Record: fileRecord("report.pdf"), Content: bytes.NewReader(content), Size: 1000,
	})
	require.NoError(t, err)
	secondHeader, secondChunks := store.last()

	assert.Equal(t, int64(2), version)
	assert.Equal(t, int64(1), secondHeader.GetExpectedVersion())
	assert.Equal(t, firstHeader.GetId(), secondHeader.GetId())
	assert.NotEqual(t, firstChunks[0], secondChunks[0], "одинаковые куски значат повтор ключа и nonce")
}

func TestUploadRefused(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		message string
		want    error
	}{
		{name: "файл больше предела", message: "размер больше допустимого", want: ErrTooLarge},
		{name: "сервер занят загрузками", message: "слишком много одновременных загрузок, повторите позже", want: ErrTooManyUploads},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c, s := startClient(t, 5*time.Second)
			s.vault.EXPECT().UploadFile(mock.Anything).RunAndReturn(func(stream uploadStream) error {
				if _, err := stream.Recv(); err != nil {
					return err
				}
				return status.Error(codes.ResourceExhausted, tt.message)
			}).Once()

			_, err := uploadBytes(t, c, randomContent(t, 4<<20))

			require.ErrorIs(t, err, tt.want)
			require.NotErrorIs(t, err, ErrUploadInterrupted)
			assert.Equal(t, tt.message, err.Error())
		})
	}
}

func TestUploadInterrupted(t *testing.T) {
	t.Parallel()

	c, s := startClient(t, 5*time.Second)
	var calls atomic.Int32
	s.vault.EXPECT().UploadFile(mock.Anything).RunAndReturn(func(stream uploadStream) error {
		calls.Add(1)
		for range 3 {
			if _, err := stream.Recv(); err != nil {
				return err
			}
		}
		return status.Error(codes.Unavailable, "connection reset")
	})

	id, err := uploadBytes(t, c, randomContent(t, 4*crypto.ChunkSize))

	require.ErrorIs(t, err, ErrUploadInterrupted)
	require.ErrorIs(t, err, ErrUnavailable)
	assert.True(t, vault.ValidItemID(id))
	assert.Equal(t, int32(1), calls.Load(), "загрузка не повторяется")
}

type growingReader struct {
	r io.Reader
}

func (g *growingReader) Read(p []byte) (int, error) {
	n, err := g.r.Read(p)
	if errors.Is(err, io.EOF) {
		p[0] = 1
		return 1, nil
	}
	return n, err
}

func TestUploadFileChanged(t *testing.T) {
	t.Parallel()

	c, s := startClient(t, 5*time.Second)
	canceled := make(chan error, 1)
	s.vault.EXPECT().UploadFile(mock.Anything).RunAndReturn(func(stream uploadStream) error {
		for {
			if _, err := stream.Recv(); err != nil {
				canceled <- stream.Context().Err()
				return err
			}
		}
	})
	content := randomContent(t, 1000)

	_, _, err := c.UploadFile(t.Context(), testKeys, FileUpload{
		Record: fileRecord("a.bin"), Content: &growingReader{r: bytes.NewReader(content)}, Size: 1000,
	})
	require.ErrorIs(t, err, ErrFileChanged)
	require.ErrorIs(t, <-canceled, context.Canceled)

	_, _, err = c.UploadFile(t.Context(), testKeys, FileUpload{
		Record: fileRecord("a.bin"), Content: bytes.NewReader(content[:500]), Size: 1000,
	})
	require.ErrorIs(t, err, ErrFileChanged)
}

func TestUploadFileGrewByChunks(t *testing.T) {
	t.Parallel()

	c, s := startClient(t, 5*time.Second)
	s.vault.EXPECT().UploadFile(mock.Anything).RunAndReturn(func(stream uploadStream) error {
		var declared, sent int64
		for {
			msg, err := stream.Recv()
			if err != nil {
				return err
			}
			if h := msg.GetHeader(); h != nil {
				declared = h.GetSize()
			}
			sent += int64(len(msg.GetChunk()))
			if sent > declared {
				return status.Error(codes.ResourceExhausted, "куски больше объявленного размера")
			}
		}
	}).Maybe()

	_, _, err := c.UploadFile(t.Context(), testKeys, FileUpload{
		Record: fileRecord("a.log"), Content: bytes.NewReader(randomContent(t, 256*crypto.ChunkSize)), Size: 1000,
	})

	require.ErrorIs(t, err, ErrFileChanged, "файл вырос целыми кусками, а не сервер отказал по размеру")
}

func TestUploadBadResponseID(t *testing.T) {
	t.Parallel()

	c, s := startClient(t, 5*time.Second)
	s.vault.EXPECT().UploadFile(mock.Anything).RunAndReturn(func(stream uploadStream) error {
		first, err := stream.Recv()
		if err != nil {
			return err
		}
		for {
			if _, err := stream.Recv(); err != nil {
				break
			}
		}
		id := first.GetHeader().GetId()
		return stream.SendAndClose(pb.ItemVersion_builder{Id: "\x1b]52;c;" + id[8:], Version: 1}.Build())
	})

	_, err := uploadBytes(t, c, randomContent(t, 10))

	require.ErrorIs(t, err, ErrBadID)
	assert.NotContains(t, err.Error(), "\x1b")
}

func sealedFile(t *testing.T, id string, content []byte) (*pb.FileHeader, [][]byte) {
	t.Helper()

	key, salt, err := crypto.NewFileKey(testKeys.FileRootKey, id)
	require.NoError(t, err)
	record := fileRecord("report.pdf")
	record.File.Salt, record.File.Size = salt, int64(len(content))
	meta, err := seal(testKeys.RecordKey, id, record)
	require.NoError(t, err)
	var chunks [][]byte
	for chunk, err := range crypto.SealChunks(key, bytes.NewReader(content)) {
		require.NoError(t, err)
		chunks = append(chunks, chunk)
	}
	return pb.FileHeader_builder{Id: id, Data: meta}.Build(), chunks
}

func TestDownloadBrokenStream(t *testing.T) {
	t.Parallel()

	id := vault.NewItemID()
	header, chunks := sealedFile(t, id, randomContent(t, 4*crypto.ChunkSize-100))
	require.Len(t, chunks, 4)
	evil := pb.FileHeader_builder{Id: "\x1b]52;c;" + id[8:], Data: header.GetData()}.Build()
	foreign := pb.FileHeader_builder{Id: vault.NewItemID(), Data: header.GetData()}.Build()
	lowered := headerItem(header, chunks[:2])

	tests := []struct {
		name string
		msgs []*pb.DownloadFileResponse
		want error
	}{
		{name: "кусок до заголовка", msgs: []*pb.DownloadFileResponse{chunkMsg(chunks[0])}, want: ErrDownloadOrder},
		{
			name: "второй заголовок",
			msgs: []*pb.DownloadFileResponse{headerItem(header, chunks), chunkMsg(chunks[0]), headerItem(header, chunks)},
			want: ErrDownloadOrder,
		},
		{name: "пустой стрим", want: ErrDownloadOrder},
		{name: "чужой файл", msgs: []*pb.DownloadFileResponse{headerItem(foreign, chunks)}, want: ErrForeignItem},
		{name: "управляющие символы в id", msgs: []*pb.DownloadFileResponse{headerItem(evil, chunks)}, want: ErrBadID},
		{
			name: "стрим короче размера",
			msgs: []*pb.DownloadFileResponse{headerItem(header, chunks), chunkMsg(chunks[0]), chunkMsg(chunks[1])},
			want: ErrTruncated,
		},
		{
			name: "нет последнего куска",
			msgs: []*pb.DownloadFileResponse{lowered, chunkMsg(chunks[0]), chunkMsg(chunks[1])},
			want: ErrCorrupted,
		},
		{
			name: "переставленные куски",
			msgs: []*pb.DownloadFileResponse{
				headerItem(header, chunks), chunkMsg(chunks[1]), chunkMsg(chunks[0]), chunkMsg(chunks[2]), chunkMsg(chunks[3]),
			},
			want: ErrCorrupted,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c, s := startClient(t, 5*time.Second)
			s.vault.EXPECT().DownloadFile(mock.Anything, mock.Anything).
				RunAndReturn(func(_ *pb.DownloadFileRequest, stream downloadStream) error {
					for _, msg := range tt.msgs {
						if err := stream.Send(msg); err != nil {
							return err
						}
					}
					return nil
				})

			var out bytes.Buffer
			_, err := c.DownloadFile(t.Context(), testKeys, id, &out)

			require.ErrorIs(t, err, tt.want)
			assert.NotContains(t, err.Error(), "\x1b")
		})
	}
}

type slowReader struct {
	r     io.Reader
	delay time.Duration
}

func (s *slowReader) Read(p []byte) (int, error) {
	time.Sleep(s.delay)
	return s.r.Read(p)
}

func TestFileIdleTimer(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		c, s := startClient(t, 5*time.Second)
		store := &fileStore{}
		s.vault.EXPECT().UploadFile(mock.Anything).RunAndReturn(store.upload)
		content := randomContent(t, 40*crypto.ChunkSize-1)

		start := time.Now()
		id, _, err := c.UploadFile(t.Context(), testKeys, FileUpload{
			Record: fileRecord("big.bin"), Content: &slowReader{r: bytes.NewReader(content), delay: 2 * time.Second},
			Size: int64(len(content)),
		})
		require.NoError(t, err, "медленная, но живая загрузка проходит")
		assert.GreaterOrEqual(t, time.Since(start), 80*time.Second)

		header, chunks := store.last()
		s.vault.EXPECT().DownloadFile(mock.Anything, mock.Anything).
			RunAndReturn(func(_ *pb.DownloadFileRequest, stream downloadStream) error {
				if err := stream.Send(headerItem(header, chunks)); err != nil {
					return err
				}
				for _, chunk := range chunks[:2] {
					if err := stream.Send(chunkMsg(chunk)); err != nil {
						return err
					}
				}
				<-stream.Context().Done()
				return stream.Context().Err()
			})

		start = time.Now()
		_, err = c.DownloadFile(t.Context(), testKeys, id, io.Discard)
		require.ErrorIs(t, err, ErrTimeout)
		assert.Equal(t, 5*time.Second, time.Since(start))
	})
}

func TestUploadOutcome(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		code      codes.Code
		uncertain bool
	}{
		{name: "сервер недоступен", code: codes.Unavailable, uncertain: true},
		{name: "срок истёк", code: codes.DeadlineExceeded, uncertain: true},
		{name: "отменён", code: codes.Canceled, uncertain: true},
		{name: "внутренняя ошибка", code: codes.Internal, uncertain: true},
		{name: "id занят", code: codes.AlreadyExists},
		{name: "отказ токена", code: codes.Unauthenticated},
		{name: "конфликт версий", code: codes.Aborted},
		{name: "неверный запрос", code: codes.InvalidArgument},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c, s := startClient(t, 5*time.Second)
			s.vault.EXPECT().UploadFile(mock.Anything).RunAndReturn(func(stream uploadStream) error {
				if _, err := stream.Recv(); err != nil {
					return err
				}
				return status.Error(tt.code, "отказ")
			}).Once()

			_, err := uploadBytes(t, c, randomContent(t, 100))

			require.Error(t, err)
			assert.Equal(t, tt.uncertain, errors.Is(err, ErrUploadInterrupted), err)
		})
	}

	t.Run("простой дольше срока", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			c, s := startClient(t, 5*time.Second)
			s.vault.EXPECT().UploadFile(mock.Anything).RunAndReturn(func(stream uploadStream) error {
				<-stream.Context().Done()
				return stream.Context().Err()
			}).Once()

			_, _, err := c.UploadFile(t.Context(), testKeys, FileUpload{
				Record: fileRecord("a.bin"), Content: &slowReader{r: bytes.NewReader(make([]byte, 10)), delay: 6 * time.Second},
				Size: 10,
			})

			require.ErrorIs(t, err, ErrUploadInterrupted)
			require.ErrorIs(t, err, ErrTimeout)
		})
	})
}

func TestSlowDownloadKeepsGoing(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		c, s := startClient(t, 5*time.Second)
		id := vault.NewItemID()
		content := randomContent(t, 40*crypto.ChunkSize-1)
		header, chunks := sealedFile(t, id, content)
		s.vault.EXPECT().DownloadFile(mock.Anything, mock.Anything).
			RunAndReturn(func(_ *pb.DownloadFileRequest, stream downloadStream) error {
				if err := stream.Send(headerItem(header, chunks)); err != nil {
					return err
				}
				for _, chunk := range chunks {
					time.Sleep(2 * time.Second)
					if err := stream.Send(chunkMsg(chunk)); err != nil {
						return err
					}
				}
				return nil
			})

		var out bytes.Buffer
		start := time.Now()
		_, err := c.DownloadFile(t.Context(), testKeys, id, &out)

		require.NoError(t, err)
		assert.True(t, bytes.Equal(content, out.Bytes()))
		assert.Equal(t, 80*time.Second, time.Since(start))
	})
}
