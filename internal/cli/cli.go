package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"regexp"
	"time"
	"unicode/utf8"

	"golang.org/x/term"

	"github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/crypto"
)

const programName = "gophkeeper"

// Run выполняет команду клиента из args и возвращает код выхода процесса.
func Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	context.AfterFunc(ctx, stop)

	d := deps{
		newClient: func(addr, caFile string, timeout time.Duration) (Client, error) {
			return client.New(addr, caFile, timeout)
		},
		lookupEnv: os.LookupEnv,
		now:       time.Now,
		loc:       time.Local,
		kdf:       crypto.DefaultKDFParams,
	}
	if f, ok := stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		fd := int(f.Fd())
		d.term = &terminal{
			readPassword: func() ([]byte, error) { return term.ReadPassword(fd) },
			saveState: func() (func(), error) {
				state, err := term.GetState(fd)
				if err != nil {
					return nil, err
				}
				return func() { _ = term.Restore(fd, state) }, nil
			},
		}
	}
	return newApp(stdin, stdout, stderr, d).run(ctx, args)
}

type deps struct {
	newClient func(addr, caFile string, timeout time.Duration) (Client, error)
	lookupEnv func(string) (string, bool)
	now       func() time.Time
	loc       *time.Location
	kdf       crypto.KDFParams
	term      *terminal
}

type app struct {
	commands []*command
	deps     deps
	in       *input
	stdout   io.Writer
	stderr   io.Writer
	global   globalFlags
}

type command struct {
	name    string
	args    string
	summary string
	help    string
	rawArgs bool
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

func newApp(stdin io.Reader, stdout, stderr io.Writer, d deps) *app {
	a := &app{deps: d, stdout: stdout, stderr: stderr, in: newInput(stdin, stderr, d.term)}
	a.commands = []*command{
		a.registerCommand(), a.loginCommand(), a.logoutCommand(),
		a.addCommand(), a.listCommand(), a.showCommand(), a.editCommand(), a.deleteCommand(), a.downloadCommand(),
		a.otpCommand(),
		a.helpCommand(), a.versionCommand(),
	}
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
	a.global.define(global)
	if err := global.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			a.printUsage()
			return 0
		}
		return a.usageFailed(err, a.usageLine())
	}
	if err := checkFlagsUTF8(global); err != nil {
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
	cmdArgs := rest[1:]
	if !cmd.rawArgs {
		var err error
		if cmdArgs, err = parseInterspersed(fs, cmdArgs); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				a.printCommandHelp(cmd)
				return 0
			}
			return a.usageFailed(err, cmd.usageLine())
		}
	}

	err := act(ctx, cmdArgs)
	_, usage := errors.AsType[*usageError](err)
	switch {
	case err == nil:
		return 0
	case errors.Is(err, flag.ErrHelp):
		return 0
	case usage:
		return a.usageFailed(err, cmd.usageLine())
	default:
		fmt.Fprintln(a.stderr, err)
		return 1
	}
}

func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			break
		}
		positional = append(positional, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if err := checkFlagsUTF8(fs); err != nil {
		return nil, err
	}
	return positional, nil
}

func checkFlagsUTF8(fs *flag.FlagSet) error {
	var bad string
	fs.Visit(func(f *flag.Flag) {
		if bad == "" && !utf8.ValidString(f.Value.String()) {
			bad = f.Name
		}
	})
	if bad != "" {
		return usageErrorf("флаг -%s не в UTF-8", bad)
	}
	return nil
}

func (a *app) find(name string) *command {
	for _, c := range a.commands {
		if c.name == name {
			return c
		}
	}
	return nil
}

var flagErrors = []struct {
	re     *regexp.Regexp
	format string
}{
	{regexp.MustCompile(`^flag provided but not defined: (-\S+)$`), "неизвестный флаг %[1]s"},
	{regexp.MustCompile(`^flag needs an argument: (-\S+)$`), "флагу %[1]s нужно значение"},
	{regexp.MustCompile(`^invalid (?:boolean )?value (".*") for (?:flag )?(-\S+): `), "неверное значение %[1]s у флага %[2]s"},
	{regexp.MustCompile(`^bad flag syntax: (.*)$`), "неверная запись флага %[1]s"},
}

func flagMessage(err error) string {
	msg := err.Error()
	for _, e := range flagErrors {
		if m := e.re.FindStringSubmatch(msg); m != nil {
			args := make([]any, 0, len(m)-1)
			for _, g := range m[1:] {
				args = append(args, g)
			}
			return fmt.Sprintf(e.format, args...)
		}
	}
	return msg
}

func (a *app) usageFailed(err error, usage string) int {
	fmt.Fprintln(a.stderr, flagMessage(err))
	fmt.Fprintln(a.stderr, usage)
	return 2
}

func (a *app) usageLine() string {
	return "Использование: " + programName + " [-server host:port] [-ca файл] [-timeout срок] <команда> [аргументы]"
}

func (a *app) printUsage() {
	fmt.Fprintln(a.stdout, a.usageLine())
	fmt.Fprintln(a.stdout)
	fmt.Fprintln(a.stdout, "Команды:")
	for _, c := range a.commands {
		fmt.Fprintf(a.stdout, "  %-10s %s\n", c.name, c.summary)
	}
	fmt.Fprintln(a.stdout)
	fmt.Fprintln(a.stdout, "Общие флаги, непустая переменная окружения важнее флага:")
	fs := flag.NewFlagSet(programName, flag.ContinueOnError)
	var g globalFlags
	g.define(fs)
	fs.SetOutput(a.stdout)
	fs.PrintDefaults()
	fmt.Fprintln(a.stdout)
	fmt.Fprintf(a.stdout, "Справка по команде: %s help <команда>\n", programName)
}

func (a *app) printCommandHelp(c *command) {
	fs, _ := c.flagSet()
	fmt.Fprintln(a.stdout, c.usageLine())
	fmt.Fprintln(a.stdout)
	fmt.Fprintln(a.stdout, c.summary)
	if c.help != "" {
		fmt.Fprintln(a.stdout)
		fmt.Fprintln(a.stdout, c.help)
	}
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
