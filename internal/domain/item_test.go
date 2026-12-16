package domain

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestItemTypeValid(t *testing.T) {
	t.Parallel()

	tests := map[ItemType]bool{
		-1:        false,
		0:         false,
		ItemLogin: true,
		ItemText:  true,
		ItemFile:  true,
		ItemCard:  true,
		ItemOTP:   true,
		6:         false,
	}
	for typ, want := range tests {
		assert.Equal(t, want, typ.Valid(), "тип %d", typ)
	}
}

func TestParseItemID(t *testing.T) {
	t.Parallel()

	id := string(NewUserID())
	parsed, err := ParseItemID(id)
	require.NoError(t, err)
	assert.Equal(t, ItemID(id), parsed)

	for _, s := range []string{
		"3F2504E0-4F89-41D3-9A0C-0305E82C3301",
		strings.ReplaceAll(id, "-", ""),
		"abc",
		"",
		id + "0",
	} {
		_, err := ParseItemID(s)
		require.ErrorIs(t, err, ErrInvalidArgument, s)
	}
}

func TestConflictErrors(t *testing.T) {
	t.Parallel()

	require.ErrorIs(t, ErrBusy, ErrConflict)
	require.ErrorIs(t, fmt.Errorf("update item: %w", ErrBusy), ErrConflict)
	require.NotErrorIs(t, ErrConflict, ErrBusy)
}
