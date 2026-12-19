package postgres

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	maxConns    = 20
	connectWait = 30 * time.Second
	retryEvery  = time.Second
)

// Connect открывает пул по dsn и ждёт ответа базы раз в секунду не дольше 30 сек.
func Connect(ctx context.Context, dsn string, logger *slog.Logger) (*pgxpool.Pool, error) {
	cfg, err := poolConfig(dsn)
	if err != nil {
		return nil, err
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}
	if err := waitReady(ctx, pool.Ping, logger); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

func poolConfig(dsn string) (*pgxpool.Config, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("строка подключения к базе не разбирается")
	}
	cfg.MaxConns = maxConns
	return cfg, nil
}

func waitReady(ctx context.Context, ping func(context.Context) error, logger *slog.Logger) error {
	waitCtx, cancel := context.WithTimeout(ctx, connectWait)
	defer cancel()
	ticker := time.NewTicker(retryEvery)
	defer ticker.Stop()

	for {
		err := ping(waitCtx)
		if err == nil {
			return nil
		}
		logger.LogAttrs(ctx, slog.LevelWarn, "база не отвечает", slog.String("error", err.Error()))
		select {
		case <-waitCtx.Done():
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("база не ответила за %s: %w", connectWait, err)
		case <-ticker.C:
		}
	}
}
