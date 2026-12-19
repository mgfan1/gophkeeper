package config

import (
	"bytes"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"strconv"
	"time"

	"github.com/mgfan1/gophkeeper/internal/flagtext"
)

const (
	minSecretLen       = 32
	minFileSize        = 1 << 10
	maxFileSize        = 1 << 30
	minShutdownTimeout = time.Second
	maxShutdownTimeout = 5 * time.Minute
)

var logLevels = map[string]slog.Level{
	"debug": slog.LevelDebug,
	"info":  slog.LevelInfo,
	"warn":  slog.LevelWarn,
	"error": slog.LevelError,
}

// Config - проверенная конфигурация сервера.
type Config struct {
	// Address - адрес слушателя вида host:port.
	Address string
	// DatabaseURI - строка подключения к PostgreSQL.
	DatabaseURI string
	// JWTSecret - секрет подписи токенов, не короче 32 байт.
	JWTSecret []byte
	// Certificate - сертификат и ключ TLS сервера.
	Certificate tls.Certificate
	// MaxFileSize - предел размера шифротекста файла в байтах.
	MaxFileSize int64
	// ShutdownTimeout - срок ожидания обработчиков при остановке.
	ShutdownTimeout time.Duration
	// LogLevel - уровень логов.
	LogLevel slog.Level
}

type value struct {
	text   string
	source string
}

func newFlagSet() *flag.FlagSet {
	flags := flag.NewFlagSet("server", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.String("a", ":3200", "адрес сервера host:port, переменная ADDRESS")
	flags.String("d", "", "строка подключения к PostgreSQL, переменная DATABASE_URI")
	flags.String("jwt-secret-file", "", "файл с секретом JWT, вместо него переменная JWT_SECRET")
	flags.String("tls-cert", "", "файл сертификата TLS, переменная TLS_CERT")
	flags.String("tls-key", "", "файл ключа TLS, переменная TLS_KEY")
	flags.String("max-file-size", "67108864", "предел размера файла в байтах, переменная MAX_FILE_SIZE")
	flags.String("shutdown-timeout", "10s", "срок ожидания обработчиков при остановке, переменная SHUTDOWN_TIMEOUT")
	flags.String("log-level", "info", "уровень логов debug, info, warn или error, переменная LOG_LEVEL")
	return flags
}

// Usage печатает в w флаги сервера и переменные окружения, которые их перекрывают.
func Usage(w io.Writer) {
	flags := newFlagSet()
	flags.SetOutput(w)
	fmt.Fprintln(w, "Использование: server [флаги]")
	flags.PrintDefaults()
}

// Parse разбирает флаги args и окружение getenv, возвращает все ошибки сразу, а флаг -h даёт flag.ErrHelp.
func Parse(args []string, getenv func(string) string) (Config, error) {
	flags := newFlagSet()
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return Config{}, err
		}
		return Config{}, errors.New(flagtext.Message(err))
	}
	flagValue := func(name string) *string {
		v := flags.Lookup(name).Value.String()
		return &v
	}
	address, dsn, secretFile := flagValue("a"), flagValue("d"), flagValue("jwt-secret-file")
	certFile, keyFile, fileSize := flagValue("tls-cert"), flagValue("tls-key"), flagValue("max-file-size")
	shutdown, logLevel := flagValue("shutdown-timeout"), flagValue("log-level")
	if flags.NArg() > 0 {
		return Config{}, fmt.Errorf("лишние аргументы командной строки: %d, значения не выводятся, чтобы в лог не попал секрет",
			flags.NArg())
	}

	pick := func(flagName string, flagValue *string, env string) value {
		if v := getenv(env); v != "" {
			return value{text: v, source: env}
		}
		return value{text: *flagValue, source: "-" + flagName}
	}

	var cfg Config
	var errs []error
	collect := func(err error) {
		if err != nil {
			errs = append(errs, err)
		}
	}

	addr := pick("a", address, "ADDRESS")
	cfg.Address = addr.text
	collect(checkAddress(addr))

	cfg.DatabaseURI = pick("d", dsn, "DATABASE_URI").text
	if cfg.DatabaseURI == "" {
		collect(errors.New("DATABASE_URI или -d: строка подключения не задана"))
	}

	var err error
	cfg.JWTSecret, err = readSecret(getenv("JWT_SECRET"), *secretFile)
	collect(err)

	cfg.Certificate, err = loadCertificate(pick("tls-cert", certFile, "TLS_CERT"), pick("tls-key", keyFile, "TLS_KEY"))
	collect(err)

	cfg.MaxFileSize, err = parseFileSize(pick("max-file-size", fileSize, "MAX_FILE_SIZE"))
	collect(err)

	cfg.ShutdownTimeout, err = parseShutdownTimeout(pick("shutdown-timeout", shutdown, "SHUTDOWN_TIMEOUT"))
	collect(err)

	level := pick("log-level", logLevel, "LOG_LEVEL")
	var ok bool
	if cfg.LogLevel, ok = logLevels[level.text]; !ok {
		collect(fmt.Errorf("%s: уровень логов один из debug, info, warn, error", level.source))
	}

	if len(errs) > 0 {
		return Config{}, errors.Join(errs...)
	}
	return cfg, nil
}

