package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRun(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		args          []string
		wantCode      int
		wantStdout    []string
		wantStderr    []string
		notInStderr   []string
		wantNoStdout  bool
		wantNoStderr  bool
		sameStdoutAs  []string
		extraCommands []*command
	}{
		{
			name:         "без аргументов",
			wantCode:     0,
			wantStdout:   []string{"Использование: gophkeeper", "\n  version ", "\n  help "},
			wantNoStderr: true,
		},
		{
			name:         "флаг -h",
			args:         []string{"-h"},
			wantCode:     0,
			sameStdoutAs: []string{"help"},
			wantNoStderr: true,
		},
		{
			name:         "справка по команде через help",
			args:         []string{"help", "version"},
			wantCode:     0,
			wantStdout:   []string{"Использование: gophkeeper version", "версия, дата и коммит сборки"},
			wantNoStderr: true,
		},
		{
			name:         "справка по команде через -h",
			args:         []string{"version", "-h"},
			wantCode:     0,
			sameStdoutAs: []string{"help", "version"},
			wantNoStderr: true,
		},
		{
			name:         "версия сборки",
			args:         []string{"version"},
			wantCode:     0,
			wantStdout:   []string{"Build version: ", "Build date: ", "Build commit: "},
			wantNoStderr: true,
		},
		{
			name:         "неизвестная команда",
			args:         []string{"sync"},
			wantCode:     2,
			wantStderr:   []string{`неизвестная команда "sync"`, "Использование: gophkeeper"},
			wantNoStdout: true,
		},
		{
			name:         "неизвестный флаг",
			args:         []string{"-verbose", "version"},
			wantCode:     2,
			wantStderr:   []string{"flag provided but not defined: -verbose", "Использование: gophkeeper"},
			wantNoStdout: true,
		},
		{
			name:         "лишний аргумент",
			args:         []string{"version", "extra"},
			wantCode:     2,
			wantStderr:   []string{"команда version не принимает аргументов", "Использование: gophkeeper version"},
			wantNoStdout: true,
		},
		{
			name:         "справка о неизвестной команде",
			args:         []string{"help", "sync"},
			wantCode:     2,
			wantStderr:   []string{`неизвестная команда "sync"`},
			wantNoStdout: true,
		},
		{
			name:         "два аргумента у help",
			args:         []string{"help", "version", "help"},
			wantCode:     2,
			wantStderr:   []string{"команда help принимает не больше одного аргумента"},
			wantNoStdout: true,
		},
		{
			name:     "паника в команде",
			args:     []string{"boom"},
			wantCode: 1,
			extraCommands: []*command{{
				name:    "boom",
				summary: "паникует",
				setup: func(*flag.FlagSet) action {
					return func(context.Context, []string) error {
						panic("boom")
					}
				},
			}},
			wantStderr:   []string{"внутренняя ошибка клиента"},
			notInStderr:  []string{"boom", "goroutine"},
			wantNoStdout: true,
		},
		{
			name:     "ошибка выполнения без строки использования",
			args:     []string{"fail"},
			wantCode: 1,
			extraCommands: []*command{{
				name:    "fail",
				summary: "возвращает ошибку",
				setup: func(*flag.FlagSet) action {
					return func(context.Context, []string) error {
						return errors.New("флаг -holder не подходит к записи типа login")
					}
				},
			}},
			wantStderr:   []string{"флаг -holder не подходит к записи типа login"},
			notInStderr:  []string{"Использование"},
			wantNoStdout: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer
			a := newApp(strings.NewReader(""), &stdout, &stderr, newHarness(t).deps())
			a.commands = append(a.commands, tt.extraCommands...)

			code := a.run(t.Context(), tt.args)

			assert.Equal(t, tt.wantCode, code)
			for _, s := range tt.wantStdout {
				assert.Contains(t, stdout.String(), s)
			}
			for _, s := range tt.wantStderr {
				assert.Contains(t, stderr.String(), s)
			}
			for _, s := range tt.notInStderr {
				assert.NotContains(t, stderr.String(), s)
			}
			if tt.wantNoStdout {
				assert.Empty(t, stdout.String())
			}
			if tt.wantNoStderr {
				assert.Empty(t, stderr.String())
			}
			if tt.sameStdoutAs != nil {
				var want bytes.Buffer
				Run(t.Context(), tt.sameStdoutAs, strings.NewReader(""), &want, &bytes.Buffer{})
				assert.Equal(t, want.String(), stdout.String())
			}
		})
	}
}
