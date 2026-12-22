package e2e

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mgfan1/gophkeeper/internal/cli"
	"github.com/mgfan1/gophkeeper/internal/pgtest"
)

type device struct {
	t      *testing.T
	home   string
	server string
	ca     string
}

func (d device) run(stdin string, args ...string) (int, string, string) {
	d.t.Helper()

	d.t.Setenv("GOPHKEEPER_HOME", d.home)
	var stdout, stderr bytes.Buffer
	args = append([]string{"-server", d.server, "-ca", d.ca}, args...)
	code := cli.Run(d.t.Context(), args, strings.NewReader(stdin), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func (d device) ok(stdin string, args ...string) string {
	d.t.Helper()

	code, stdout, stderr := d.run(stdin, args...)
	require.Equal(d.t, 0, code, "%v: %s", args, stderr)
	return stdout
}

func TestCLIEndToEnd(t *testing.T) {
	srv := launch(t, pgtest.DSN(t))
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	require.NoError(t, os.WriteFile(caFile, srv.bundle.CACert, 0o600))
	first := device{t: t, home: t.TempDir(), server: srv.addr, ca: caFile}
	second := device{t: t, home: t.TempDir(), server: srv.addr, ca: caFile}
	login := randomLogin(t)
	const password = "correct horse 1"
	in := func(lines ...string) string { return strings.Join(append([]string{password}, lines...), "\n") + "\n" }

	first.ok(password+"\n"+password+"\n", "register", "-login", login)
	code, _, stderr := first.run(in(), "list")
	require.Equal(t, 0, code)
	assert.Contains(t, stderr, "записей нет")

	mail := strings.TrimSpace(first.ok(in("hunter22"), "add", "login", "-name", "почта", "-username", "alice"))
	text := strings.TrimSpace(first.ok(password+"\nсекретная заметка", "add", "text", "-name", "заметка"))
	card := strings.TrimSpace(first.ok(in("4111 1111 1111 1111", "123"), "add", "card", "-name", "зарплатная",
		"-holder", "IVAN PETROV", "-expiry", "12/29"))
	for _, id := range []string{mail, text, card} {
		require.Len(t, id, 36)
	}

	list := first.ok(in(), "list")
	assert.Len(t, strings.Split(strings.TrimSpace(list), "\n"), 4)
	assert.Contains(t, first.ok(in(), "list", "-type", "card"), "зарплатная")

	shown := first.ok(in(), "show", "-reveal", mail[:8])
	assert.Contains(t, shown, "пароль: hunter22")
	assert.Contains(t, first.ok(in(), "show", text), "секретная заметка")
	assert.Contains(t, first.ok(in(), "show", strings.ToUpper(card)), "номер: **** 1111")

	assert.Contains(t, first.ok(in(), "edit", mail, "-note", "рабочая"), "версия 2")
	assert.Contains(t, first.ok(in(), "show", mail), "заметка: рабочая")

	second.ok(password+"\n", "login", "-login", login)
	assert.Contains(t, second.ok(in(), "list"), "почта")
	assert.Contains(t, second.ok(in(), "show", "-reveal", mail), "пароль: hunter22")

	code, _, stderr = second.run(in("новый"), "edit", mail[:8], "-new-secret")
	require.Equal(t, 0, code, stderr)
	code, _, stderr = first.run(in(), "edit", mail, "-name", "старое")
	require.Equal(t, 0, code, stderr)

	assert.Contains(t, first.ok(in(), "delete", text[:8]), "удалена")
	code, _, stderr = first.run(in(), "show", text)
	assert.Equal(t, 1, code)
	assert.Contains(t, stderr, "запись не найдена")

	code, _, stderr = second.run("wrong password\n", "list")
	assert.Equal(t, 1, code)
	assert.Contains(t, stderr, "неверный мастер-пароль")

	first.ok("", "logout")
	code, _, stderr = first.run(in(), "list")
	assert.Equal(t, 1, code)
	assert.Contains(t, stderr, "нет сессии")
}
