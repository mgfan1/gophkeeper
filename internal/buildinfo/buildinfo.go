package buildinfo

import (
	"fmt"
	"io"
)

var (
	// Version - версия сборки, задаётся через -ldflags -X.
	Version = "N/A"
	// Date - дата сборки в UTC, задаётся через -ldflags -X.
	Date = "N/A"
	// Commit - короткий хеш коммита сборки, задаётся через -ldflags -X.
	Commit = "N/A"
)

// Print выводит в w версию, дату и коммит сборки, пустое значение печатает как N/A.
func Print(w io.Writer, version, date, commit string) {
	fmt.Fprintf(w, "Build version: %s\nBuild date: %s\nBuild commit: %s\n", orNA(version), orNA(date), orNA(commit))
}

func orNA(value string) string {
	if value == "" {
		return "N/A"
	}
	return value
}
