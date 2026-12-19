package cli

import (
	"context"
	"flag"

	"github.com/mgfan1/gophkeeper/internal/buildinfo"
)

func (a *app) helpCommand() *command {
	return &command{
		name:    "help",
		args:    "[команда]",
		summary: "справка по командам или по одной команде",
		setup: func(*flag.FlagSet) action {
			return func(_ context.Context, args []string) error {
				switch len(args) {
				case 0:
					a.printUsage()
					return nil
				case 1:
					c := a.find(args[0])
					if c == nil {
						return usageErrorf("неизвестная команда %q", args[0])
					}
					a.printCommandHelp(c)
					return nil
				default:
					return usageErrorf("команда help принимает не больше одного аргумента")
				}
			}
		},
	}
}

func (a *app) versionCommand() *command {
	return &command{
		name:    "version",
		summary: "версия, дата и коммит сборки",
		setup: func(*flag.FlagSet) action {
			return func(_ context.Context, args []string) error {
				if len(args) > 0 {
					return usageErrorf("команда version не принимает аргументов")
				}
				buildinfo.Print(a.stdout, buildinfo.Version, buildinfo.Date, buildinfo.Commit)
				return nil
			}
		},
	}
}
