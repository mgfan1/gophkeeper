package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"

	"github.com/mgfan1/gophkeeper/internal/domain"
)

// UploadFile сохраняет файл из заголовка и кусков next и возвращает его версию. Конец кусков next отмечает io.EOF.
func (v *Vault) UploadFile(ctx context.Context, header domain.FileHeader, next func() ([]byte, error)) (int64, error) {
	userID, err := owner(ctx)
	if err != nil {
		return 0, fmt.Errorf("upload file: %w", err)
	}
	if header.Size > v.maxFileSize {
		return 0, fmt.Errorf("upload file: id=%s; declared=%d; max=%d: %w",
			header.ID, header.Size, v.maxFileSize, domain.ErrTooLarge)
	}
	chunks := &chunkCounter{next: next, declared: header.Size}
	item := domain.Item{ID: header.ID, UserID: userID, Type: domain.ItemFile, Data: header.Data, UpdatedAt: v.clock.Now()}
	version, err := v.files.SaveFile(ctx, item, header.Expected, chunks.Next)
	if err != nil {
		return 0, fmt.Errorf("upload file: %w", err)
	}
	return version, nil
}

// DownloadFile отдаёт запись файла владельца, затем его куски одной версии.
func (v *Vault) DownloadFile(ctx context.Context, id domain.ItemID) iter.Seq2[domain.FilePart, error] {
	userID, err := owner(ctx)
	if err != nil {
		return func(yield func(domain.FilePart, error) bool) {
			yield(domain.FilePart{}, fmt.Errorf("download file: %w", err))
		}
	}
	return v.files.FileParts(ctx, userID, id)
}

type chunkCounter struct {
	next     func() ([]byte, error)
	declared int64
	received int64
	chunks   int
	short    bool
}

func (c *chunkCounter) Next() ([]byte, error) {
	chunk, err := c.next()
	if errors.Is(err, io.EOF) {
		return nil, c.finish()
	}
	if err != nil {
		return nil, err
	}
	if c.short {
		return nil, domain.Invalidf("кусок после короткого куска")
	}
	if len(chunk) < domain.MinChunk || len(chunk) > domain.MaxChunk {
		return nil, domain.Invalidf("кусок %d байт, нужно от %d до %d", len(chunk), domain.MinChunk, domain.MaxChunk)
	}
	c.received += int64(len(chunk))
	if c.received > c.declared {
		return nil, fmt.Errorf("куски больше объявленных %d байт: %w", c.declared, domain.ErrTooLarge)
	}
	c.chunks++
	c.short = len(chunk) < domain.MaxChunk
	return chunk, nil
}

func (c *chunkCounter) finish() error {
	if c.chunks == 0 {
		return domain.Invalidf("в загрузке нет ни одного куска")
	}
	if c.received != c.declared {
		return domain.Invalidf("получено %d байт из объявленных %d", c.received, c.declared)
	}
	return io.EOF
}
