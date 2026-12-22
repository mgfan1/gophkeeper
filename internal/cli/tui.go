package cli

import (
	"context"
	"errors"
	"flag"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/crypto"
	"github.com/mgfan1/gophkeeper/internal/session"
	"github.com/mgfan1/gophkeeper/internal/tui"
)

var errNoTerminal = errors.New("команде tui нужен терминал: запустите её в консоли или через winpty gophkeeper tui")

func programError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, tea.ErrProgramPanic):
		return errors.New("внутренняя ошибка клиента")
	case errors.Is(err, tea.ErrInterrupted), errors.Is(err, tea.ErrProgramKilled):
		return client.ErrCanceled
	default:
		return err
	}
}

func (a *app) tuiCommand() *command {
	return &command{
		name:    "tui",
		summary: "полноэкранный интерфейс, мастер-пароль спрашивается один раз",
		help: "Клавиши подсказаны внизу каждого экрана. Выход: q вне поля ввода или Ctrl+C на любом экране.\n" +
			"Файлы добавляют и скачивают команды add file, edit -path и download.\n" +
			"Команде нужен терминал: в mintty из Git Bash запускайте её через winpty.",
		setup: func(*flag.FlagSet) action {
			return func(ctx context.Context, args []string) error {
				if len(args) > 0 {
					return usageErrorf("лишний аргумент %q", args[0])
				}
				if a.deps.term == nil {
					return errNoTerminal
				}
				cfg, err := a.settings()
				if err != nil {
					return err
				}
				store, err := a.store()
				if err != nil {
					return err
				}
				var sess *session.Session
				if saved, err := store.Load(); err == nil {
					sess = &saved
				} else if !errors.Is(err, session.ErrNoSession) {
					return err
				}
				c, err := a.deps.newClient(cfg.server, cfg.ca, cfg.timeout)
				if err != nil {
					return err
				}
				defer func() { _ = c.Close() }()

				model := tui.New(tui.Deps{
					Ctx: ctx, Client: c, Store: store, Server: cfg.server, Now: a.deps.now, Loc: a.deps.loc,
					Derive: func(password []byte, login string) (crypto.Keys, error) {
						return a.deriveKeys(password, login)
					},
				}, sess)
				return programError(a.deps.runTUI(ctx, model))
			}
		},
	}
}
