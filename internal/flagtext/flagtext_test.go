package flagtext

import (
	"errors"
	"flag"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMessage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "неизвестный флаг", args: []string{"-bogus"}, want: "неизвестный флаг -bogus"},
		{name: "нет значения", args: []string{"-days"}, want: "флагу -days нужно значение"},
		{name: "неверное число", args: []string{"-days", "abc"}, want: `неверное значение "abc" у флага -days`},
		{name: "неверный bool", args: []string{"-v=maybe"}, want: `неверное значение "maybe" у флага -v`},
		{name: "неверная запись", args: []string{"---x"}, want: "неверная запись флага ---x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fs := flag.NewFlagSet("t", flag.ContinueOnError)
			fs.SetOutput(io.Discard)
			fs.Int("days", 1, "")
			fs.Bool("v", false, "")
			err := fs.Parse(tt.args)
			assert.Equal(t, tt.want, Message(err))
		})
	}
	assert.Equal(t, "что-то другое", Message(errors.New("что-то другое")))
}
