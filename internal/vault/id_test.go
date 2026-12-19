package vault

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNewItemID(t *testing.T) {
	t.Parallel()

	seen := map[string]bool{}
	for range 1000 {
		id := NewItemID()
		assert.True(t, ValidItemID(id), id)
		assert.Equal(t, byte('4'), id[14], id)
		assert.Contains(t, "89ab", string(id[19]), id)
		assert.False(t, seen[id], id)
		seen[id] = true
	}
}

func TestValidItemID(t *testing.T) {
	t.Parallel()

	id := NewItemID()
	for _, bad := range []string{
		strings.ToUpper(id),
		strings.ReplaceAll(id, "-", ""),
		id[:35],
		id + "0",
		"\x1b]52;c;" + id[8:],
		"",
	} {
		assert.False(t, ValidItemID(bad), bad)
	}
}
