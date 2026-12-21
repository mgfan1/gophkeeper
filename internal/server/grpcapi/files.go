package grpcapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime/debug"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/mgfan1/gophkeeper/internal/domain"
	pb "github.com/mgfan1/gophkeeper/internal/proto"
)

var (
	errChunkWait  = errors.New("кусок не пришёл вовремя")
	errUploadTime = fmt.Errorf("загрузка не уложилась в срок: %w", context.DeadlineExceeded)
)

// UploadFile принимает заголовок и куски файла и сохраняет его одной транзакцией.
func (s *VaultServer) UploadFile(stream grpc.ClientStreamingServer[pb.UploadFileRequest, pb.ItemVersion]) error {
	ctx := stream.Context()
	owner, _ := domain.UserIDFromContext(ctx)
	if !s.owners.acquire(owner) {
		return status.Error(codes.ResourceExhausted, uploadsMessage)
	}
	defer s.owners.release(owner)
	if !s.uploads.TryAcquire(1) {
		return status.Error(codes.ResourceExhausted, uploadsMessage)
	}
	defer s.uploads.Release(1)

	uploadCtx, stopUpload := context.WithCancelCause(ctx)
	defer stopUpload(nil)
	recvCtx, stopRecv := context.WithCancel(uploadCtx)
	defer stopRecv()
	g, gctx := errgroup.WithContext(recvCtx)
	want := make(chan struct{}, 1)
	in := make(chan *pb.UploadFileRequest)
	exited := make(chan struct{})
	g.Go(func() error {
		defer close(exited)
		return receive(ctx, gctx, stream, want, in)
	})

	r := &uploadReader{want: want, in: in, ctx: gctx, wait: s.chunkWait}
	version, err := s.upload(uploadCtx, r, stopUpload)
	stopRecv()
	if cause := context.Cause(uploadCtx); err != nil && errors.Is(cause, errUploadTime) {
		err = cause
	}
	if errors.Is(err, errChunkWait) || errors.Is(err, errUploadTime) {
		return toStatus(ctx, err)
	}

	// Отмена gctx не прерывает stream.Recv, который читатель уже начал. Такой Recv вернётся с очередным сообщением
	// клиента, с концом его отправки или с завершением RPC, а при молчащем клиенте RPC завершится только после выхода
	// из обработчика. Поэтому таймер лишь ограничивает ожидание читателя и не гарантирует, что читатель завершился.
	timer := time.NewTimer(s.chunkWait)
	defer timer.Stop()
	select {
	case <-exited:
		_ = g.Wait()
	case <-timer.C:
	}
	if err != nil {
		return toStatus(ctx, err)
	}
	return stream.SendAndClose(itemVersion(r.id, version))
}

func (s *VaultServer) upload(ctx context.Context, r *uploadReader, stop context.CancelCauseFunc) (int64, error) {
	first, err := r.message()
	if errors.Is(err, io.EOF) {
		return 0, domain.Invalidf("пустой стрим загрузки")
	}
	if err != nil {
		return 0, err
	}
	if first.WhichPart() != pb.UploadFileRequest_Header_case {
		return 0, domain.Invalidf("первым сообщением загрузки должен идти заголовок")
	}
	h := first.GetHeader()
	header, err := domain.NewFileHeader(h.GetId(), h.GetData(), h.GetSize(), h.HasExpectedVersion(), h.GetExpectedVersion())
	if err != nil {
		return 0, err
	}
	r.id = header.ID
	if s.minRate > 0 {
		limit := s.chunkWait + time.Duration(header.Size/s.minRate)*time.Second
		timer := time.AfterFunc(limit, func() { stop(errUploadTime) })
		defer timer.Stop()
	}
	return s.service.UploadFile(ctx, header, r.chunk)
}

func receive(ctx, gctx context.Context, stream grpc.ClientStreamingServer[pb.UploadFileRequest, pb.ItemVersion],
	want <-chan struct{}, in chan<- *pb.UploadFileRequest,
) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("паника при чтении стрима загрузки: %v\n%s", r, debug.Stack())
		}
	}()
	for {
		select {
		case <-want:
		case <-gctx.Done():
			return nil
		}
		msg, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			close(in)
			return nil
		}
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			return err
		}
		select {
		case in <- msg:
		case <-gctx.Done():
			return nil
		}
	}
}

type uploadReader struct {
	want chan<- struct{}
	in   <-chan *pb.UploadFileRequest
	ctx  context.Context
	wait time.Duration
	id   domain.ItemID
}

func (r *uploadReader) message() (*pb.UploadFileRequest, error) {
	select {
	case r.want <- struct{}{}:
	case <-r.ctx.Done():
		return nil, context.Cause(r.ctx)
	}
	timer := time.NewTimer(r.wait)
	defer timer.Stop()
	select {
	case msg, ok := <-r.in:
		if !ok {
			return nil, io.EOF
		}
		return msg, nil
	case <-r.ctx.Done():
		return nil, context.Cause(r.ctx)
	case <-timer.C:
		return nil, fmt.Errorf("%w за %s: %w", errChunkWait, r.wait, context.DeadlineExceeded)
	}
}

func (r *uploadReader) chunk() ([]byte, error) {
	msg, err := r.message()
	if err != nil {
		return nil, err
	}
	if msg.WhichPart() != pb.UploadFileRequest_Chunk_case {
		return nil, domain.Invalidf("второй заголовок в стриме загрузки")
	}
	return msg.GetChunk(), nil
}

type ownerUploads struct {
	mu    sync.Mutex
	limit int
	count map[domain.UserID]int
}

func (o *ownerUploads) acquire(owner domain.UserID) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.limit > 0 && o.count[owner] >= o.limit {
		return false
	}
	o.count[owner]++
	return true
}

func (o *ownerUploads) release(owner domain.UserID) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.count[owner]--
	if o.count[owner] == 0 {
		delete(o.count, owner)
	}
}

// DownloadFile отдаёт запись файла, затем его куски одной версии.
func (s *VaultServer) DownloadFile(req *pb.DownloadFileRequest,
	stream grpc.ServerStreamingServer[pb.DownloadFileResponse],
) error {
	ctx := stream.Context()
	id, err := domain.ParseItemID(req.GetId())
	if err != nil {
		return toStatus(ctx, err)
	}
	for part, err := range s.service.DownloadFile(ctx, id) {
		if err != nil {
			return toStatus(ctx, err)
		}
		msg := pb.DownloadFileResponse_builder{Chunk: part.Chunk}.Build()
		if part.Item != nil {
			msg = pb.DownloadFileResponse_builder{Header: protoItem(*part.Item)}.Build()
		}
		if err := stream.Send(msg); err != nil {
			return err
		}
	}
	return nil
}
