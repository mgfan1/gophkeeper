package postgres_test

import (
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mgfan1/gophkeeper/internal/pgtest"
	"github.com/mgfan1/gophkeeper/internal/server/storage/postgres"
)

func TestMain(m *testing.M) {
	pgtest.Main(m)
}

func testMigrations() fstest.MapFS {
	return fstest.MapFS{
		"000001_create_notes.up.sql":   {Data: []byte("CREATE TABLE notes (id integer PRIMARY KEY);")},
		"000001_create_notes.down.sql": {Data: []byte("DROP TABLE notes;")},
		"000002_add_text.up.sql":       {Data: []byte("ALTER TABLE notes ADD COLUMN text text;")},
		"000002_add_text.down.sql":     {Data: []byte("ALTER TABLE notes DROP COLUMN text;")},
	}
}

func migrationVersion(t *testing.T, pool *pgxpool.Pool) (int64, bool) {
	t.Helper()

	var version int64
	var dirty bool
	err := pool.QueryRow(t.Context(), "SELECT version, dirty FROM schema_migrations").Scan(&version, &dirty)
	require.NoError(t, err)
	return version, dirty
}

func tableExists(t *testing.T, pool *pgxpool.Pool, name string) bool {
	t.Helper()

	var exists bool
	err := pool.QueryRow(t.Context(), "SELECT to_regclass($1) IS NOT NULL", name).Scan(&exists)
	require.NoError(t, err)
	return exists
}

func TestMigrateTwice(t *testing.T) {
	t.Parallel()

	pool := pgtest.EmptyPool(t)
	require.NoError(t, postgres.Migrate(t.Context(), pool, testMigrations()))
	require.NoError(t, postgres.Migrate(t.Context(), pool, testMigrations()))

	version, dirty := migrationVersion(t, pool)
	assert.Equal(t, int64(2), version)
	assert.False(t, dirty)
	require.NoError(t, pool.Ping(t.Context()))
}

func TestMigrateDirtySchema(t *testing.T) {
	t.Parallel()

	pool := pgtest.EmptyPool(t)
	require.NoError(t, postgres.Migrate(t.Context(), pool, testMigrations()))
	_, err := pool.Exec(t.Context(), "UPDATE schema_migrations SET dirty = true")
	require.NoError(t, err)

	err = postgres.Migrate(t.Context(), pool, testMigrations())

	require.Error(t, err)
	assert.Contains(t, err.Error(), "2")
	assert.Contains(t, err.Error(), "грязном")
}

func TestMigrateReportsSQLError(t *testing.T) {
	t.Parallel()

	pool := pgtest.EmptyPool(t)
	broken := fstest.MapFS{
		"000001_broken.up.sql":   {Data: []byte("CREATE TABLE notes (id integer PRIMARY KEY, id integer);")},
		"000001_broken.down.sql": {Data: []byte("DROP TABLE notes;")},
	}

	err := postgres.Migrate(t.Context(), pool, broken)

	require.Error(t, err)
	assert.Contains(t, err.Error(), `column "id" specified more than once`)
	require.NoError(t, pool.Ping(t.Context()))
}

func TestMigrateEmptySet(t *testing.T) {
	t.Parallel()

	pool := pgtest.EmptyPool(t)

	require.NoError(t, postgres.Migrate(t.Context(), pool, fstest.MapFS{}))
	assert.False(t, tableExists(t, pool, "schema_migrations"))
}
