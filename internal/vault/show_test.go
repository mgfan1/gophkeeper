package vault

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestShow(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		in        string
		wantLine  string
		wantBlock string
	}{
		{name: "обычный текст", in: "почта 😀", wantLine: "почта 😀", wantBlock: "почта 😀"},
		{name: "переводы строк", in: "a\nb\tc", wantLine: `a\nb\tc`, wantBlock: "a\nb\tc"},
		{name: "ANSI", in: "\x1b[2Jпривет", wantLine: `\x1b[2Jпривет`, wantBlock: `\x1b[2Jпривет`},
		{name: "возврат каретки", in: "abc\rxyz", wantLine: `abc\rxyz`, wantBlock: `abc\rxyz`},
		{name: "C1 CSI", in: "a\u009bb", wantLine: `a\x9bb`, wantBlock: `a\x9bb`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.wantLine, Line(tt.in))
			assert.Equal(t, tt.wantBlock, Block(tt.in))
		})
	}
}
