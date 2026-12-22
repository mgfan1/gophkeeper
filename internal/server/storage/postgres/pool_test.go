package postgres

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestPoolConfigKeepsTwentyConnections(t *testing.T) {
	t.Parallel()

	cfg, err := poolConfig("postgres://gophkeeper@localhost:5432/gophkeeper?pool_max_conns=5")
	require.NoError(t, err)
	assert.Equal(t, int32(20), cfg.MaxConns)
}

func TestPoolConfigHidesParseError(t *testing.T) {
	t.Parallel()

	_, err := poolConfig("postgres://gophkeeper:s3cret-pass@localhost:notaport/gophkeeper")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "s3cret-pass")
}

func TestWaitReadyDatabaseStartsLater(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var logs lockedBuffer
		start := time.Now()
		ping := func(context.Context) error {
			if time.Since(start) < 5*time.Second {
				return errors.New("connection refused")
			}
			return nil
		}

		err := waitReady(t.Context(), ping, slog.New(slog.NewJSONHandler(&logs, nil)))

		require.NoError(t, err)
		assert.Equal(t, 5*time.Second, time.Since(start))
		assert.Equal(t, 5, strings.Count(logs.String(), `"level":"WARN"`))
	})
}

func TestWaitReadyDatabaseUnavailable(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		ping := func(context.Context) error { return errors.New("connection refused") }

		err := waitReady(t.Context(), ping, slog.New(slog.DiscardHandler))

		require.Error(t, err)
		assert.Contains(t, err.Error(), "connection refused")
		assert.Equal(t, 30*time.Second, time.Since(start))
	})
}

func TestWaitReadyStopsOnCancel(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(3*time.Second, cancel)
		start := time.Now()

		err := waitReady(ctx, func(context.Context) error { return errors.New("connection refused") }, slog.New(slog.DiscardHandler))

		require.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, 3*time.Second, time.Since(start))
	})
}

func TestConnectHidesPassword(t *testing.T) {
	t.Parallel()

	var logs lockedBuffer
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	_, err := Connect(ctx, "postgres://gophkeeper:s3cret-pass@127.0.0.1:1/gophkeeper?connect_timeout=1", slog.New(slog.NewJSONHandler(&logs, nil)))

	require.Error(t, err)
	assert.NotContains(t, err.Error(), "s3cret-pass")
	assert.Contains(t, logs.String(), `"level":"WARN"`)
	assert.NotContains(t, logs.String(), "s3cret-pass")
}
