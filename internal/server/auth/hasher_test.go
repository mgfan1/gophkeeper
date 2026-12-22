package auth

import (
	"bytes"
	"context"
	"runtime"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"github.com/mgfan1/gophkeeper/internal/domain"
)

func TestHashAndCompare(t *testing.T) {
	t.Parallel()

	h, err := NewHasher(bcrypt.MinCost)
	require.NoError(t, err)
	key := bytes.Repeat([]byte{1}, 32)

	hash, err := h.Hash(t.Context(), key)
	require.NoError(t, err)
	assert.NotContains(t, string(hash), string(key))

	require.NoError(t, h.Compare(t.Context(), hash, key))
	require.ErrorIs(t, h.Compare(t.Context(), hash, bytes.Repeat([]byte{2}, 32)), domain.ErrBadCredentials)
	require.ErrorIs(t, h.CompareDummy(t.Context(), key), domain.ErrBadCredentials)

	err = h.Compare(t.Context(), []byte("broken"), key)
	require.Error(t, err)
	assert.NotErrorIs(t, err, domain.ErrBadCredentials)
}

func TestDummyHashUsesHasherCost(t *testing.T) {
	t.Parallel()

	h, err := NewHasher(bcrypt.MinCost + 1)
	require.NoError(t, err)

	cost, err := bcrypt.Cost(h.dummy)
	require.NoError(t, err)
	assert.Equal(t, bcrypt.MinCost+1, cost)
}

func TestKeyBytesAfterZero(t *testing.T) {
	t.Parallel()

	h, err := NewHasher(bcrypt.MinCost)
	require.NoError(t, err)
	first := append([]byte{7, 0}, bytes.Repeat([]byte{1}, 30)...)
	second := append([]byte{7, 0}, bytes.Repeat([]byte{2}, 30)...)

	hash, err := h.Hash(t.Context(), first)
	require.NoError(t, err)

	require.ErrorIs(t, h.Compare(t.Context(), hash, second), domain.ErrBadCredentials)
}

func TestLimiterWaitsUntilDeadline(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		l := newLimiter(1, time.Minute)
		release := make(chan struct{})
		go func() { _ = l.do(context.Background(), func() error { <-release; return nil }) }()
		synctest.Wait()

		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		start := time.Now()
		called := false
		err := l.do(ctx, func() error { called = true; return nil })

		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Equal(t, time.Second, time.Since(start))
		assert.False(t, called)

		close(release)
		synctest.Wait()
		require.NoError(t, l.do(t.Context(), func() error { called = true; return nil }))
		assert.True(t, called)
	})
}

func TestLimiterCancelInQueue(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		l := newLimiter(1, time.Minute)
		release := make(chan struct{})
		go func() { _ = l.do(context.Background(), func() error { <-release; return nil }) }()
		synctest.Wait()

		ctx, cancel := context.WithCancel(t.Context())
		called := false
		result := make(chan error, 1)
		go func() { result <- l.do(ctx, func() error { called = true; return nil }) }()
		synctest.Wait()
		cancel()

		require.ErrorIs(t, <-result, context.Canceled)
		assert.False(t, called)
		close(release)
	})
}

func TestLimiterOverloaded(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		l := newLimiter(1, 5*time.Second)
		release := make(chan struct{})
		go func() { _ = l.do(context.Background(), func() error { <-release; return nil }) }()
		synctest.Wait()

		start := time.Now()
		called := false
		err := l.do(t.Context(), func() error { called = true; return nil })

		require.ErrorIs(t, err, domain.ErrOverloaded)
		assert.Equal(t, 5*time.Second, time.Since(start))
		assert.False(t, called)
		close(release)
	})
}

func TestHasherSlotsMatchProcs(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		h, err := NewHasher(bcrypt.MinCost)
		require.NoError(t, err)
		procs := runtime.GOMAXPROCS(0)
		var entered atomic.Int64
		release := make(chan struct{})
		for range procs {
			go func() {
				_ = h.limit.do(context.Background(), func() error { entered.Add(1); <-release; return nil })
			}()
		}
		synctest.Wait()
		require.Equal(t, int64(procs), entered.Load())

		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		require.ErrorIs(t, h.limit.do(ctx, func() error { return nil }), context.DeadlineExceeded)

		close(release)
		synctest.Wait()
		require.NoError(t, h.limit.do(t.Context(), func() error { return nil }))
	})
}
