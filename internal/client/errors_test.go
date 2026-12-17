package client

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "github.com/mgfan1/gophkeeper/internal/proto"
)

func TestFromStatus(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		method string
		code   codes.Code
		msg    string
		want   error
	}{
		{"неверный вход", pb.Auth_Login_FullMethodName, codes.Unauthenticated, "x", ErrBadCredentials},
		{"неверная регистрация", pb.Auth_Register_FullMethodName, codes.Unauthenticated, "x", ErrBadCredentials},
		{"токен отклонён", pb.Vault_GetItem_FullMethodName, codes.Unauthenticated, "x", ErrSessionInvalid},
		{"логин занят", pb.Auth_Register_FullMethodName, codes.AlreadyExists, "x", ErrLoginTaken},
		{"id занят", pb.Vault_CreateItem_FullMethodName, codes.AlreadyExists, "x", ErrItemExists},
		{"нет записи", pb.Vault_GetItem_FullMethodName, codes.NotFound, "x", ErrNotFound},
		{"запись меняется", pb.Vault_UpdateItem_FullMethodName, codes.Aborted, ErrBusy.Error(), ErrBusy},
		{"посторонний текст", pb.Vault_UpdateItem_FullMethodName, codes.Aborted, "boom", ErrConflict},
		{"много загрузок", pb.Vault_UploadFile_FullMethodName, codes.ResourceExhausted, ErrTooManyUploads.Error(), ErrTooManyUploads},
		{"большой размер", pb.Vault_UploadFile_FullMethodName, codes.ResourceExhausted, "boom", ErrTooLarge},
		{"срок", pb.Vault_GetItem_FullMethodName, codes.DeadlineExceeded, "x", ErrTimeout},
		{"отмена", pb.Vault_GetItem_FullMethodName, codes.Canceled, "x", ErrCanceled},
		{"недоступен", pb.Vault_ListItems_FullMethodName, codes.Unavailable, "connection refused", ErrUnavailable},
		{"проверка", pb.Vault_CreateItem_FullMethodName, codes.InvalidArgument, "id не UUID", ErrRejected},
		{"неизвестная ошибка", pb.Vault_GetItem_FullMethodName, codes.Internal, "boom", ErrInternal},
		{"неизвестный код", pb.Vault_GetItem_FullMethodName, codes.DataLoss, "boom", ErrInternal},
	}
	for _, tt := range tests {
		err := fromStatus(tt.method, status.Error(tt.code, tt.msg))
		require.ErrorIs(t, err, tt.want, tt.name)
		if !errors.Is(tt.want, ErrUnavailable) && !errors.Is(tt.want, ErrRejected) {
			assert.NotContains(t, err.Error(), "boom", tt.name)
		}
	}

	require.NoError(t, fromStatus(pb.Vault_GetItem_FullMethodName, nil))
	require.ErrorIs(t, fromStatus("", fmt.Errorf("call: %w", context.Canceled)), ErrCanceled)
	require.ErrorIs(t, fromStatus("", context.DeadlineExceeded), ErrTimeout)
	require.ErrorIs(t, fromStatus("", errors.New("dial tcp")), ErrUnavailable)
}

func TestUnavailableCauses(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		msg  string
		want string
	}{
		{name: "чужой сертификат", msg: "authentication handshake: x509: certificate signed by unknown authority",
			want: "сертификат сервера не прошёл проверку"},
		{name: "соединение отклонено", msg: "dial tcp 127.0.0.1:1: connectex: No connection could be made because the target machine actively refused it.",
			want: "сервер отклонил соединение"},
		{name: "нет хоста", msg: "dial tcp: lookup nohost.test: no such host", want: "адрес сервера не найден"},
		{name: "прочее", msg: "connection reset by peer", want: "connection reset by peer"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := fromStatus(pb.Vault_GetItem_FullMethodName, status.Error(codes.Unavailable, tt.msg))
			require.ErrorIs(t, err, ErrUnavailable)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}

func TestMaybeApplied(t *testing.T) {
	t.Parallel()

	assert.True(t, MaybeApplied(ErrTimeout))
	assert.True(t, MaybeApplied(fmt.Errorf("%w: connection reset", ErrUnavailable)))
	assert.True(t, MaybeApplied(ErrCanceled))
	assert.False(t, MaybeApplied(ErrConflict))
	assert.False(t, MaybeApplied(nil))
}

func TestServerTextSanitized(t *testing.T) {
	t.Parallel()

	err := fromStatus(pb.Vault_ListItems_FullMethodName, status.Error(codes.Unavailable, "down\x1b[2J now"))
	assert.True(t, strings.HasPrefix(err.Error(), "сервер недоступен"))
	assert.NotContains(t, err.Error(), "\x1b")

	err = fromStatus(pb.Vault_CreateItem_FullMethodName, status.Error(codes.InvalidArgument, "bad\x1b]0;title\a id"))
	assert.True(t, strings.HasPrefix(err.Error(), "сервер отклонил запрос"))
	assert.NotContains(t, err.Error(), "\x1b")
	assert.NotContains(t, err.Error(), "\a")

	long := strings.Repeat("я", 300)
	err = fromStatus(pb.Vault_CreateItem_FullMethodName, status.Error(codes.InvalidArgument, long))
	reason := strings.TrimPrefix(err.Error(), ErrRejected.Error()+": ")
	assert.Equal(t, 200, utf8.RuneCountInString(reason))
}
