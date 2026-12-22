package grpcapi

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/mgfan1/gophkeeper/internal/domain"
)

func TestToStatus(t *testing.T) {
	t.Parallel()

	internal := errors.New("dial tcp 10.0.0.5:5432: connection refused")
	checkErr := fmt.Errorf("upload file: save file id=42: %w", domain.Invalidf("запись не файл"))
	tests := []struct {
		name     string
		err      error
		wantCode codes.Code
		wantText string
		recorded error
	}{
		{
			name:     "ошибка проверки",
			err:      checkErr,
			wantCode: codes.InvalidArgument,
			wantText: "неверный запрос: запись не файл",
			recorded: checkErr,
		},
		{
			name:     "неверный вход",
			err:      fmt.Errorf("login: login=alice: %w", domain.ErrBadCredentials),
			wantCode: codes.Unauthenticated,
			wantText: "неверный логин или мастер-пароль",
		},
		{
			name:     "нет пользователя",
			err:      fmt.Errorf("get item: %w", domain.ErrUnauthenticated),
			wantCode: codes.Unauthenticated,
			wantText: "сессия недействительна, выполните gophkeeper login",
		},
		{
			name:     "уже существует",
			err:      fmt.Errorf("create user: login=alice: %w", domain.ErrAlreadyExists),
			wantCode: codes.AlreadyExists,
			wantText: "уже существует",
		},
		{
			name:     "не найдено",
			err:      fmt.Errorf("get item: id=42: %w", domain.ErrNotFound),
			wantCode: codes.NotFound,
			wantText: "запись не найдена",
		},
		{
			name:     "конфликт версий",
			err:      fmt.Errorf("update item: update item id=42: %w", domain.ErrConflict),
			wantCode: codes.Aborted,
			wantText: "запись изменили на другом устройстве, повторите команду",
		},
		{
			name:     "строка занята",
			err:      fmt.Errorf("delete item: delete item id=42: %w", domain.ErrBusy),
			wantCode: codes.Aborted,
			wantText: "запись сейчас меняется на другом устройстве, повторите позже",
		},
		{
			name:     "файл больше предела",
			err:      domain.ErrTooLarge,
			wantCode: codes.ResourceExhausted,
			wantText: "размер больше допустимого",
		},
		{
			name:     "куски больше объявленного размера",
			err:      fmt.Errorf("upload file: save file id=42: куски больше объявленных 200 байт: %w", domain.ErrTooLarge),
			wantCode: codes.ResourceExhausted,
			wantText: "размер больше допустимого",
		},
		{
			name:     "перегрузка",
			err:      fmt.Errorf("login: login=alice: %w", domain.ErrOverloaded),
			wantCode: codes.Unavailable,
			wantText: "сервер перегружен, повторите позже",
		},
		{
			name:     "отмена",
			err:      fmt.Errorf("get item: id=42: %w", context.Canceled),
			wantCode: codes.Canceled,
			wantText: "запрос отменён",
		},
		{
			name:     "истёк срок",
			err:      fmt.Errorf("login: login=alice: hash key: %w", context.DeadlineExceeded),
			wantCode: codes.DeadlineExceeded,
			wantText: "срок запроса истёк",
		},
		{
			name:     "внутренняя ошибка",
			err:      internal,
			wantCode: codes.Internal,
			wantText: "внутренняя ошибка сервера",
			recorded: internal,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, c := withCall(t.Context())
			err := toStatus(ctx, tt.err)

			st, ok := status.FromError(err)
			require.True(t, ok)
			assert.Equal(t, tt.wantCode, st.Code())
			assert.Contains(t, st.Message(), tt.wantText)
			assert.NotContains(t, st.Message(), "10.0.0.5")
			assert.NotContains(t, st.Message(), "login=alice")
			assert.NotContains(t, st.Message(), "id=42")
			assert.Equal(t, tt.recorded, c.err)
		})
	}
}

func TestToStatusNil(t *testing.T) {
	t.Parallel()

	require.NoError(t, toStatus(t.Context(), nil))
	assert.Equal(t, codes.Internal, status.Code(toStatus(t.Context(), errors.New("без структуры вызова"))))
}
