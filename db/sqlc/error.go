package db

import (
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	ForeignKeyViolation = "23503"
	UniqueViolation     = "23505"
)

// ErrRecordNotFound is returned by queries (:one) when no row matches.
var ErrRecordNotFound = pgx.ErrNoRows

// ErrorCode returns the Postgres error code (e.g. UniqueViolation), or "" if err is not a Postgres error.
func ErrorCode(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}
