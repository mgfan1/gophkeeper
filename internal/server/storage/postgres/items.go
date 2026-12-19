package postgres

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mgfan1/gophkeeper/internal/domain"
)

const (
	rollbackTimeout = 5 * time.Second
	listBatch       = 100
	lockTimeout     = "SET LOCAL lock_timeout = '3s'"
	itemColumns     = "id, user_id, type, data, version, file_size, updated_at"
)

// CreateItem сохраняет запись с версией 1, повтор с теми же типом и данными тоже возвращает 1.
func (s *Storage) CreateItem(ctx context.Context, item domain.Item) (int64, error) {
	tag, err := s.pool.Exec(ctx,
		`INSERT INTO items (id, user_id, type, data, version, updated_at)
		 VALUES ($1, $2, $3, $4, 1, $5)
		 ON CONFLICT (id) DO NOTHING`,
		string(item.ID), string(item.UserID), item.Type, item.Data, item.UpdatedAt)
	if err != nil {
		return 0, itemError(ctx, "create item", item.ID, err)
	}
	if tag.RowsAffected() == 1 {
		return 1, nil
	}

	var repeat bool
	err = s.pool.QueryRow(ctx,
		`SELECT user_id = $2 AND type = $3 AND version = 1 AND data = $4 FROM items WHERE id = $1`,
		string(item.ID), string(item.UserID), item.Type, item.Data,
	).Scan(&repeat)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !repeat) {
		return 0, fmt.Errorf("create item id=%s: %w", item.ID, domain.ErrAlreadyExists)
	}
	if err != nil {
		return 0, itemError(ctx, "create item", item.ID, err)
	}
	return 1, nil
}

// UpdateItem заменяет данные записи версии expected, повтор применённой правки возвращает её версию.
func (s *Storage) UpdateItem(ctx context.Context, item domain.Item, expected int64) (int64, error) {
	var version int64
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx,
			`UPDATE items SET data = $4, version = version + 1, updated_at = $5
			 WHERE id = $1 AND user_id = $2 AND version = $3
			 RETURNING version`,
			string(item.ID), string(item.UserID), expected, item.Data, item.UpdatedAt,
		).Scan(&version)
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		var sameData bool
		err = tx.QueryRow(ctx,
			`SELECT version, data = $3 FROM items WHERE id = $1 AND user_id = $2`,
			string(item.ID), string(item.UserID), item.Data,
		).Scan(&version, &sameData)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return domain.ErrNotFound
		case err != nil:
			return err
		case version == expected+1 && sameData:
			return nil
		default:
			return domain.ErrConflict
		}
	})
	if err != nil {
		return 0, itemError(ctx, "update item", item.ID, err)
	}
	return version, nil
}

// DeleteItem удаляет запись версии expected, другая версия даёт domain.ErrConflict.
func (s *Storage) DeleteItem(ctx context.Context, userID domain.UserID, id domain.ItemID, expected int64) error {
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`DELETE FROM items WHERE id = $1 AND user_id = $2 AND version = $3`,
			string(id), string(userID), expected)
		if err != nil || tag.RowsAffected() == 1 {
			return err
		}

		var version int64
		err = tx.QueryRow(ctx,
			`SELECT version FROM items WHERE id = $1 AND user_id = $2`, string(id), string(userID),
		).Scan(&version)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		if err != nil {
			return err
		}
		return domain.ErrConflict
	})
	if err != nil {
		return itemError(ctx, "delete item", id, err)
	}
	return nil
}

// Item возвращает запись владельца по id, чужая или несуществующая запись даёт domain.ErrNotFound.
func (s *Storage) Item(ctx context.Context, userID domain.UserID, id domain.ItemID) (domain.Item, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+itemColumns+` FROM items WHERE id = $1 AND user_id = $2`, string(id), string(userID))
	if err != nil {
		return domain.Item{}, itemError(ctx, "item", id, err)
	}
	item, err := pgx.CollectExactlyOneRow(rows, scanItem)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Item{}, fmt.Errorf("item id=%s: %w", id, domain.ErrNotFound)
	}
	if err != nil {
		return domain.Item{}, itemError(ctx, "item", id, err)
	}
	return item, nil
}

// Items отдаёт записи владельца пачками от последних изменённых, тип 0 значит все типы.
func (s *Storage) Items(ctx context.Context, userID domain.UserID, typ domain.ItemType) iter.Seq2[domain.Item, error] {
	return func(yield func(domain.Item, error) bool) {
		var last *domain.Item
		for {
			batch, err := s.itemsAfter(ctx, userID, typ, last)
			if err != nil {
				_, err = classify(ctx, err)
				yield(domain.Item{}, fmt.Errorf("items: %w", err))
				return
			}
			for _, item := range batch {
				if !yield(item, nil) {
					return
				}
			}
			if len(batch) < listBatch {
				return
			}
			last = &batch[len(batch)-1]
		}
	}
}

func (s *Storage) itemsAfter(ctx context.Context, userID domain.UserID, typ domain.ItemType,
	last *domain.Item,
) ([]domain.Item, error) {
	var lastTime *time.Time
	var lastID *string
	if last != nil {
		id := string(last.ID)
		lastTime, lastID = &last.UpdatedAt, &id
	}
	rows, err := s.pool.Query(ctx,
		`SELECT `+itemColumns+` FROM items
		 WHERE user_id = $1
		   AND ($2::smallint = 0 OR type = $2)
		   AND ($3::timestamptz IS NULL OR updated_at < $3 OR (updated_at = $3 AND id > $4))
		 ORDER BY updated_at DESC, id
		 LIMIT $5`,
		string(userID), typ, lastTime, lastID, listBatch)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanItem)
}

func scanItem(row pgx.CollectableRow) (domain.Item, error) {
	var item domain.Item
	var id, userID string
	if err := row.Scan(&id, &userID, &item.Type, &item.Data, &item.Version, &item.FileSize, &item.UpdatedAt); err != nil {
		return domain.Item{}, err
	}
	item.ID, item.UserID = domain.ItemID(id), domain.UserID(userID)
	return item, nil
}

func (s *Storage) inTx(ctx context.Context, fn func(tx pgx.Tx) error) (err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
		defer cancel()
		if rbErr := tx.Rollback(rbCtx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
			err = errors.Join(err, rbErr)
		}
	}()

	if _, err := tx.Exec(ctx, lockTimeout); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func itemError(ctx context.Context, op string, id domain.ItemID, err error) error {
	kind, err := classify(ctx, err)
	switch kind {
	case kindLockTimeout:
		err = domain.ErrBusy
	case kindForeignKey:
		err = domain.ErrUnauthenticated
	}
	return fmt.Errorf("%s id=%s: %w", op, id, err)
}
