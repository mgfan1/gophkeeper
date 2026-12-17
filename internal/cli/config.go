package cli

import (
	"flag"
	"net"
	"time"
)

const (
	envServer  = "GOPHKEEPER_SERVER"
	envCA      = "GOPHKEEPER_CA"
	envTimeout = "GOPHKEEPER_TIMEOUT"
	envHome    = "GOPHKEEPER_HOME"
)

type globalFlags struct {
	server  string
	ca      string
	timeout string
}

type settings struct {
	server  string
	ca      string
	timeout time.Duration
}

func (g *globalFlags) define(fs *flag.FlagSet) {
	fs.StringVar(&g.server, "server", "localhost:3200", "адрес сервера host:port, переменная "+envServer)
	fs.StringVar(&g.ca, "ca", "", "файл корневого сертификата, без него системные корни, переменная "+envCA)
	fs.StringVar(&g.timeout, "timeout", "30s", "срок одного вызова сервера, переменная "+envTimeout)
}

func (a *app) getenv(name string) string {
	value, _ := a.deps.lookupEnv(name)
	return value
}

func (a *app) settings() (settings, error) {
	pick := func(flagName, flagValue, env string) (string, string) {
		if v := a.getenv(env); v != "" {
			return v, env
		}
		return flagValue, "-" + flagName
	}

	server, serverSource := pick("server", a.global.server, envServer)
	if host, port, err := net.SplitHostPort(server); err != nil || host == "" || port == "" {
		return settings{}, usageErrorf("%s: адрес сервера %q не в форме host:port", serverSource, server)
	}
	ca, _ := pick("ca", a.global.ca, envCA)
	rawTimeout, timeoutSource := pick("timeout", a.global.timeout, envTimeout)
	timeout, err := time.ParseDuration(rawTimeout)
	if err != nil || timeout <= 0 {
		return settings{}, usageErrorf("%s: срок %q должен быть положительной длительностью, например 30s",
			timeoutSource, rawTimeout)
	}
	return settings{server: server, ca: ca, timeout: timeout}, nil
}
