package postgres_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mgfan1/gophkeeper/internal/domain"
	"github.com/mgfan1/gophkeeper/internal/pgtest"
	"github.com/mgfan1/gophkeeper/internal/server/storage/postgres"
	"github.com/mgfan1/gophkeeper/migrations"
)

func createUser(t *testing.T, storage *postgres.Storage) domain.UserID {
	t.Helper()

	user := newUser()
	require.NoError(t, storage.CreateUser(t.Context(), user))
	return user.ID
}

func randomData(t *testing.T, n int) []byte {
	t.Helper()

	b := make([]byte, n)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return b
}

func newItem(t *testing.T, userID domain.UserID, typ domain.ItemType) domain.Item {
	t.Helper()

	return domain.Item{
		ID:        domain.ItemID(domain.NewUserID()),
		UserID:    userID,
		Type:      typ,
		Data:      randomData(t, 300),
		Version:   1,
		UpdatedAt: time.Now().UTC().Truncate(time.Microsecond),
	}
}

func createItem(t *testing.T, storage *postgres.Storage, userID domain.UserID, typ domain.ItemType) domain.Item {
	t.Helper()

	item := newItem(t, userID, typ)
	version, err := storage.CreateItem(t.Context(), item)
	require.NoError(t, err)
	require.Equal(t, int64(1), version)
	return item
}

func edited(t *testing.T, item domain.Item) domain.Item {
	t.Helper()

	item.Data = randomData(t, 200)
	item.UpdatedAt = item.UpdatedAt.Add(time.Second)
	return item
}

func requireItem(t *testing.T, storage *postgres.Storage, want domain.Item) {
	t.Helper()

	got, err := storage.Item(t.Context(), want.UserID, want.ID)
	require.NoError(t, err)
	assert.Equal(t, want.ID, got.ID)
	assert.Equal(t, want.Type, got.Type)
	assert.Equal(t, want.Data, got.Data)
	assert.Equal(t, want.Version, got.Version)
	assert.True(t, want.UpdatedAt.Equal(got.UpdatedAt), "updated_at %v, ожидалось %v", got.UpdatedAt, want.UpdatedAt)
}

func collect(t *testing.T, storage *postgres.Storage, userID domain.UserID, typ domain.ItemType) []domain.Item {
	t.Helper()

	var items []domain.Item
	for item, err := range storage.Items(t.Context(), userID, typ) {
		require.NoError(t, err)
		items = append(items, item)
	}
	return items
}

