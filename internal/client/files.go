package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/mgfan1/gophkeeper/internal/crypto"
	pb "github.com/mgfan1/gophkeeper/internal/proto"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

var (
	// ErrUploadInterrupted - загрузка оборвалась после заголовка, сервер мог успеть сохранить файл.
	ErrUploadInterrupted = errors.New("загрузка прервалась")
	// ErrFileChanged - файл изменил размер, пока клиент его читал.
	ErrFileChanged = errors.New("файл изменился во время чтения, повторите команду")
	// ErrDownloadOrder - сервер прислал кусок до заголовка или второй заголовок.
	ErrDownloadOrder = errors.New("сервер нарушил порядок сообщений скачивания")
	// ErrTruncated - стрим скачивания кончился раньше объявленного размера.
	ErrTruncated = errors.New("файл обрезан")
	// ErrCorrupted - кусок не расшифровался или размер файла не совпал с метаданными.
	ErrCorrupted = errors.New("файл повреждён или обрезан")
)

// FileUpload - файл для загрузки: id, версия, запись с метаданными и содержимое.
type FileUpload struct {
	// ID - id записи файла, у нового файла пустой.
	ID string
	// Expected - версия заменяемого файла, у нового файла 0.
	Expected int64
	// Record - запись типа file, соль и размер клиент заполняет сам.
	Record vault.Record
	// Content - содержимое файла.
	Content io.Reader
	// Size - размер содержимого, его берут из os.Stat до загрузки.
	Size int64
}

// UploadFile шифрует файл ключом из новой соли и сохраняет его без повторов, id возвращается и при ошибке.
func (c *Client) UploadFile(ctx context.Context, keys crypto.Keys, up FileUpload) (string, int64, error) {
	id := up.ID
	if id == "" {
		id = vault.NewItemID()
	}
	if up.Record.File == nil {
		return id, 0, errors.New("у записи файла нет метаданных")
	}
	fileKey, salt, err := crypto.NewFileKey(keys.FileRootKey, id)
	if err != nil {
		return id, 0, err
	}
	record := up.Record
	meta := *record.File
	meta.Salt, meta.Size = salt, up.Size
	record.File = &meta
	sealed, err := seal(keys.RecordKey, id, record)
	if err != nil {
		return id, 0, err
	}
	header := pb.FileHeader_builder{Id: id, Data: sealed, Size: SealedFileSize(up.Size)}
	if up.Expected > 0 {
		header.ExpectedVersion = proto.Int64(up.Expected)
	}

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	idle := time.AfterFunc(c.timeout, func() { cancel(errIdle) })
	defer idle.Stop()

	stream, err := c.vault.UploadFile(ctx)
	if err != nil {
		return id, 0, c.streamError(ctx, pb.Vault_UploadFile_FullMethodName, err)
	}
	err = stream.Send(pb.UploadFileRequest_builder{Header: header.Build()}.Build())
	if err != nil && !errors.Is(err, io.EOF) {
		return id, 0, c.streamError(ctx, pb.Vault_UploadFile_FullMethodName, err)
	}
	refused := err != nil
	content := &countingReader{r: io.LimitReader(up.Content, up.Size+1), limit: up.Size}
	if !refused {
		idle.Reset(c.timeout)
		refused, err = sendChunks(stream, fileKey, content, func() { idle.Reset(c.timeout) })
		if err != nil {
			cancel(err)
			return id, 0, err
		}
	}
	if !refused && content.n != up.Size {
		cancel(ErrFileChanged)
		return id, 0, ErrFileChanged
	}

	resp, err := stream.CloseAndRecv()
	if err != nil {
		return id, 0, c.uploadError(ctx, err)
	}
	if !vault.ValidItemID(resp.GetId()) {
		return id, 0, ErrBadID
	}
	if resp.GetId() != id {
		return id, 0, ErrForeignItem
	}
	return id, resp.GetVersion(), nil
}

