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
	conflictMessage      = "запись изменили на другом устройстве, повторите команду"
	busyMessage          = pb.BusyMessage
	overloadedMessage    = "сервер перегружен, повторите позже"
	tooLargeMessage      = "размер больше допустимого"
	uploadsMessage       = pb.UploadsMessage
	canceledMessage      = "запрос отменён"
	deadlineMessage      = "срок запроса истёк"
)

var alreadyExistsMessages = map[string]string{
	pb.Auth_Register_FullMethodName:    "логин занят",
	pb.Vault_CreateItem_FullMethodName: "запись с таким id уже есть",
	pb.Vault_UploadFile_FullMethodName: "запись с таким id уже есть",
}

func toStatus(ctx context.Context, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, domain.ErrInvalidArgument):
		record(ctx, err)
		if invalid, ok := errors.AsType[*domain.InvalidError](err); ok {
			return status.Error(codes.InvalidArgument, invalid.Error())
		}
		return status.Error(codes.InvalidArgument, domain.ErrInvalidArgument.Error())
	case errors.Is(err, domain.ErrBadCredentials):
		return status.Error(codes.Unauthenticated, badLoginMessage)
	case errors.Is(err, domain.ErrUnauthenticated):
		return status.Error(codes.Unauthenticated, sessionMessage)
	case errors.Is(err, domain.ErrAlreadyExists):
		return status.Error(codes.AlreadyExists, messageFor(ctx, alreadyExistsMessages, alreadyExistsMessage))
	case errors.Is(err, domain.ErrNotFound):
		return status.Error(codes.NotFound, notFoundMessage)
	case errors.Is(err, domain.ErrTooLarge):
		return status.Error(codes.ResourceExhausted, tooLargeMessage)
	case errors.Is(err, domain.ErrOverloaded):
		return status.Error(codes.Unavailable, overloadedMessage)
	case errors.Is(err, domain.ErrBusy):
		return status.Error(codes.Aborted, busyMessage)
	case errors.Is(err, domain.ErrConflict):
		return status.Error(codes.Aborted, conflictMessage)
	case errors.Is(err, context.Canceled):
		return status.Error(codes.Canceled, canceledMessage)
	case errors.Is(err, context.DeadlineExceeded):
		return status.Error(codes.DeadlineExceeded, deadlineMessage)
	default:
		record(ctx, err)
		return status.Error(codes.Internal, internalMessage)
	}
}

func record(ctx context.Context, err error) {
	if c := callFrom(ctx); c != nil {
		c.err = err
	}
}

func messageFor(ctx context.Context, messages map[string]string, fallback string) string {
	method, _ := grpc.Method(ctx)
	if msg, ok := messages[method]; ok {
		return msg
	}
	return fallback
}
