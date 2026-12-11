package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
)

const programName = "gophkeeper"

// Run выполняет команду клиента из args и возвращает код выхода процесса.
func Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return newApp(stdin, stdout, stderr).run(ctx, args)
}

type app struct {
	commands []*command
	stdin    io.Reader
	stdout   io.Writer
	stderr   io.Writer
}

type command struct {
	name    string
	args    string
	summary string
	setup   func(fs *flag.FlagSet) action
}

type action func(ctx context.Context, args []string) error

type usageError struct {
	msg string
}

func (e *usageError) Error() string {
	return e.msg
}

func usageErrorf(format string, a ...any) error {
	return &usageError{msg: fmt.Sprintf(format, a...)}
}

func newApp(stdin io.Reader, stdout, stderr io.Writer) *app {
	a := &app{stdin: stdin, stdout: stdout, stderr: stderr}
	a.commands = []*command{a.helpCommand(), a.versionCommand()}
	return a
}

func (a *app) run(ctx context.Context, args []string) (code int) {
	defer func() {
		if recover() != nil {
			fmt.Fprintln(a.stderr, "внутренняя ошибка клиента")
			code = 1
		}
	}()

	global := flag.NewFlagSet(programName, flag.ContinueOnError)
	global.SetOutput(io.Discard)
	if err := global.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			a.printUsage()
			return 0
		}
		return a.usageFailed(err, a.usageLine())
	}

	rest := global.Args()
	if len(rest) == 0 {
		a.printUsage()
		return 0
	}

	cmd := a.find(rest[0])
	if cmd == nil {
		return a.usageFailed(fmt.Errorf("неизвестная команда %q", rest[0]), a.usageLine())
	}

	fs, act := cmd.flagSet()
	if err := fs.Parse(rest[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			a.printCommandHelp(cmd)
			return 0
		}
		return a.usageFailed(err, cmd.usageLine())
	}

	err := act(ctx, fs.Args())
	var usageErr *usageError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &usageErr):
		return a.usageFailed(err, cmd.usageLine())
	default:
		fmt.Fprintln(a.stderr, err)
		return 1
	}
}

func (a *app) find(name string) *command {
	for _, c := range a.commands {
		if c.name == name {
			return c
		}
	}
	return nil
}

func (a *app) usageFailed(err error, usage string) int {
	fmt.Fprintln(a.stderr, err)
	fmt.Fprintln(a.stderr, usage)
	return 2
}

func (a *app) usageLine() string {
	return "Использование: " + programName + " <команда> [аргументы]"
}

func (a *app) printUsage() {
	fmt.Fprintln(a.stdout, a.usageLine())
	fmt.Fprintln(a.stdout)
	fmt.Fprintln(a.stdout, "Команды:")
	for _, c := range a.commands {
		fmt.Fprintf(a.stdout, "  %-10s %s\n", c.name, c.summary)
	}
	fmt.Fprintln(a.stdout)
	fmt.Fprintf(a.stdout, "Справка по команде: %s help <команда>\n", programName)
}

func (a *app) printCommandHelp(c *command) {
	fs, _ := c.flagSet()
	fmt.Fprintln(a.stdout, c.usageLine())
	fmt.Fprintln(a.stdout)
	fmt.Fprintln(a.stdout, c.summary)
	if hasFlags(fs) {
		fmt.Fprintln(a.stdout)
		fmt.Fprintln(a.stdout, "Флаги:")
		fs.SetOutput(a.stdout)
		fs.PrintDefaults()
	}
}

func (c *command) flagSet() (*flag.FlagSet, action) {
	fs := flag.NewFlagSet(c.name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	act := c.setup(fs)
	return fs, act
}

func (c *command) usageLine() string {
	line := "Использование: " + programName + " " + c.name
	fs, _ := c.flagSet()
	if hasFlags(fs) {
		line += " [флаги]"
	}
	if c.args != "" {
		line += " " + c.args
	}
	return line
}

func hasFlags(fs *flag.FlagSet) bool {
	found := false
	fs.VisitAll(func(*flag.Flag) { found = true })
	return found
}
