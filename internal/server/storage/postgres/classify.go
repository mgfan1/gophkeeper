package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

type errKind int

const (
	kindOther errKind = iota
	kindUnique
	kindForeignKey
	kindQueryCanceled
	kindLockTimeout
)

func classify(ctx context.Context, err error) (errKind, error) {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	if !ok {
		return kindOther, err
	}
	switch pgErr.Code {
	case "23505":
		return kindUnique, err
	case "23503":
		return kindForeignKey, err
	case "57014":
		if ctxErr := ctx.Err(); ctxErr != nil {
			return kindQueryCanceled, ctxErr
		}
		return kindQueryCanceled, err
	case "55P03":
		return kindLockTimeout, err
	default:
		return kindOther, err
	}
}
