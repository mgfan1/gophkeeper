package grpcapi

import (
	"context"
	"errors"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/mgfan1/gophkeeper/internal/domain"
	pb "github.com/mgfan1/gophkeeper/internal/proto"
)

const (
	internalMessage      = "внутренняя ошибка сервера"
	sessionMessage       = "сессия недействительна, выполните gophkeeper login"
	badLoginMessage      = "неверный логин или мастер-пароль"
	notFoundMessage      = "запись не найдена"
	alreadyExistsMessage = "уже существует"
)

var alreadyExistsMessages = map[string]string{
	pb.Auth_Register_FullMethodName: "логин занят",
}

func toStatus(ctx context.Context, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, domain.ErrInvalidArgument):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, domain.ErrBadCredentials):
		return status.Error(codes.Unauthenticated, badLoginMessage)
	case errors.Is(err, domain.ErrUnauthenticated):
		return status.Error(codes.Unauthenticated, sessionMessage)
	case errors.Is(err, domain.ErrAlreadyExists):
		return status.Error(codes.AlreadyExists, messageFor(ctx, alreadyExistsMessages, alreadyExistsMessage))
	case errors.Is(err, domain.ErrNotFound):
		return status.Error(codes.NotFound, notFoundMessage)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return status.FromContextError(err).Err()
	default:
		if c := callFrom(ctx); c != nil {
			c.err = err
		}
		return status.Error(codes.Internal, internalMessage)
	}
}

func messageFor(ctx context.Context, messages map[string]string, fallback string) string {
	method, _ := grpc.Method(ctx)
	if msg, ok := messages[method]; ok {
		return msg
	}
	return fallback
}
