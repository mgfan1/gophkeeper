package postgres_test

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mgfan1/gophkeeper/internal/domain"
	"github.com/mgfan1/gophkeeper/internal/pgtest"
	"github.com/mgfan1/gophkeeper/internal/server/storage/postgres"
	"github.com/mgfan1/gophkeeper/migrations"
)

func randomLogin() string {
	return "user-" + string(domain.NewUserID())[:12]
}

func newUser() domain.User {
	return domain.User{
		ID:        domain.NewUserID(),
		Login:     randomLogin(),
		AuthHash:  []byte("$2a$04$hash"),
		CreatedAt: time.Now().UTC().Truncate(time.Microsecond),
	}
}

func TestCreateAndFindUser(t *testing.T) {
	t.Parallel()

	storage := postgres.New(pgtest.Pool(t))
	user := newUser()

	require.NoError(t, storage.CreateUser(t.Context(), user))
	got, err := storage.UserByLogin(t.Context(), user.Login)

	require.NoError(t, err)
	assert.Equal(t, user.ID, got.ID)
	assert.Equal(t, user.Login, got.Login)
	assert.Equal(t, user.AuthHash, got.AuthHash)
	assert.True(t, user.CreatedAt.Equal(got.CreatedAt))
}

func TestCreateUserTwice(t *testing.T) {
	t.Parallel()

	storage := postgres.New(pgtest.Pool(t))
	user := newUser()
	require.NoError(t, storage.CreateUser(t.Context(), user))

	second := newUser()
	second.Login = user.Login
	err := storage.CreateUser(t.Context(), second)

	require.ErrorIs(t, err, domain.ErrAlreadyExists)
	got, err := storage.UserByLogin(t.Context(), user.Login)
	require.NoError(t, err)
	assert.Equal(t, user.ID, got.ID)
}

func TestUnknownLogin(t *testing.T) {
	t.Parallel()

	_, err := postgres.New(pgtest.Pool(t)).UserByLogin(t.Context(), randomLogin())

	require.ErrorIs(t, err, domain.ErrNotFound)
}

func TestUsersMigrationUpAndDown(t *testing.T) {
	t.Parallel()

	pool := pgtest.EmptyPool(t)
	up, err := migrations.FS.ReadFile("000001_create_users.up.sql")
	require.NoError(t, err)
	down, err := migrations.FS.ReadFile("000001_create_users.down.sql")
	require.NoError(t, err)

	_, err = pool.Exec(t.Context(), string(up))
	require.NoError(t, err)
	assert.True(t, tableExists(t, pool, "users"))

	_, err = pool.Exec(t.Context(),
		`INSERT INTO users (id, login, auth_hash, created_at) VALUES ($1, 'Alice', 'h', now())`, string(domain.NewUserID()))
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	assert.Equal(t, "23514", pgErr.Code)

	_, err = pool.Exec(t.Context(), string(down))
	require.NoError(t, err)
	assert.False(t, tableExists(t, pool, "users"))
}
