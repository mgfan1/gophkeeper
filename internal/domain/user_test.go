package domain

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestErrorsWrap(t *testing.T) {
	t.Parallel()

	require.ErrorIs(t, ErrBadCredentials, ErrUnauthenticated)
	require.ErrorIs(t, fmt.Errorf("login: %w", ErrBadCredentials), ErrUnauthenticated)
	require.ErrorIs(t, fmt.Errorf("user: %w", ErrNotFound), ErrNotFound)
	require.NotErrorIs(t, ErrUnauthenticated, ErrBadCredentials)
	require.NotErrorIs(t, ErrAlreadyExists, ErrNotFound)
}

func TestNewUserID(t *testing.T) {
	t.Parallel()

	seen := make(map[UserID]bool, 1000)
	for range 1000 {
		id := NewUserID()
		require.False(t, seen[id], id)
		seen[id] = true

		parsed, err := ParseUserID(string(id))
		require.NoError(t, err)
		assert.Equal(t, id, parsed)
		assert.Equal(t, byte('4'), id[14], "версия")
		assert.Contains(t, "89ab", string(id[19]), "вариант 10")
	}
}

func TestParseUserIDRejects(t *testing.T) {
	t.Parallel()

	id := string(NewUserID())
	for _, s := range []string{
		strings.ToUpper(id),
		strings.ReplaceAll(id, "-", ""),
		id[:35],
		"abc",
		"",
		id[:8] + "x" + id[9:],
	} {
		_, err := ParseUserID(s)
		require.ErrorIs(t, err, ErrInvalidArgument, s)
	}
}

func TestUserIDInContext(t *testing.T) {
	t.Parallel()

	_, ok := UserIDFromContext(t.Context())
	assert.False(t, ok)

	id := NewUserID()
	ctx, cancel := context.WithCancel(ContextWithUserID(t.Context(), id))
	defer cancel()
	got, ok := UserIDFromContext(ctx)
	assert.True(t, ok)
	assert.Equal(t, id, got)
}
