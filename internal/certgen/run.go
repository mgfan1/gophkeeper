package certgen

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/mgfan1/gophkeeper/internal/flagtext"
)

var defaultHosts = []string{"localhost", "127.0.0.1", "::1"}

// Run выпускает сертификаты в каталог -out и возвращает код выхода: 0, 1 при ошибке, 2 при неверных флагах.
func Run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("certgen", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Использование: certgen [флаги]")
		fs.SetOutput(stderr)
		fs.PrintDefaults()
		fs.SetOutput(io.Discard)
	}
	out := fs.String("out", "certs", "каталог для ca.pem, server.pem и server-key.pem")
	hosts := fs.String("hosts", "", "дополнительные имена и IP-адреса сервера через запятую")
	days := fs.Int("days", int(DefaultValidity/(24*time.Hour)), "срок действия сертификатов в днях")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "certgen: %s\n", flagtext.Message(err))
		fs.Usage()
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "certgen: лишние аргументы: %s\n", strings.Join(fs.Args(), " "))
		fs.Usage()
		return 2
	}
	if *days < 1 || *days > 3650 {
		fmt.Fprintln(stderr, "certgen: -days должен быть от 1 до 3650")
		return 2
	}

	names := append([]string(nil), defaultHosts...)
	for host := range strings.SplitSeq(*hosts, ",") {
		if host = strings.TrimSpace(host); host != "" {
			names = append(names, host)
		}
	}
	bundle, err := IssueValid(names, time.Duration(*days)*24*time.Hour)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err := bundle.WriteFiles(*out); err != nil {
		fmt.Fprintf(stderr, "certgen: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "certgen: сертификаты для %s записаны в %s\n", strings.Join(names, ", "), *out)
	return 0
}