func sendChunks(stream pb.Vault_UploadFileClient, fileKey []byte, content io.Reader, sent func()) (bool, error) {
	for chunk, err := range crypto.SealChunks(fileKey, content) {
		if errors.Is(err, ErrFileChanged) {
			return false, ErrFileChanged
		}
		if err != nil {
			return false, err
		}
		if err := stream.Send(pb.UploadFileRequest_builder{Chunk: chunk}.Build()); err != nil {
			return true, nil
		}
		sent()
	}
	return false, nil
}

// SealedFileSize возвращает размер шифротекста файла из size байт: 16 байт тега на каждый кусок, минимум один.
func SealedFileSize(size int64) int64 {
	chunks := (size + crypto.ChunkSize - 1) / crypto.ChunkSize
	if chunks == 0 {
		chunks = 1
	}
	return size + chunks*(crypto.SealedChunkSize-crypto.ChunkSize)
}

func (c *Client) uploadError(ctx context.Context, err error) error {
	err = c.streamError(ctx, pb.Vault_UploadFile_FullMethodName, err)
	for _, uncertain := range []error{ErrUnavailable, ErrTimeout, ErrCanceled, ErrInternal} {
		if errors.Is(err, uncertain) {
			return fmt.Errorf("%w: %w", ErrUploadInterrupted, err)
		}
	}
	return err
}

func (c *Client) streamError(ctx context.Context, method string, err error) error {
	if errors.Is(context.Cause(ctx), errIdle) {
		return ErrTimeout
	}
	return fromStatus(method, err)
}

type countingReader struct {
	r     io.Reader
	limit int64
	n     int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	if c.n > c.limit {
		return n, ErrFileChanged
	}
	return n, err
}

// DownloadFile пишет в w проверенные куски файла id и возвращает его запись, при ошибке в w остаётся начало.
func (c *Client) DownloadFile(ctx context.Context, keys crypto.Keys, id string, w io.Writer) (Item, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	idle := time.AfterFunc(c.timeout, func() { cancel(errIdle) })
	defer idle.Stop()

	stream, err := c.vault.DownloadFile(ctx, pb.DownloadFileRequest_builder{Id: id}.Build())
	if err != nil {
		return Item{}, c.streamError(ctx, pb.Vault_DownloadFile_FullMethodName, err)
	}
	first, err := stream.Recv()
	if errors.Is(err, io.EOF) {
		return Item{}, ErrDownloadOrder
	}
	if err != nil {
		return Item{}, c.streamError(ctx, pb.Vault_DownloadFile_FullMethodName, err)
	}
	idle.Reset(c.timeout)
	header := first.GetHeader()
	if header == nil {
		return Item{}, ErrDownloadOrder
	}
	if !vault.ValidItemID(header.GetId()) {
		return Item{}, ErrBadID
	}
	if header.GetId() != id {
		return Item{}, ErrForeignItem
	}
	if header.GetType() != pb.ItemType_ITEM_TYPE_FILE {
		return Item{}, fmt.Errorf("запись %s не файл", id)
	}
	item := open(keys.RecordKey, header)
	if item.Err != nil {
		return item, item.Err
	}
	fileKey, err := crypto.FileKey(keys.FileRootKey, item.Record.File.Salt, id)
	if err != nil {
		return item, err
	}

	chunks := func(yield func([]byte, error) bool) {
		var received int64
		for {
			msg, err := stream.Recv()
			if errors.Is(err, io.EOF) {
				if received < header.GetFileSize() {
					yield(nil, ErrTruncated)
				}
				return
			}
			if err != nil {
				yield(nil, c.streamError(ctx, pb.Vault_DownloadFile_FullMethodName, err))
				return
			}
			if msg.WhichPart() != pb.DownloadFileResponse_Chunk_case {
				yield(nil, ErrDownloadOrder)
				return
			}
			idle.Reset(c.timeout)
			received += int64(len(msg.GetChunk()))
			if !yield(msg.GetChunk(), nil) {
				return
			}
		}
	}
	written := &countingWriter{w: w}
	err = crypto.OpenChunks(fileKey, iter.Seq2[[]byte, error](chunks), written)
	if errors.Is(err, crypto.ErrDecrypt) {
		return item, ErrCorrupted
	}
	if err != nil {
		return item, err
	}
	if written.n != item.Record.File.Size {
		return item, ErrCorrupted
	}
	return item, nil
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}
