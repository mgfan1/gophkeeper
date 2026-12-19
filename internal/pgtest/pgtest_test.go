package pgtest

import (
	"context"
	"io/fs"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mgfan1/gophkeeper/migrations"
)

func TestMain(m *testing.M) {
	Main(m)
}

func databaseExists(t *testing.T, pool *pgxpool.Pool, name string) bool {
	t.Helper()

	var exists bool
	err := pool.QueryRow(t.Context(), "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)", name).Scan(&exists)
	require.NoError(t, err)
	return exists
}

func lastMigration(t *testing.T) int64 {
	t.Helper()

	files, err := fs.Glob(migrations.FS, "*.up.sql")
	require.NoError(t, err)
	var last int64
	number := regexp.MustCompile(`^\d+`)
	for _, name := range files {
		n, err := strconv.ParseInt(number.FindString(name), 10, 64)
		require.NoError(t, err)
		last = max(last, n)
	}
	return last
}

func TestSharedDatabase(t *testing.T) {
	t.Parallel()

	pool := Pool(t)

	var name string
	require.NoError(t, pool.QueryRow(t.Context(), "SELECT current_database()").Scan(&name))
	assert.True(t, strings.HasPrefix(name, namePrefix), name)
	assert.True(t, databaseExists(t, pool, name))

	var hasTable bool
	require.NoError(t, pool.QueryRow(t.Context(), "SELECT to_regclass('schema_migrations') IS NOT NULL").Scan(&hasTable))
	last := lastMigration(t)
	if last == 0 {
		assert.False(t, hasTable)
		return
	}
	require.True(t, hasTable)
	var version int64
	require.NoError(t, pool.QueryRow(t.Context(), "SELECT version FROM schema_migrations").Scan(&version))
	assert.Equal(t, last, version)
}

func TestEmptyPoolIsDroppedAfterTest(t *testing.T) {
	t.Parallel()

	shared := Pool(t)
	var name string
	t.Run("пустая база", func(t *testing.T) {
		pool := EmptyPool(t)
		require.NoError(t, pool.QueryRow(t.Context(), "SELECT current_database()").Scan(&name))

		var tables int
		require.NoError(t, pool.QueryRow(t.Context(),
			"SELECT count(*) FROM information_schema.tables WHERE table_schema = 'public'").Scan(&tables))
		assert.Zero(t, tables)
	})

	require.NotEmpty(t, name)
	assert.False(t, databaseExists(t, shared, name))
}

func TestCreateAndDropDatabase(t *testing.T) {
	t.Parallel()

	shared := Pool(t)
	dsn := os.Getenv(EnvDSN)
	ctx := context.Background()

	first, firstPool, err := createDatabase(ctx, dsn)
	require.NoError(t, err)
	firstPool.Close()
	second, secondPool, err := createDatabase(ctx, dsn)
	require.NoError(t, err)
	secondPool.Close()

	assert.NotEqual(t, first, second)
	assert.True(t, databaseExists(t, shared, first))

	require.NoError(t, dropDatabase(ctx, dsn, first))
	require.NoError(t, dropDatabase(ctx, dsn, second))
	assert.False(t, databaseExists(t, shared, first))
	assert.False(t, databaseExists(t, shared, second))
}
