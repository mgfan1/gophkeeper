// Package migrations хранит SQL-миграции схемы сервера GophKeeper для golang-migrate.
package migrations

import "embed"

// FS - файлы миграций NNNNNN_имя.up.sql и NNNNNN_имя.down.sql, сервер применяет их при старте.
//
//go:embed *.sql
var FS embed.FS
