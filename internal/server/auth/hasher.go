package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"runtime"
	"time"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/sync/semaphore"

	"github.com/mgfan1/gophkeeper/internal/domain"
)

const maxSlotWait = 5 * time.Second

type limiter struct {
	slots   *semaphore.Weighted
	maxWait time.Duration
}

func newLimiter(n int, maxWait time.Duration) *limiter {
	return &limiter{slots: semaphore.NewWeighted(int64(max(n, 1))), maxWait: maxWait}
}

func (l *limiter) do(ctx context.Context, fn func() error) error {
	waitCtx, cancel := context.WithTimeout(ctx, l.maxWait)
	defer cancel()
	if err := l.slots.Acquire(waitCtx, 1); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return domain.ErrOverloaded
	}
	defer l.slots.Release(1)
	return fn()
}

// Hasher считает bcrypt ключей входа: не больше GOMAXPROCS вычислений сразу, очередь ждёт слот не дольше 5 сек.
type Hasher struct {
	cost  int
	limit *limiter
	dummy []byte
}

// NewHasher создаёт хешер с заданным cost bcrypt и фиктивным хешем того же cost.
func NewHasher(cost int) (*Hasher, error) {
	random := make([]byte, 32)
	_, _ = rand.Read(random)
	dummy, err := bcrypt.GenerateFromPassword(random, cost)
	if err != nil {
		return nil, fmt.Errorf("dummy hash: %w", err)
	}
	return &Hasher{cost: cost, limit: newLimiter(runtime.GOMAXPROCS(0), maxSlotWait), dummy: dummy}, nil
}

// Hash возвращает bcrypt-хеш ключа входа.
func (h *Hasher) Hash(ctx context.Context, key []byte) ([]byte, error) {
	var hash []byte
	err := h.limit.do(ctx, func() error {
		var err error
		hash, err = bcrypt.GenerateFromPassword(key, h.cost)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("hash key: %w", err)
	}
	return hash, nil
}

// Compare сверяет ключ входа с хешем, несовпадение даёт domain.ErrBadCredentials.
func (h *Hasher) Compare(ctx context.Context, hash, key []byte) error {
	return h.limit.do(ctx, func() error { return compare(hash, key) })
}

// CompareDummy сверяет ключ с фиктивным хешем того же cost и даёт domain.ErrBadCredentials.
func (h *Hasher) CompareDummy(ctx context.Context, key []byte) error {
	return h.Compare(ctx, h.dummy, key)
}

func compare(hash, key []byte) error {
	err := bcrypt.CompareHashAndPassword(hash, key)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, bcrypt.ErrMismatchedHashAndPassword):
		return domain.ErrBadCredentials
	default:
		return fmt.Errorf("compare hash: %w", err)
	}
}
