package config

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mgfan1/gophkeeper/internal/certgen"
)

const (
	leakMarker = "s3cret-pass"
	testSecret = "0123456789abcdef0123456789abcdef0123456789abcdef"
)

var testDSN = "postgres://gophkeeper:" + leakMarker + "@db:5432/gophkeeper"

type fixture struct {
	dir        string
	certFile   string
	keyFile    string
	secretFile string
}

func newFixture(t *testing.T) fixture {
	t.Helper()

	bundle, err := certgen.Issue([]string{"localhost"})
	require.NoError(t, err)

	dir := t.TempDir()
	f := fixture{
		dir:        dir,
		certFile:   filepath.Join(dir, "server.crt"),
		keyFile:    filepath.Join(dir, "server.key"),
		secretFile: filepath.Join(dir, "jwt-secret"),
	}
	require.NoError(t, os.WriteFile(f.certFile, bundle.ServerCert, 0o600))
	require.NoError(t, os.WriteFile(f.keyFile, bundle.ServerKey, 0o600))
	require.NoError(t, os.WriteFile(f.secretFile, []byte(testSecret+"\n"), 0o600))
	return f
}

func (f fixture) env(overrides map[string]string) func(string) string {
	env := map[string]string{
		"DATABASE_URI": testDSN,
		"JWT_SECRET":   testSecret,
		"TLS_CERT":     f.certFile,
		"TLS_KEY":      f.keyFile,
	}
	for k, v := range overrides {
		env[k] = v
	}
	return func(key string) string { return env[key] }
}

func TestParseDefaults(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	cfg, err := Parse(nil, f.env(nil))

	require.NoError(t, err)
	assert.Equal(t, ":3200", cfg.Address)
	assert.Equal(t, testDSN, cfg.DatabaseURI)
	assert.Equal(t, []byte(testSecret), cfg.JWTSecret)
	assert.NotEmpty(t, cfg.Certificate.Certificate)
	assert.Equal(t, int64(67108864), cfg.MaxFileSize)
	assert.Equal(t, 10*time.Second, cfg.ShutdownTimeout)
	assert.Equal(t, slog.LevelInfo, cfg.LogLevel)
}

func TestParseSources(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	tests := []struct {
		name  string
		args  []string
		env   map[string]string
		check func(t *testing.T, cfg Config)
	}{
		{
			name: "окружение важнее флага",
			args: []string{"-a", ":4000", "-log-level", "debug"},
			env:  map[string]string{"ADDRESS": "127.0.0.1:5000", "LOG_LEVEL": "warn"},
			check: func(t *testing.T, cfg Config) {
				t.Helper()
				assert.Equal(t, "127.0.0.1:5000", cfg.Address)
				assert.Equal(t, slog.LevelWarn, cfg.LogLevel)
			},
		},
		{
			name: "пустая переменная не считается заданной",
			args: []string{"-a", ":4000", "-jwt-secret-file", f.secretFile},
			env:  map[string]string{"ADDRESS": "", "JWT_SECRET": ""},
			check: func(t *testing.T, cfg Config) {
				t.Helper()
				assert.Equal(t, ":4000", cfg.Address)
				assert.Equal(t, []byte(testSecret), cfg.JWTSecret)
			},
		},
		{
			name: "флаги без окружения",
			args: []string{"-d", "postgres://localhost/flag", "-max-file-size", "1024", "-shutdown-timeout", "1s"},
			env:  map[string]string{"DATABASE_URI": ""},
			check: func(t *testing.T, cfg Config) {
				t.Helper()
				assert.Equal(t, "postgres://localhost/flag", cfg.DatabaseURI)
				assert.Equal(t, int64(1024), cfg.MaxFileSize)
				assert.Equal(t, time.Second, cfg.ShutdownTimeout)
			},
		},
		{
			name: "верхние границы",
			env:  map[string]string{"MAX_FILE_SIZE": "1073741824", "SHUTDOWN_TIMEOUT": "5m", "ADDRESS": "[::1]:0"},
			check: func(t *testing.T, cfg Config) {
				t.Helper()
				assert.Equal(t, int64(1073741824), cfg.MaxFileSize)
				assert.Equal(t, 5*time.Minute, cfg.ShutdownTimeout)
				assert.Equal(t, "[::1]:0", cfg.Address)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg, err := Parse(tt.args, f.env(tt.env))
			require.NoError(t, err)
			tt.check(t, cfg)
		})
	}
}

