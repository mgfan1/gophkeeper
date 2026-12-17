package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"unicode/utf8"

	"github.com/mgfan1/gophkeeper/internal/client"
)

const maxText = 60 << 10

var (
	errNoInput      = errors.New("ввод закончился раньше, чем ожидалось")
	errTextTooLarge = errors.New("текст больше 60 КиБ")
)

type terminal struct {
	readPassword func() ([]byte, error)
	saveState    func() (restore func(), err error)
}

type input struct {
	r      *bufio.Reader
	prompt io.Writer
	term   *terminal
}

func newInput(stdin io.Reader, prompt io.Writer, t *terminal) *input {
	return &input{r: bufio.NewReader(stdin), prompt: prompt, term: t}
}

func (in *input) secret(ctx context.Context, prompt string) ([]byte, error) {
	fmt.Fprint(in.prompt, prompt)
	if in.term == nil {
		defer fmt.Fprintln(in.prompt)
		return in.line()
	}
	restore, err := in.term.saveState()
	if err != nil {
		return nil, fmt.Errorf("терминал: %w", err)
	}
	type result struct {
		secret []byte
		err    error
	}
	done := make(chan result, 1)
	go func() {
		secret, err := in.term.readPassword()
		done <- result{secret, err}
	}()
	select {
	case r := <-done:
		fmt.Fprintln(in.prompt)
		return r.secret, r.err
	case <-ctx.Done():
		restore()
		fmt.Fprintln(in.prompt)
		return nil, client.ErrCanceled
	}
}

func (in *input) line() ([]byte, error) {
	b, err := in.r.ReadBytes('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("чтение ввода: %w", err)
	}
	if errors.Is(err, io.EOF) && len(b) == 0 {
		return nil, errNoInput
	}
	b = bytes.TrimSuffix(b, []byte("\n"))
	return bytes.TrimSuffix(b, []byte("\r")), nil
}

func (in *input) rest() ([]byte, error) {
	return readLimited(in.r)
}

func readLimited(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxText+1))
	if err != nil {
		return nil, fmt.Errorf("чтение ввода: %w", err)
	}
	if len(b) > maxText {
		return nil, errTextTooLarge
	}
	return b, nil
}

func readTextFile(path string) ([]byte, error) {
	f, err := os.Open(path) //nolint:gosec // путь к файлу задаёт владелец в командной строке
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return readLimited(f)
}

func checkText(field string, b []byte) error {
	if !utf8.Valid(b) {
		return fmt.Errorf("поле %s не в UTF-8, двоичные данные сохраните командой gophkeeper add file", field)
	}
	return nil
}

func checkSecret(field string, b []byte) error {
	if !utf8.Valid(b) {
		return fmt.Errorf("поле %s не в UTF-8, введите его в терминале", field)
	}
	return nil
}
