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
	tests := []struct {
		name     string
		err      error
		wantCode codes.Code
		wantText string
		recorded error
	}{
		{
			name:     "ошибка проверки",
			err:      fmt.Errorf("%w: id не UUID", domain.ErrInvalidArgument),
			wantCode: codes.InvalidArgument,
			wantText: "id не UUID",
		},
		{name: "отмена", err: fmt.Errorf("query: %w", context.Canceled), wantCode: codes.Canceled},
		{name: "истёк срок", err: context.DeadlineExceeded, wantCode: codes.DeadlineExceeded},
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
			assert.Equal(t, tt.recorded, c.err)
		})
	}
}

func TestToStatusNil(t *testing.T) {
	t.Parallel()

	require.NoError(t, toStatus(t.Context(), nil))
	assert.Equal(t, codes.Internal, status.Code(toStatus(t.Context(), errors.New("без структуры вызова"))))
}
