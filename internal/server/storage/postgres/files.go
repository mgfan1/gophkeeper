package postgres

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"runtime/debug"

	"github.com/jackc/pgx/v5"

	"github.com/mgfan1/gophkeeper/internal/domain"
)

const chunkBatch = 16

// SaveFile сохраняет файл и куски из next одной транзакцией, expected 0 создаёт файл, иначе заменяет эту версию.
func (s *Storage) SaveFile(ctx context.Context, item domain.Item, expected int64,
	next func() ([]byte, error),
) (int64, error) {
	var version int64
	var srcErr error
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var err error
		if expected == 0 {
			version, err = insertFile(ctx, tx, item)
		} else {
			version, err = replaceFile(ctx, tx, item, expected)
		}
		if err != nil {
			return err
		}

		var seq int32
		var size int64
		src := pgx.CopyFromFunc(func() ([]any, error) {
			chunk, err := safeNext(next)
			if errors.Is(err, io.EOF) {
				return nil, nil
			}
			if err != nil {
				srcErr = err
				return nil, err
			}
			row := []any{string(item.ID), seq, chunk}
			seq++
			size += int64(len(chunk))
			return row, nil
		})
		_, err = tx.CopyFrom(ctx, pgx.Identifier{"file_chunks"}, []string{"item_id", "seq", "data"}, src)
		if srcErr != nil {
			return srcErr
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE items SET file_size = $2 WHERE id = $1`, string(item.ID), size)
		return err
	})
	if err != nil {
		return 0, itemError(ctx, "save file", item.ID, err)
	}
	return version, nil
}

func insertFile(ctx context.Context, tx pgx.Tx, item domain.Item) (int64, error) {
	tag, err := tx.Exec(ctx,
		`INSERT INTO items (id, user_id, type, data, version, updated_at)
		 VALUES ($1, $2, $3, $4, 1, $5)
		 ON CONFLICT (id) DO NOTHING`,
		string(item.ID), string(item.UserID), domain.ItemFile, item.Data, item.UpdatedAt)
	if err != nil {
		return 0, err
	}
	if tag.RowsAffected() == 0 {
		return 0, domain.ErrAlreadyExists
	}
	return 1, nil
}

func replaceFile(ctx context.Context, tx pgx.Tx, item domain.Item, expected int64) (int64, error) {
	var version int64
	err := tx.QueryRow(ctx,
		`UPDATE items SET data = $4, version = version + 1, file_size = 0, updated_at = $5
		 WHERE id = $1 AND user_id = $2 AND version = $3 AND type = $6
		 RETURNING version`,
		string(item.ID), string(item.UserID), expected, item.Data, item.UpdatedAt, domain.ItemFile,
	).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, replaceRefused(ctx, tx, item)
	}
	if err != nil {
		return 0, err
	}
	_, err = tx.Exec(ctx, `DELETE FROM file_chunks WHERE item_id = $1`, string(item.ID))
	return version, err
}

func replaceRefused(ctx context.Context, tx pgx.Tx, item domain.Item) error {
	var typ domain.ItemType
	err := tx.QueryRow(ctx,
		`SELECT type FROM items WHERE id = $1 AND user_id = $2`, string(item.ID), string(item.UserID),
	).Scan(&typ)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return domain.ErrNotFound
	case err != nil:
		return err
	case typ != domain.ItemFile:
		return domain.Invalidf("запись не файл")
	default:
		return domain.ErrConflict
	}
}

func safeNext(next func() ([]byte, error)) (chunk []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("паника в источнике кусков: %v\n%s", r, debug.Stack())
		}
	}()
	return next()
}

// FileParts отдаёт запись файла и куски одной версии пачками по 16, замена посреди обхода даёт domain.ErrConflict.
func (s *Storage) FileParts(ctx context.Context, userID domain.UserID, id domain.ItemID) iter.Seq2[domain.FilePart, error] {
	return func(yield func(domain.FilePart, error) bool) {
		item, err := s.Item(ctx, userID, id)
		if err != nil {
			yield(domain.FilePart{}, err)
			return
		}
		if item.Type != domain.ItemFile {
			yield(domain.FilePart{}, fmt.Errorf("file id=%s: %w", id, domain.Invalidf("запись не файл")))
			return
		}
		if !yield(domain.FilePart{Item: &item}, nil) {
			return
		}

		var seq int32
		for {
			chunks, err := s.chunksFrom(ctx, item, seq)
			if err != nil {
				yield(domain.FilePart{}, err)
				return
			}
			for _, chunk := range chunks {
				if !yield(domain.FilePart{Chunk: chunk}, nil) {
					return
				}
			}
			if len(chunks) < chunkBatch {
				return
			}
			seq += chunkBatch
		}
	}
}

func (s *Storage) chunksFrom(ctx context.Context, item domain.Item, seq int32) ([][]byte, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT i.version, c.data
		FROM items i
		LEFT JOIN LATERAL (
			SELECT data FROM file_chunks WHERE item_id = i.id AND seq >= $3 ORDER BY seq LIMIT $4
		) c ON true
		WHERE i.id = $1 AND i.user_id = $2`,
		string(item.ID), string(item.UserID), seq, chunkBatch)
	if err != nil {
		return nil, itemError(ctx, "file chunks", item.ID, err)
	}
	var chunks [][]byte
	found := false
	var version int64
	var data []byte
	_, err = pgx.ForEachRow(rows, []any{&version, &data}, func() error {
		found = true
		if data != nil {
			chunks = append(chunks, data)
		}
		return nil
	})
	if err != nil {
		return nil, itemError(ctx, "file chunks", item.ID, err)
	}
	if !found || version != item.Version {
		return nil, fmt.Errorf("file chunks id=%s: %w", item.ID, domain.ErrConflict)
	}
	return chunks, nil
}
