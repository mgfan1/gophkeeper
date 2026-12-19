package account

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCanonical(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		login string
		want  string
	}{
		{name: "другой регистр и пробелы по краям", login: " Alice ", want: "alice"},
		{name: "точка, подчёркивание и дефис", login: "a.b_c-d", want: "a.b_c-d"},
		{name: "три символа", login: "abc", want: "abc"},
		{name: "шестьдесят четыре символа", login: strings.Repeat("a", 64), want: strings.Repeat("a", 64)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := Canonical(tt.login)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestCanonicalRejects(t *testing.T) {
	t.Parallel()

	for _, login := range []string{"al", strings.Repeat("a", 65), "алиса", "a b", "a+b", "", "   "} {
		_, err := Canonical(login)
		require.ErrorIs(t, err, ErrInvalidLogin, login)
	}
}
