package cli

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

type fakeTerminal struct {
	answers  [][]byte
	given    [][]byte
	reads    int
	restored bool
}

func (f *fakeTerminal) terminal() *terminal {
	return &terminal{
		readPassword: func() ([]byte, error) {
			if f.reads == len(f.answers) {
				return nil, io.EOF
			}
			b := bytes.Clone(f.answers[f.reads])
			f.given = append(f.given, b)
			f.reads++
			return b, nil
		},
		saveState: func() (func(), error) { return func() { f.restored = true }, nil },
	}
}

func zeroed(b []byte) bool {
	return len(bytes.Trim(b, "\x00")) == 0
}

func TestSecretAfterCancel(t *testing.T) {
	t.Parallel()

	fake := &fakeTerminal{answers: [][]byte{[]byte(testPassword)}}
	in := newInput(strings.NewReader(""), io.Discard, fake.terminal())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := in.secret(ctx, "Пароль записи: ")

	require.ErrorIs(t, err, client.ErrCanceled)
	assert.Zero(t, fake.reads, "чтение без эха не начинается после отмены")
}

func TestSecretEOFInTerminal(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.loggedIn()
	h.term = (&fakeTerminal{}).terminal()

	assert.Equal(t, 1, h.run("", "list"))
	assert.Contains(t, h.stderr.String(), "ввод закончился раньше, чем ожидалось")
}

func TestLineTooLong(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.loggedIn()

	assert.Equal(t, 1, h.run(strings.Repeat("x", 5000)+"\n", "list"))
	assert.Contains(t, h.stderr.String(), "строка ввода длиннее 4 КиБ")
}

type keepingReader struct {
	r    io.Reader
	bufs [][]byte
}

func (k *keepingReader) Read(p []byte) (int, error) {
	k.bufs = append(k.bufs, p)
	return k.r.Read(p)
}

func TestPasswordCleared(t *testing.T) {
	t.Parallel()

	t.Run("буфер ввода из конвейера", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		h.client.EXPECT().ListRecords(mock.Anything, mock.Anything, vault.Type("")).Return(itemsOf(nil, nil))
		stdin := &keepingReader{r: strings.NewReader(testPassword + "\n")}

		code := newApp(stdin, &h.stdout, &h.stderr, h.deps()).run(t.Context(), []string{"list"})

		require.Equal(t, 0, code, h.stderr.String())
		for _, buf := range stdin.bufs {
			assert.NotContains(t, string(buf), testPassword)
		}
	})

	t.Run("мастер-пароль из терминала", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		h.client.EXPECT().ListRecords(mock.Anything, mock.Anything, vault.Type("")).Return(itemsOf(nil, nil))
		fake := &fakeTerminal{answers: [][]byte{[]byte(testPassword)}}
		h.term = fake.terminal()

		require.Equal(t, 0, h.run("", "list"), h.stderr.String())
		require.Len(t, fake.given, 1)
		assert.True(t, zeroed(fake.given[0]))
	})

	t.Run("пароль и повтор при регистрации", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.client.EXPECT().Register(mock.Anything, "alice", mock.Anything).Return(testGrant, nil)
		fake := &fakeTerminal{answers: [][]byte{[]byte(testPassword), []byte(testPassword)}}
		h.term = fake.terminal()

		require.Equal(t, 0, h.run("", "register", "-login", "alice"), h.stderr.String())
		require.Len(t, fake.given, 2)
		assert.True(t, zeroed(fake.given[0]), "пароль")
		assert.True(t, zeroed(fake.given[1]), "повтор пароля")
	})
}

func TestTextFromTerminalCanceled(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.loggedIn()
	h.term = (&fakeTerminal{answers: [][]byte{[]byte(testPassword)}}).terminal()
	stdin, writer := io.Pipe()
	t.Cleanup(func() { _ = writer.Close() })
	ctx, cancel := context.WithCancel(t.Context())
	prompted := make(chan struct{})
	stderr := &signalWriter{w: &h.stderr, want: "Текст записи", seen: prompted}
	go func() {
		<-prompted
		cancel()
	}()

	code := newApp(stdin, &h.stdout, stderr, h.deps()).run(ctx, []string{"add", "text", "-name", "x"})

	assert.Equal(t, 1, code)
	assert.Contains(t, h.stderr.String(), "Текст записи, конец ввода Ctrl+D, в Windows Ctrl+Z и Enter:")
	assert.Contains(t, h.stderr.String(), "запрос отменён")
}

type signalWriter struct {
	w    io.Writer
	want string
	seen chan struct{}
	done bool
}

func (s *signalWriter) Write(p []byte) (int, error) {
	n, err := s.w.Write(p)
	if !s.done && strings.Contains(string(p), s.want) {
		s.done = true
		close(s.seen)
	}
	return n, err
}
