package server

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/keepalive"

	"github.com/mgfan1/gophkeeper/internal/server/grpcapi"
)

const (
	maxRecvMsgSize       = 1 << 20
	maxHeaderListSize    = 8 << 10
	maxConcurrentStreams = 64
	keepaliveTime        = time.Minute
	keepaliveTimeout     = 20 * time.Second
)

func newGRPCServer(cert tls.Certificate, logger *slog.Logger, tokens grpcapi.TokenVerifier) (*grpc.Server, *health.Server) {
	unary := []grpc.UnaryServerInterceptor{grpcapi.UnaryLogging(logger), grpcapi.UnaryRecovery(logger)}
	stream := []grpc.StreamServerInterceptor{grpcapi.StreamLogging(logger), grpcapi.StreamRecovery(logger)}
	if tokens != nil {
		unary = append(unary, grpcapi.UnaryAuth(tokens, logger))
		stream = append(stream, grpcapi.StreamAuth(tokens, logger))
	}
	srv := grpc.NewServer(
		grpc.Creds(credentials.NewTLS(&tls.Config{
			Certificates: []tls.Certificate{cert},
			MinVersion:   tls.VersionTLS12,
		})),
		grpc.MaxRecvMsgSize(maxRecvMsgSize),
		grpc.MaxHeaderListSize(maxHeaderListSize),
		grpc.MaxConcurrentStreams(maxConcurrentStreams),
		grpc.KeepaliveParams(keepalive.ServerParameters{Time: keepaliveTime, Timeout: keepaliveTimeout}),
		grpc.ChainUnaryInterceptor(unary...),
		grpc.ChainStreamInterceptor(stream...),
	)
	healthSrv := health.NewServer()
	healthpb.RegisterHealthServer(srv, healthSrv)
	return srv, healthSrv
}

func serve(ctx context.Context, srv *grpc.Server, healthSrv *health.Server, lis net.Listener,
	timeout time.Duration, closePool func(), logger *slog.Logger,
) error {
	served := make(chan error, 1)
	go func() { served <- srv.Serve(lis) }()

	select {
	case err := <-served:
		logger.LogAttrs(ctx, slog.LevelError, "сервер перестал принимать вызовы", slog.String("error", err.Error()))
		stop(ctx, srv, healthSrv, timeout, logger)
		closePool()
		return err
	case <-ctx.Done():
	}

	logger.LogAttrs(ctx, slog.LevelInfo, "остановка", slog.String("cause", context.Cause(ctx).Error()))
	stop(ctx, srv, healthSrv, timeout, logger)
	if err := <-served; err != nil && !errors.Is(err, grpc.ErrServerStopped) {
		logger.LogAttrs(ctx, slog.LevelError, "сервер остановился с ошибкой", slog.String("error", err.Error()))
	}
	closePool()
	logger.LogAttrs(ctx, slog.LevelInfo, "сервер остановлен")
	return nil
}

func stop(ctx context.Context, srv *grpc.Server, healthSrv *health.Server, timeout time.Duration, logger *slog.Logger) {
	healthSrv.Shutdown()
	stopped := make(chan struct{})
	go func() {
		srv.GracefulStop()
		close(stopped)
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-stopped:
	case <-timer.C:
		logger.LogAttrs(ctx, slog.LevelWarn, "срок остановки истёк, вызовы прерваны", slog.String("timeout", timeout.String()))
		srv.Stop()
		<-stopped
	}
}
