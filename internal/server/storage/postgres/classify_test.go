package postgres

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
)

func TestClassify(t *testing.T) {
	t.Parallel()

	pgErr := func(code string) error {
		return fmt.Errorf("insert item: %w", &pgconn.PgError{Code: code})
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	expired, stop := context.WithDeadline(t.Context(), time.Unix(0, 0))
	defer stop()
	plain := errors.New("broken pipe")

	tests := []struct {
		name     string
		ctx      context.Context
		err      error
		wantKind errKind
		wantErr  error
	}{
		{name: "уникальность", ctx: t.Context(), err: pgErr("23505"), wantKind: kindUnique},
		{name: "внешний ключ", ctx: t.Context(), err: pgErr("23503"), wantKind: kindForeignKey},
		{name: "отмена запроса", ctx: t.Context(), err: pgErr("57014"), wantKind: kindQueryCanceled},
		{name: "отмена запроса с отменённым контекстом", ctx: canceled, err: pgErr("57014"), wantKind: kindQueryCanceled, wantErr: context.Canceled},
		{name: "отмена запроса по сроку", ctx: expired, err: pgErr("57014"), wantKind: kindQueryCanceled, wantErr: context.DeadlineExceeded},
		{name: "срок блокировки", ctx: t.Context(), err: pgErr("55P03"), wantKind: kindLockTimeout},
		{name: "другой код", ctx: t.Context(), err: pgErr("42P01"), wantKind: kindOther},
		{name: "ошибка не из PostgreSQL", ctx: t.Context(), err: plain, wantKind: kindOther, wantErr: plain},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			kind, err := classify(tt.ctx, tt.err)

			assert.Equal(t, tt.wantKind, kind)
			want := tt.wantErr
			if want == nil {
				want = tt.err
			}
			assert.ErrorIs(t, err, want)
		})
	}
}
