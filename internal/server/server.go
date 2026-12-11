package server

import (
	"context"
	"io"

	"github.com/mgfan1/gophkeeper/internal/buildinfo"
)

// Run запускает сервер и возвращает ошибку, если он не смог стартовать или работать.
func Run(_ context.Context, _ []string, _ func(string) string, stderr io.Writer) error {
	buildinfo.Print(stderr, buildinfo.Version, buildinfo.Date, buildinfo.Commit)
	return nil
}