func TestParseErrors(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	missing := filepath.Join(f.dir, "missing.key")
	tests := []struct {
		name string
		args []string
		env  map[string]string
		want []string
	}{
		{
			name: "несколько ошибок сразу",
			env:  map[string]string{"DATABASE_URI": "", "SHUTDOWN_TIMEOUT": "0s", "MAX_FILE_SIZE": "100"},
			want: []string{"DATABASE_URI", "SHUTDOWN_TIMEOUT", "MAX_FILE_SIZE"},
		},
		{
			name: "два источника секрета",
			args: []string{"-jwt-secret-file", f.secretFile},
			want: []string{"JWT_SECRET и -jwt-secret-file"},
		},
		{
			name: "короткий секрет",
			env:  map[string]string{"JWT_SECRET": strings.Repeat("x", 31)},
			want: []string{"JWT_SECRET: секрет короче 32 байт"},
		},
		{
			name: "нет секрета",
			env:  map[string]string{"JWT_SECRET": ""},
			want: []string{"секрет не задан"},
		},
		{
			name: "секрет флагом",
			args: []string{"-jwt-secret", "abc"},
			want: []string{"flag provided but not defined: -jwt-secret"},
		},
		{name: "размер на байт меньше нижней границы", env: map[string]string{"MAX_FILE_SIZE": "1023"}, want: []string{"MAX_FILE_SIZE"}},
		{name: "размер на байт больше верхней границы", env: map[string]string{"MAX_FILE_SIZE": "1073741825"}, want: []string{"MAX_FILE_SIZE"}},
		{name: "размер не число", args: []string{"-max-file-size", "много"}, want: []string{"-max-file-size"}},
		{name: "срок меньше секунды", env: map[string]string{"SHUTDOWN_TIMEOUT": "999ms"}, want: []string{"SHUTDOWN_TIMEOUT"}},
		{name: "срок больше пяти минут", env: map[string]string{"SHUTDOWN_TIMEOUT": "5m1s"}, want: []string{"SHUTDOWN_TIMEOUT"}},
		{name: "адрес без порта", env: map[string]string{"ADDRESS": "localhost"}, want: []string{"ADDRESS"}},
		{name: "порт вне диапазона", args: []string{"-a", ":70000"}, want: []string{"-a"}},
		{name: "неизвестный уровень логов", env: map[string]string{"LOG_LEVEL": "trace"}, want: []string{"LOG_LEVEL"}},
		{name: "нет файла ключа", env: map[string]string{"TLS_KEY": missing}, want: []string{"TLS_KEY"}},
		{name: "не заданы файлы TLS", env: map[string]string{"TLS_CERT": "", "TLS_KEY": ""}, want: []string{"-tls-cert", "-tls-key"}},
		{name: "ключ вместо сертификата", env: map[string]string{"TLS_CERT": f.keyFile}, want: []string{"TLS_CERT и TLS_KEY"}},
		{name: "лишний аргумент", args: []string{"extra"}, want: []string{"лишние аргументы"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := Parse(tt.args, f.env(tt.env))
			require.Error(t, err)
			for _, want := range tt.want {
				assert.Contains(t, err.Error(), want)
			}
			for _, secret := range []string{testSecret, leakMarker, f.dir, missing} {
				assert.NotContains(t, err.Error(), secret)
			}
		})
	}
}

func TestParseCollectsEveryError(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	_, err := Parse(nil, f.env(map[string]string{"DATABASE_URI": "", "SHUTDOWN_TIMEOUT": "0s", "MAX_FILE_SIZE": "100"}))

	var joined interface{ Unwrap() []error }
	require.ErrorAs(t, err, &joined)
	assert.Len(t, joined.Unwrap(), 3)
}