func countItems(t *testing.T, pool *pgxpool.Pool, id domain.ItemID) int {
	t.Helper()

	var n int
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT count(*) FROM items WHERE id = $1`, string(id)).Scan(&n))
	return n
}

func TestCreateItem(t *testing.T) {
	t.Parallel()

	pool := pgtest.Pool(t)
	storage := postgres.New(pool)
	item := createItem(t, storage, createUser(t, storage), domain.ItemLogin)

	requireItem(t, storage, item)

	t.Run("повтор после таймаута", func(t *testing.T) {
		version, err := storage.CreateItem(t.Context(), item)
		require.NoError(t, err)
		assert.Equal(t, int64(1), version)
		assert.Equal(t, 1, countItems(t, pool, item.ID))
	})

	t.Run("тот же id с другими данными", func(t *testing.T) {
		_, err := storage.CreateItem(t.Context(), edited(t, item))
		require.ErrorIs(t, err, domain.ErrAlreadyExists)

		otherType := item
		otherType.Type = domain.ItemText
		_, err = storage.CreateItem(t.Context(), otherType)
		require.ErrorIs(t, err, domain.ErrAlreadyExists)
		requireItem(t, storage, item)
	})

	t.Run("повтор после правки теми же байтами", func(t *testing.T) {
		sameBytes := item
		sameBytes.UpdatedAt = item.UpdatedAt.Add(time.Second)
		version, err := storage.UpdateItem(t.Context(), sameBytes, 1)
		require.NoError(t, err)
		require.Equal(t, int64(2), version)

		_, err = storage.CreateItem(t.Context(), item)
		require.ErrorIs(t, err, domain.ErrAlreadyExists)
	})
}

func TestUpdateItem(t *testing.T) {
	t.Parallel()

	storage := postgres.New(pgtest.Pool(t))
	item := createItem(t, storage, createUser(t, storage), domain.ItemCard)

	second := edited(t, item)
	version, err := storage.UpdateItem(t.Context(), second, 1)
	require.NoError(t, err)
	assert.Equal(t, int64(2), version)
	second.Version = 2
	requireItem(t, storage, second)

	t.Run("ответ потерялся", func(t *testing.T) {
		version, err := storage.UpdateItem(t.Context(), second, 1)
		require.NoError(t, err)
		assert.Equal(t, int64(2), version)
		requireItem(t, storage, second)
	})

	t.Run("конфликт версий", func(t *testing.T) {
		_, err := storage.UpdateItem(t.Context(), edited(t, item), 1)
		require.ErrorIs(t, err, domain.ErrConflict)
		require.NotErrorIs(t, err, domain.ErrBusy)
		requireItem(t, storage, second)
	})

	t.Run("те же байты с чужой версией", func(t *testing.T) {
		_, err := storage.UpdateItem(t.Context(), second, 5)
		require.ErrorIs(t, err, domain.ErrConflict)
		requireItem(t, storage, second)
	})
}

func TestDeleteItem(t *testing.T) {
	t.Parallel()

	storage := postgres.New(pgtest.Pool(t))
	userID := createUser(t, storage)
	item := createItem(t, storage, userID, domain.ItemText)
	_, err := storage.UpdateItem(t.Context(), edited(t, item), 1)
	require.NoError(t, err)

	err = storage.DeleteItem(t.Context(), userID, item.ID, 1)
	require.ErrorIs(t, err, domain.ErrConflict)
	_, err = storage.Item(t.Context(), userID, item.ID)
	require.NoError(t, err)

	require.NoError(t, storage.DeleteItem(t.Context(), userID, item.ID, 2))
	_, err = storage.Item(t.Context(), userID, item.ID)
	require.ErrorIs(t, err, domain.ErrNotFound)

	err = storage.DeleteItem(t.Context(), userID, item.ID, 2)
	require.ErrorIs(t, err, domain.ErrNotFound)
}

func TestForeignItem(t *testing.T) {
	t.Parallel()

	storage := postgres.New(pgtest.Pool(t))
	item := createItem(t, storage, createUser(t, storage), domain.ItemLogin)
	stranger := createUser(t, storage)

	_, err := storage.Item(t.Context(), stranger, item.ID)
	require.ErrorIs(t, err, domain.ErrNotFound)

	foreign := edited(t, item)
	foreign.UserID = stranger
	_, err = storage.UpdateItem(t.Context(), foreign, 1)
	require.ErrorIs(t, err, domain.ErrNotFound)
	err = storage.DeleteItem(t.Context(), stranger, item.ID, 1)
	require.ErrorIs(t, err, domain.ErrNotFound)

	sameBytes := item
	sameBytes.UserID = stranger
	_, err = storage.CreateItem(t.Context(), sameBytes)
	require.ErrorIs(t, err, domain.ErrAlreadyExists)

	assert.Empty(t, collect(t, storage, stranger, 0))
	requireItem(t, storage, item)
}

func TestDeletedUser(t *testing.T) {
	t.Parallel()

	pool := pgtest.Pool(t)
	storage := postgres.New(pool)

	t.Run("база пересоздана", func(t *testing.T) {
		_, err := storage.CreateItem(t.Context(), newItem(t, domain.NewUserID(), domain.ItemLogin))
		require.ErrorIs(t, err, domain.ErrUnauthenticated)
	})

	t.Run("чтение после удаления пользователя", func(t *testing.T) {
		userID := createUser(t, storage)
		item := createItem(t, storage, userID, domain.ItemLogin)
		_, err := pool.Exec(t.Context(), `DELETE FROM users WHERE id = $1`, string(userID))
		require.NoError(t, err)

		_, err = storage.Item(t.Context(), userID, item.ID)
		require.ErrorIs(t, err, domain.ErrNotFound)
		_, err = storage.UpdateItem(t.Context(), edited(t, item), 1)
		require.ErrorIs(t, err, domain.ErrNotFound)
		err = storage.DeleteItem(t.Context(), userID, item.ID, 1)
		require.ErrorIs(t, err, domain.ErrNotFound)
		assert.Empty(t, collect(t, storage, userID, 0))
	})
}

func TestBusyRow(t *testing.T) {
	t.Parallel()

	pool, err := pgxpool.New(t.Context(), pgtest.DSN(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	storage := postgres.New(pool)
	userID := createUser(t, storage)
	item := createItem(t, storage, userID, domain.ItemLogin)

	tx, err := pool.Begin(t.Context())
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	_, err = tx.Exec(t.Context(), `SELECT 1 FROM items WHERE id = $1 FOR UPDATE`, string(item.ID))
	require.NoError(t, err)

	calls := map[string]func() error{
		"правка": func() error {
			_, err := storage.UpdateItem(t.Context(), edited(t, item), 1)
			return err
		},
		"удаление": func() error { return storage.DeleteItem(t.Context(), userID, item.ID, 1) },
	}
	for name, call := range calls {
		start := time.Now()
		err := call()
		elapsed := time.Since(start)

		require.ErrorIs(t, err, domain.ErrBusy, name)
		assert.GreaterOrEqual(t, elapsed, 3*time.Second, name)
		assert.Less(t, elapsed, 4500*time.Millisecond, name)
	}
	require.NoError(t, tx.Rollback(t.Context()))
	requireItem(t, storage, item)
}

func TestItemsByType(t *testing.T) {
	t.Parallel()

	storage := postgres.New(pgtest.Pool(t))
	userID := createUser(t, storage)
	assert.Empty(t, collect(t, storage, userID, 0))

	createItem(t, storage, userID, domain.ItemLogin)
	createItem(t, storage, userID, domain.ItemLogin)
	card := createItem(t, storage, userID, domain.ItemCard)

	cards := collect(t, storage, userID, domain.ItemCard)
	require.Len(t, cards, 1)
	assert.Equal(t, card.ID, cards[0].ID)
	assert.Len(t, collect(t, storage, userID, 0), 3)
	assert.Empty(t, collect(t, storage, userID, domain.ItemOTP))
}

func TestItemsInBatches(t *testing.T) {
	t.Parallel()

	pool, err := pgxpool.New(t.Context(), pgtest.DSN(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	storage := postgres.New(pool)
	userID := createUser(t, storage)

	same := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	want := make([]domain.Item, 0, 250)
	for i := range 250 {
		item := newItem(t, userID, domain.ItemText)
		item.Data = randomData(t, 16)
		item.UpdatedAt = same
		if i >= 150 {
			item.UpdatedAt = same.Add(time.Duration(2*(i-200)+1) * time.Minute)
		}
		_, err := storage.CreateItem(t.Context(), item)
		require.NoError(t, err)
		want = append(want, item)
	}
	slices.SortFunc(want, func(a, b domain.Item) int {
		if c := b.UpdatedAt.Compare(a.UpdatedAt); c != 0 {
			return c
		}
		return strings.Compare(string(a.ID), string(b.ID))
	})

	var got []domain.ItemID
	for item, err := range storage.Items(t.Context(), userID, 0) {
		require.NoError(t, err)
		require.Zero(t, pool.Stat().AcquiredConns(), "соединение занято во время yield")
		got = append(got, item.ID)
	}
	wantIDs := make([]domain.ItemID, 0, len(want))
	for _, item := range want {
		wantIDs = append(wantIDs, item.ID)
	}
	assert.Equal(t, wantIDs, got)

	t.Run("отмена после первой пачки", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		var received int
		var errs []error
		for _, err := range storage.Items(ctx, userID, 0) {
			if err != nil {
				errs = append(errs, err)
				continue
			}
			received++
			cancel()
		}
		assert.Equal(t, 100, received)
		require.Len(t, errs, 1)
		require.ErrorIs(t, errs[0], context.Canceled)
	})
}

func TestItemsMigrationUpAndDown(t *testing.T) {
	t.Parallel()

	pool := pgtest.EmptyPool(t)
	for _, name := range []string{"000001_create_users.up.sql", "000002_create_items.up.sql"} {
		sql, err := migrations.FS.ReadFile(name)
		require.NoError(t, err)
		_, err = pool.Exec(t.Context(), string(sql))
		require.NoError(t, err, name)
	}
	userID := string(domain.NewUserID())
	_, err := pool.Exec(t.Context(),
		`INSERT INTO users (id, login, auth_hash, created_at) VALUES ($1, 'alice', 'h', now())`, userID)
	require.NoError(t, err)

	tests := map[string]struct {
		typ     int
		data    []byte
		version int
	}{
		"тип 0":         {typ: 0, data: []byte{1}, version: 1},
		"тип 6":         {typ: 6, data: []byte{1}, version: 1},
		"пустые данные": {typ: 1, data: []byte{}, version: 1},
		"64 КиБ + 1":    {typ: 1, data: bytes.Repeat([]byte{1}, 65537), version: 1},
		"версия 0":      {typ: 1, data: []byte{1}, version: 0},
	}
	for name, tt := range tests {
		_, err := pool.Exec(t.Context(),
			`INSERT INTO items (id, user_id, type, data, version, updated_at) VALUES ($1, $2, $3, $4, $5, now())`,
			string(domain.NewUserID()), userID, tt.typ, tt.data, tt.version)
		var pgErr *pgconn.PgError
		require.ErrorAs(t, err, &pgErr, name)
		assert.Equal(t, "23514", pgErr.Code, name)
	}

	down, err := migrations.FS.ReadFile("000002_create_items.down.sql")
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), string(down))
	require.NoError(t, err)
	assert.False(t, tableExists(t, pool, "items"))
	assert.True(t, tableExists(t, pool, "users"))
}