func checkAddress(v value) error {
	_, port, err := net.SplitHostPort(v.text)
	if err != nil {
		return fmt.Errorf("%s: адрес должен иметь вид host:port", v.source)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 0 || n > 65535 {
		return fmt.Errorf("%s: порт должен быть от 0 до 65535", v.source)
	}
	return nil
}

func readSecret(envSecret, file string) ([]byte, error) {
	var secret []byte
	var source string
	switch {
	case envSecret != "" && file != "":
		return nil, errors.New("JWT_SECRET и -jwt-secret-file: секрет задаётся одним источником")
	case envSecret != "":
		secret = []byte(envSecret)
		source = "JWT_SECRET"
	case file != "":
		data, err := readFile("-jwt-secret-file", file)
		if err != nil {
			return nil, err
		}
		secret = bytes.TrimRight(data, "\r\n")
		source = "-jwt-secret-file"
	default:
		return nil, errors.New("JWT_SECRET или -jwt-secret-file: секрет не задан")
	}
	if len(secret) < minSecretLen {
		return nil, fmt.Errorf("%s: секрет короче %d байт", source, minSecretLen)
	}
	return secret, nil
}

func loadCertificate(cert, key value) (tls.Certificate, error) {
	var errs []error
	if cert.text == "" {
		errs = append(errs, fmt.Errorf("%s: файл сертификата не задан", cert.source))
	}
	if key.text == "" {
		errs = append(errs, fmt.Errorf("%s: файл ключа не задан", key.source))
	}
	if len(errs) > 0 {
		return tls.Certificate{}, errors.Join(errs...)
	}

	certPEM, certErr := readFile(cert.source, cert.text)
	keyPEM, keyErr := readFile(key.source, key.text)
	if err := errors.Join(certErr, keyErr); err != nil {
		return tls.Certificate{}, err
	}
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("%s и %s: %w", cert.source, key.source, err)
	}
	return pair, nil
}

func readFile(source, path string) ([]byte, error) {
	data, err := os.ReadFile(path) //nolint:gosec // путь к файлу задаёт оператор сервера
	if err != nil {
		if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
			err = pathErr.Err
		}
		return nil, fmt.Errorf("%s: %w", source, err)
	}
	return data, nil
}

func parseFileSize(v value) (int64, error) {
	n, err := strconv.ParseInt(v.text, 10, 64)
	if err != nil || n < minFileSize || n > maxFileSize {
		return 0, fmt.Errorf("%s: размер должен быть целым числом от %d до %d", v.source, minFileSize, maxFileSize)
	}
	return n, nil
}

func parseShutdownTimeout(v value) (time.Duration, error) {
	d, err := time.ParseDuration(v.text)
	if err != nil || d < minShutdownTimeout || d > maxShutdownTimeout {
		return 0, fmt.Errorf("%s: срок должен быть от %s до %s", v.source, minShutdownTimeout, maxShutdownTimeout)
	}
	return d, nil
}
