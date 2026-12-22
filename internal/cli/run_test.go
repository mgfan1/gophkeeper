package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mgfan1/gophkeeper/internal/crypto"
	"github.com/mgfan1/gophkeeper/internal/session"
)

func saveTestSession(t *testing.T, home, server string) {
	t.Helper()

	keys, err := crypto.DeriveKeys([]byte(testPassword), "alice", crypto.DefaultKDFParams)
	require.NoError(t, err)
	require.NoError(t, session.NewStore(home).Save(session.Session{
		Server: server, Login: "alice", Token: "token", ExpiresAt: time.Now().Add(time.Hour), Verifier: keys.Verifier,
	}))
}

func TestRunWithPipeAndUnavailableServer(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GOPHKEEPER_HOME", home)
	t.Setenv("GOPHKEEPER_SERVER", "127.0.0.1:1")
	t.Setenv("GOPHKEEPER_CA", "")
	t.Setenv("GOPHKEEPER_TIMEOUT", "10s")
	saveTestSession(t, home, "127.0.0.1:1")

	r, w, err := os.Pipe()
	require.NoError(t, err)
	_, err = w.WriteString(testPassword + "\n")
	require.NoError(t, err)
	require.NoError(t, w.Close())
	defer func() { _ = r.Close() }()

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), []string{"-server", "localhost:3200", "list"}, r, &stdout, &stderr)

	assert.Equal(t, 1, code)
	lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
	assert.Equal(t, "Мастер-пароль: ", lines[0])
	assert.True(t, strings.HasPrefix(lines[len(lines)-1], "сервер недоступен"), stderr.String())
	assert.Empty(t, stdout.String())
}

func TestRunTimeoutFromEnv(t *testing.T) {
	t.Setenv("GOPHKEEPER_HOME", t.TempDir())
	t.Setenv("GOPHKEEPER_TIMEOUT", "abc")

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), []string{"list"}, strings.NewReader(""), &stdout, &stderr)

	assert.Equal(t, 2, code)
	assert.Contains(t, stderr.String(), "GOPHKEEPER_TIMEOUT")
}

func TestInterruptHelper(t *testing.T) {
	if os.Getenv("GOPHKEEPER_TEST_INTERRUPT") != "1" {
		t.Skip("запускается подпроцессом из TestSecondInterrupt")
	}
	os.Exit(Run(context.Background(), []string{"list"}, os.Stdin, os.Stdout, os.Stderr))
}

func TestSecondInterrupt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("SIGINT подпроцессу на Windows не отправить")
	}
	home := t.TempDir()
	saveTestSession(t, home, "localhost:3200")

	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestInterruptHelper$")
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "GOPHKEEPER_") }),
		"GOPHKEEPER_TEST_INTERRUPT=1", "GOPHKEEPER_HOME="+home)
	stdin, err := cmd.StdinPipe()
	require.NoError(t, err)
	defer func() { _ = stdin.Close() }()
	stderr, err := cmd.StderrPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	prompt := make([]byte, len("Мастер-пароль: "))
	_, err = io.ReadFull(stderr, prompt)
	require.NoError(t, err)

	require.NoError(t, cmd.Process.Signal(os.Interrupt))
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case err := <-exited:
		require.Failf(t, "первый Ctrl+C завершил процесс", "%v", err)
	case <-time.After(300 * time.Millisecond):
	}

	require.NoError(t, cmd.Process.Signal(os.Interrupt))
	select {
	case err := <-exited:
		var exitErr *exec.ExitError
		require.ErrorAs(t, err, &exitErr)
		assert.Equal(t, -1, exitErr.ExitCode(), "второй Ctrl+C завершает процесс сигналом")
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		require.Fail(t, "второй Ctrl+C не завершил процесс")
	}
}

func TestFlagErrorsInRussian(t *testing.T) {
	t.Parallel()

	tests := []struct {
		args []string
		want string
	}{
		{args: []string{"-bogus", "list"}, want: "неизвестный флаг -bogus"},
		{args: []string{"list", "-type"}, want: "флагу -type нужно значение"},
		{args: []string{"show", "-reveal=maybe", "3f2a9"}, want: `неверное значение "maybe" у флага -reveal`},
		{args: []string{"edit", "3f2a9", "-new-secret=maybe"}, want: `неверное значение "maybe" у флага -new-secret`},
	}
	for _, tt := range tests {
		h := newHarness(t)
		assert.Equal(t, 2, h.run("", tt.args...))
		assert.Contains(t, h.stderr.String(), tt.want)
		assert.NotContains(t, h.stderr.String(), "flag")
	}
}
