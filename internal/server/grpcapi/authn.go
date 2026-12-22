package grpcapi

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/mgfan1/gophkeeper/internal/domain"
)

var publicServices = []string{"/gophkeeper.v1.Auth/", "/grpc.health.v1.Health/"}

// TokenVerifier - проверка токена сессии.
type TokenVerifier interface {
	// Verify проверяет токен и возвращает id пользователя из него.
	Verify(token string) (domain.UserID, error)
}

// UnaryAuth требует действующий токен у unary-вызовов всех сервисов, кроме Auth и проверки здоровья.
func UnaryAuth(tokens TokenVerifier, logger *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if isPublic(info.FullMethod) {
			return handler(ctx, req)
		}
		ctx, err := authenticate(ctx, tokens, logger)
		if err != nil {
			return nil, err
		}
		return handler(ctx, req)
	}
}

// StreamAuth требует действующий токен у стримов всех сервисов, кроме Auth и проверки здоровья.
func StreamAuth(tokens TokenVerifier, logger *slog.Logger) grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		if isPublic(info.FullMethod) {
			return handler(srv, ss)
		}
		ctx, err := authenticate(ss.Context(), tokens, logger)
		if err != nil {
			return err
		}
		return handler(srv, &serverStream{ServerStream: ss, ctx: ctx})
	}
}

func isPublic(method string) bool {
	for _, prefix := range publicServices {
		if strings.HasPrefix(method, prefix) {
			return true
		}
	}
	return false
}

func authenticate(ctx context.Context, tokens TokenVerifier, logger *slog.Logger) (context.Context, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	values := md.Get("authorization")
	if len(values) != 1 {
		return nil, reject(ctx, logger, errors.New("в authorization не одно значение"))
	}
	token, ok := strings.CutPrefix(values[0], "Bearer ")
	if !ok || token == "" {
		return nil, reject(ctx, logger, errors.New("в authorization нет токена Bearer"))
	}
	userID, err := tokens.Verify(token)
	if err != nil {
		return nil, reject(ctx, logger, err)
	}
	setUserID(ctx, string(userID))
	return domain.ContextWithUserID(ctx, userID), nil
}

func reject(ctx context.Context, logger *slog.Logger, reason error) error {
	logger.LogAttrs(ctx, slog.LevelDebug, "токен отклонён", slog.String("reason", reason.Error()))
	return status.Error(codes.Unauthenticated, sessionMessage)
}
