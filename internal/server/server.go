package server

import (
	"context"
	"errors"
	"flag"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"

	"github.com/mgfan1/gophkeeper/internal/buildinfo"
	pb "github.com/mgfan1/gophkeeper/internal/proto"
	"github.com/mgfan1/gophkeeper/internal/server/app"
	"github.com/mgfan1/gophkeeper/internal/server/auth"
	"github.com/mgfan1/gophkeeper/internal/server/config"
	"github.com/mgfan1/gophkeeper/internal/server/grpcapi"
	"github.com/mgfan1/gophkeeper/internal/server/storage/postgres"
	"github.com/mgfan1/gophkeeper/migrations"
)

const (
	bcryptCost    = 12
	chunkWait     = 30 * time.Second
	ownerUploads  = 2
	minUploadRate = 64 << 10
)

type registerFunc func(srv grpc.ServiceRegistrar, pool *pgxpool.Pool)

type systemClock struct{}

func (systemClock) Now() time.Time {
	return time.Now()
}

// Run запускает сервер и возвращает ошибку, если он не смог стартовать или работать.
func Run(ctx context.Context, args []string, getenv func(string) string, stderr io.Writer) error {
	ctx, stop := notifyContext(ctx)
	defer stop()
	return run(ctx, args, getenv, stderr, nil)
}

func notifyContext(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop)
	return ctx, stop
}

func run(ctx context.Context, args []string, getenv func(string) string, stderr io.Writer, register registerFunc) error {
	level := new(slog.LevelVar)
	logger := slog.New(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: level}))

	cfg, err := config.Parse(args, getenv)
	if errors.Is(err, flag.ErrHelp) {
		config.Usage(stderr)
		return nil
	}
	if err != nil {
		for _, e := range flatten(err) {
			logger.LogAttrs(ctx, slog.LevelError, "ошибка конфигурации", slog.String("error", e.Error()))
		}
		return err
	}
	level.Set(cfg.LogLevel)

	tokens, err := auth.NewTokens(cfg.JWTSecret)
	if err != nil {
		logger.LogAttrs(ctx, slog.LevelError, "ошибка конфигурации", slog.String("error", err.Error()))
		return err
	}
	hasher, err := auth.NewHasher(bcryptCost)
	if err != nil {
		logger.LogAttrs(ctx, slog.LevelError, "хешер не создан", slog.String("error", err.Error()))
		return err
	}

	pool, err := postgres.Connect(ctx, cfg.DatabaseURI, logger.With("component", "postgres"))
	if err != nil {
		if ctx.Err() != nil {
			logger.LogAttrs(ctx, slog.LevelInfo, "остановка до старта")
			return nil //nolint:nilerr // сигнал до старта сервера - штатная остановка
		}
		logger.LogAttrs(ctx, slog.LevelError, "база недоступна", slog.String("error", err.Error()))
		return err
	}
	err = postgres.Migrate(ctx, pool, migrations.FS)
	if ctx.Err() != nil {
		pool.Close()
		logger.LogAttrs(ctx, slog.LevelInfo, "остановка до старта")
		return nil //nolint:nilerr // сигнал во время миграций - штатная остановка
	}
	if err != nil {
		pool.Close()
		logger.LogAttrs(ctx, slog.LevelError, "миграции не применились", slog.String("error", err.Error()))
		return err
	}

	lis, err := new(net.ListenConfig).Listen(ctx, "tcp", cfg.Address)
	if err != nil {
		pool.Close()
		logger.LogAttrs(ctx, slog.LevelError, "порт не открылся", slog.String("error", err.Error()))
		return err
	}

	storage := postgres.New(pool)
	srv, healthSrv := newGRPCServer(cfg.Certificate, logger.With("component", "grpc"), tokens)
	pb.RegisterAuthServer(srv, grpcapi.NewAuthServer(app.NewAuth(storage, hasher, tokens, systemClock{})))
	vault := app.NewVault(storage, storage, systemClock{}, cfg.MaxFileSize)
	pb.RegisterVaultServer(srv, grpcapi.NewVaultServer(vault, fileLimits(pool.Config().MaxConns)))
	if register != nil {
		register(srv, pool)
	}
	logger.LogAttrs(ctx, slog.LevelInfo, "сервер запущен",
		slog.String("addr", lis.Addr().String()),
		slog.String("version", buildinfo.Version),
	)
	return serve(ctx, srv, healthSrv, lis, cfg.ShutdownTimeout, pool.Close, logger)
}

func fileLimits(maxConns int32) grpcapi.FileLimits {
	return grpcapi.FileLimits{ChunkWait: chunkWait, Uploads: int64(maxConns / 2), PerOwner: ownerUploads, MinRate: minUploadRate}
}

func flatten(err error) []error {
	var joined interface{ Unwrap() []error }
	if !errors.As(err, &joined) {
		return []error{err}
	}
	var all []error
	for _, e := range joined.Unwrap() {
		all = append(all, flatten(e)...)
	}
	return all
}
