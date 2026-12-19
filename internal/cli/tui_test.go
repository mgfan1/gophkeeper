package cli

import (
	"context"
	"errors"
	"fmt"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mgfan1/gophkeeper/internal/tui"
)

func TestTUINeedsTerminal(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	assert.Equal(t, 1, h.run("", "tui"))
	assert.Contains(t, h.stderr.String(), "команде tui нужен терминал")
	assert.Empty(t, h.dials)
}

func TestTUIRuns(t *testing.T) {
	t.Parallel()

	for name, withSession := range map[string]bool{"с сессией": true, "без сессии": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t)
			if withSession {
				h.openSession("token", testNow)
			}
			h.term = (&fakeTerminal{}).terminal()
			var got tea.Model
			h.runTUI = func(_ context.Context, m tea.Model) error {
				got = m
				return nil
			}

			require.Equal(t, 0, h.run("", "tui"), h.stderr.String())
			require.IsType(t, tui.Model{}, got)
			assert.Contains(t, got.View(), "GophKeeper: вход")
			assert.Equal(t, []string{testServer}, h.dials)
		})
	}

	t.Run("лишний аргумент", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		assert.Equal(t, 2, h.run("", "tui", "list"))
	})
}

func TestTUIHelp(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	require.Equal(t, 0, h.run("", "help", "tui"))
	assert.Contains(t, h.stdout.String(), "Ctrl+C")
	assert.Contains(t, h.stdout.String(), "winpty")
}

func TestTUIProgramErrors(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		err  error
		want string
	}{
		"прерван":       {err: tea.ErrInterrupted, want: "запрос отменён"},
		"остановлен":    {err: fmt.Errorf("%w: context canceled", tea.ErrProgramKilled), want: "запрос отменён"},
		"паника":        {err: fmt.Errorf("%w: boom", tea.ErrProgramPanic), want: "внутренняя ошибка клиента"},
		"другая ошибка": {err: errors.New("could not open a new TTY"), want: "could not open a new TTY"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t)
			h.term = (&fakeTerminal{}).terminal()
			h.runTUI = func(context.Context, tea.Model) error { return tt.err }

			assert.Equal(t, 1, h.run("", "tui"))
			assert.Contains(t, h.stderr.String(), tt.want)
			assert.NotContains(t, h.stderr.String(), "program")
		})
	}
}
