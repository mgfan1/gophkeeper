package postgres_test

import (
	"context"
	"errors"
	"io"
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

func chunks(t *testing.T, sizes ...int) [][]byte {
	t.Helper()

	out := make([][]byte, 0, len(sizes))
	for _, n := range sizes {
		out = append(out, randomData(t, n))
	}
	return out
}

func fullChunks(t *testing.T, n int) [][]byte {
	t.Helper()

	sizes := make([]int, n)
	for i := range sizes {
		sizes[i] = domain.MaxChunk
	}
	return chunks(t, sizes...)
}

func source(parts [][]byte) func() ([]byte, error) {
	i := 0
	return func() ([]byte, error) {
		if i == len(parts) {
			return nil, io.EOF
		}
		i++
		return parts[i-1], nil
	}
}

func failingSource(parts [][]byte, at int, fail func() ([]byte, error)) func() ([]byte, error) {
	next := source(parts)
	calls := 0
	return func() ([]byte, error) {
		calls++
		if calls == at {
			return fail()
		}
		return next()
	}
}

func newFile(t *testing.T, userID domain.UserID) domain.Item {
	t.Helper()

	item := newItem(t, userID, domain.ItemFile)
	item.Data = randomData(t, 120)
	return item
}

func saveFile(t *testing.T, storage *postgres.Storage, item domain.Item, expected int64, parts [][]byte) int64 {
	t.Helper()

	version, err := storage.SaveFile(t.Context(), item, expected, source(parts))
	require.NoError(t, err)
	return version
}

type download struct {
	item   domain.Item
	chunks [][]byte
}

func downloadFile(t *testing.T, storage *postgres.Storage, userID domain.UserID, id domain.ItemID) (download, error) {
	t.Helper()

	var d download
	for part, err := range storage.FileParts(t.Context(), userID, id) {
		if err != nil {
			return d, err
		}
		if part.Item != nil {
			d.item = *part.Item
			continue
		}
		d.chunks = append(d.chunks, part.Chunk)
	}
	return d, nil
}

func requireFile(t *testing.T, storage *postgres.Storage, item domain.Item, version int64, parts [][]byte) {
	t.Helper()

	d, err := downloadFile(t, storage, item.UserID, item.ID)
	require.NoError(t, err)
	var size int64
	for _, part := range parts {
		size += int64(len(part))
	}
	assert.Equal(t, domain.ItemFile, d.item.Type)
	assert.Equal(t, item.Data, d.item.Data)
	assert.Equal(t, version, d.item.Version)
	assert.Equal(t, size, d.item.FileSize)
	assert.Equal(t, parts, d.chunks)
}

func countChunks(t *testing.T, pool *pgxpool.Pool, id domain.ItemID) int {
	t.Helper()

	var n int
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT count(*) FROM file_chunks WHERE item_id = $1`, string(id)).Scan(&n))
	return n
}

func TestSaveNewFile(t *testing.T) {
	t.Parallel()

	pool := pgtest.Pool(t)
	storage := postgres.New(pool)
	userID := createUser(t, storage)

	t.Run("файл в несколько кусков", func(t *testing.T) {
		t.Parallel()

		item := newFile(t, userID)
		parts := chunks(t, domain.MaxChunk, domain.MaxChunk, 100)
		require.Equal(t, int64(1), saveFile(t, storage, item, 0, parts))

		got, err := storage.Item(t.Context(), userID, item.ID)
		require.NoError(t, err)
		assert.Equal(t, int64(131204), got.FileSize)
		requireFile(t, storage, item, 1, parts)
	})

	t.Run("пустой файл", func(t *testing.T) {
		t.Parallel()

		item := newFile(t, userID)
		parts := chunks(t, domain.MinChunk)
		require.Equal(t, int64(1), saveFile(t, storage, item, 0, parts))
		requireFile(t, storage, item, 1, parts)
	})

	t.Run("id уже занят", func(t *testing.T) {
		t.Parallel()

		item := newFile(t, userID)
		parts := chunks(t, 100)
		saveFile(t, storage, item, 0, parts)

		again := item
		again.Data = randomData(t, 50)
		_, err := storage.SaveFile(t.Context(), again, 0, source(chunks(t, 200)))
		require.ErrorIs(t, err, domain.ErrAlreadyExists)
		requireFile(t, storage, item, 1, parts)
	})

	t.Run("загрузка от удалённого пользователя", func(t *testing.T) {
		t.Parallel()

		item := newFile(t, domain.NewUserID())
		_, err := storage.SaveFile(t.Context(), item, 0, source(chunks(t, 100)))
		require.ErrorIs(t, err, domain.ErrUnauthenticated)
		assert.Zero(t, countItems(t, pool, item.ID))
		assert.Zero(t, countChunks(t, pool, item.ID))
	})
}

func TestReplaceFile(t *testing.T) {
	t.Parallel()

	pool := pgtest.Pool(t)
	storage := postgres.New(pool)
	userID := createUser(t, storage)

	t.Run("замена файла", func(t *testing.T) {
		t.Parallel()

		item := newFile(t, userID)
		saveFile(t, storage, item, 0, fullChunks(t, 5))

		replaced := edited(t, item)
		parts := chunks(t, domain.MaxChunk, domain.MaxChunk, 40)
		require.Equal(t, int64(2), saveFile(t, storage, replaced, 1, parts))
		requireFile(t, storage, replaced, 2, parts)
	})

	t.Run("конфликт версий при замене", func(t *testing.T) {
		t.Parallel()

		item := newFile(t, userID)
		saveFile(t, storage, item, 0, chunks(t, 100))
		other := edited(t, item)
		otherParts := chunks(t, 60)
		saveFile(t, storage, other, 1, otherParts)

		_, err := storage.SaveFile(t.Context(), edited(t, item), 1, source(chunks(t, 70)))
		require.ErrorIs(t, err, domain.ErrConflict)
		requireFile(t, storage, other, 2, otherParts)
	})

	t.Run("замена записи другого типа", func(t *testing.T) {
		t.Parallel()

		login := createItem(t, storage, userID, domain.ItemLogin)
		_, err := storage.SaveFile(t.Context(), edited(t, login), 1, source(chunks(t, 70)))
		require.ErrorIs(t, err, domain.ErrInvalidArgument)
		requireItem(t, storage, login)
		assert.Zero(t, countChunks(t, pool, login.ID))
	})

	t.Run("замены несуществующего файла", func(t *testing.T) {
		t.Parallel()

		_, err := storage.SaveFile(t.Context(), newFile(t, userID), 1, source(chunks(t, 70)))
		require.ErrorIs(t, err, domain.ErrNotFound)
	})

	t.Run("обрыв замены", func(t *testing.T) {
		t.Parallel()

		item := newFile(t, userID)
		parts := fullChunks(t, 3)
		saveFile(t, storage, item, 0, parts)

		canceled := failingSource(fullChunks(t, 3), 2, func() ([]byte, error) { return nil, context.Canceled })
		_, err := storage.SaveFile(t.Context(), edited(t, item), 1, canceled)
		require.ErrorIs(t, err, context.Canceled)
		requireFile(t, storage, item, 1, parts)
	})
}

func TestSaveFileSourceErrors(t *testing.T) {
	t.Parallel()

	pool := pgtest.Pool(t)
	storage := postgres.New(pool)
	userID := createUser(t, storage)

	t.Run("размер больше объявленного на третьем куске", func(t *testing.T) {
		t.Parallel()

		item := newFile(t, userID)
		tooLarge := failingSource(fullChunks(t, 4), 3, func() ([]byte, error) {
			return nil, errors.Join(errors.New("куски больше объявленных"), domain.ErrTooLarge)
		})
		_, err := storage.SaveFile(t.Context(), item, 0, tooLarge)
		require.ErrorIs(t, err, domain.ErrTooLarge)
		var pgErr *pgconn.PgError
		assert.NotErrorAs(t, err, &pgErr)
		assert.Zero(t, countItems(t, pool, item.ID))
		assert.Zero(t, countChunks(t, pool, item.ID))
	})

	t.Run("паника в источнике", func(t *testing.T) {
		t.Parallel()

		item := newFile(t, userID)
		panics := failingSource(fullChunks(t, 3), 2, func() ([]byte, error) { panic("сбой чтения стрима") })
		_, err := storage.SaveFile(t.Context(), item, 0, panics)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "сбой чтения стрима")
		assert.Zero(t, countItems(t, pool, item.ID))
	})
}

func TestReplaceDuringReplace(t *testing.T) {
	t.Parallel()

	pool := pgtest.Pool(t)
	storage := postgres.New(pool)
	item := newFile(t, createUser(t, storage))
	saveFile(t, storage, item, 0, chunks(t, 100))

	first := edited(t, item)
	firstParts := fullChunks(t, 2)
	started, release := make(chan struct{}), make(chan struct{})
	next := source(firstParts)
	calls := 0
	held := func() ([]byte, error) {
		calls++
		if calls == 2 {
			close(started)
			<-release
		}
		return next()
	}
	done := make(chan error, 1)
	go func() {
		_, err := storage.SaveFile(t.Context(), first, 1, held)
		done <- err
	}()
	<-started

	start := time.Now()
	_, err := storage.SaveFile(t.Context(), edited(t, item), 1, source(chunks(t, 70)))
	elapsed := time.Since(start)
	close(release)

	require.ErrorIs(t, err, domain.ErrBusy)
	assert.GreaterOrEqual(t, elapsed, 3*time.Second)
	require.NoError(t, <-done)
	requireFile(t, storage, first, 2, firstParts)
}

func TestFileOwners(t *testing.T) {
	t.Parallel()

	pool := pgtest.Pool(t)
	storage := postgres.New(pool)
	alice, bob := createUser(t, storage), createUser(t, storage)
	item := newFile(t, alice)
	parts := chunks(t, 100)
	saveFile(t, storage, item, 0, parts)

	t.Run("чужой файл", func(t *testing.T) {
		_, err := downloadFile(t, storage, bob, item.ID)
		require.ErrorIs(t, err, domain.ErrNotFound)

		replace := edited(t, item)
		replace.UserID = bob
		_, err = storage.SaveFile(t.Context(), replace, 1, source(chunks(t, 70)))
		require.ErrorIs(t, err, domain.ErrNotFound)
		requireFile(t, storage, item, 1, parts)
	})

	t.Run("загрузка с id чужой записи", func(t *testing.T) {
		create := edited(t, item)
		create.UserID = bob
		_, err := storage.SaveFile(t.Context(), create, 0, source(chunks(t, 70)))
		require.ErrorIs(t, err, domain.ErrAlreadyExists)
		requireFile(t, storage, item, 1, parts)
	})
}

func TestFilePartsInBatches(t *testing.T) {
	t.Parallel()

	pool, err := pgxpool.New(t.Context(), pgtest.DSN(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	storage := postgres.New(pool)
	userID := createUser(t, storage)
	item := newFile(t, userID)
	parts := chunks(t, make40(domain.MaxChunk, 100)...)
	saveFile(t, storage, item, 0, parts)

	t.Run("три пачки без занятых соединений", func(t *testing.T) {
		var got [][]byte
		for part, err := range storage.FileParts(t.Context(), userID, item.ID) {
			require.NoError(t, err)
			require.Zero(t, pool.Stat().AcquiredConns(), "соединение занято во время yield")
			if part.Item == nil {
				got = append(got, part.Chunk)
			}
		}
		assert.Equal(t, parts, got)
	})

	t.Run("замена во время скачивания", func(t *testing.T) {
		replaced := edited(t, item)
		var received, errs int
		var lastErr error
		replacedOnce := false
		for part, err := range storage.FileParts(t.Context(), userID, item.ID) {
			if err != nil {
				errs++
				lastErr = err
				continue
			}
			if part.Item != nil {
				assert.Equal(t, int64(1), part.Item.Version)
				continue
			}
			received++
			assert.Equal(t, parts[received-1], part.Chunk, "кусок другой версии")
			if received == 16 && !replacedOnce {
				replacedOnce = true
				saveFile(t, storage, replaced, 1, chunks(t, make40(domain.MaxChunk, 50)...))
			}
		}
		assert.Equal(t, 16, received)
		require.Equal(t, 1, errs)
		require.ErrorIs(t, lastErr, domain.ErrConflict)

		d, err := downloadFile(t, storage, userID, item.ID)
		require.NoError(t, err)
		assert.Equal(t, int64(2), d.item.Version)
		assert.Len(t, d.chunks, 40)
	})

	t.Run("удаление посреди обхода", func(t *testing.T) {
		other := newFile(t, userID)
		saveFile(t, storage, other, 0, fullChunks(t, 20))
		var received int
		var lastErr error
		for part, err := range storage.FileParts(t.Context(), userID, other.ID) {
			if err != nil {
				lastErr = err
				continue
			}
			if part.Item == nil {
				received++
				if received == 1 {
					require.NoError(t, storage.DeleteItem(t.Context(), userID, other.ID, 1))
				}
			}
		}
		assert.Equal(t, 16, received)
		require.ErrorIs(t, lastErr, domain.ErrConflict)
	})

	t.Run("отменённый контекст", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		var errs []error
		for _, err := range storage.FileParts(ctx, userID, item.ID) {
			errs = append(errs, err)
		}
		require.Len(t, errs, 1)
		require.ErrorIs(t, errs[0], context.Canceled)
	})

	t.Run("запись не файл", func(t *testing.T) {
		text := createItem(t, storage, userID, domain.ItemText)
		_, err := downloadFile(t, storage, userID, text.ID)
		require.ErrorIs(t, err, domain.ErrInvalidArgument)
	})
}

func make40(full, last int) []int {
	sizes := make([]int, 40)
	for i := range sizes {
		sizes[i] = full
	}
	sizes[len(sizes)-1] = last
	return sizes
}

func TestFileChunksMigrationUpAndDown(t *testing.T) {
	t.Parallel()

	pool := pgtest.EmptyPool(t)
	for _, name := range []string{
		"000001_create_users.up.sql", "000002_create_items.up.sql", "000003_create_file_chunks.up.sql",
	} {
		sql, err := migrations.FS.ReadFile(name)
		require.NoError(t, err)
		_, err = pool.Exec(t.Context(), string(sql))
		require.NoError(t, err, name)
	}
	userID, itemID := string(domain.NewUserID()), string(domain.NewUserID())
	_, err := pool.Exec(t.Context(),
		`INSERT INTO users (id, login, auth_hash, created_at) VALUES ($1, 'alice', 'h', now())`, userID)
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(),
		`INSERT INTO items (id, user_id, type, data, version, updated_at) VALUES ($1, $2, 3, '\x01', 1, now())`,
		itemID, userID)
	require.NoError(t, err)

	insertChunk := func(seq, n int) error {
		_, err := pool.Exec(t.Context(),
			`INSERT INTO file_chunks (item_id, seq, data) VALUES ($1, $2, $3)`, itemID, seq, make([]byte, n))
		return err
	}
	for _, n := range []int{15, 65553} {
		var pgErr *pgconn.PgError
		require.ErrorAs(t, insertChunk(0, n), &pgErr, "кусок %d байт", n)
		assert.Equal(t, "23514", pgErr.Code)
	}
	require.NoError(t, insertChunk(0, 16))
	require.NoError(t, insertChunk(1, 65552))

	_, err = pool.Exec(t.Context(), `DELETE FROM items WHERE id = $1`, itemID)
	require.NoError(t, err)
	var left int
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT count(*) FROM file_chunks`).Scan(&left))
	assert.Zero(t, left, "куски удаляются вместе с записью")

	down, err := migrations.FS.ReadFile("000003_create_file_chunks.down.sql")
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), string(down))
	require.NoError(t, err)
	assert.False(t, tableExists(t, pool, "file_chunks"))
	assert.True(t, tableExists(t, pool, "items"))
}
