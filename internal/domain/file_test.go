package domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewFileHeader(t *testing.T) {
	t.Parallel()

	id := string(NewUserID())
	data := []byte("meta")

	header, err := NewFileHeader(id, data, MinChunk, false, 0)
	require.NoError(t, err)
	assert.Equal(t, FileHeader{ID: ItemID(id), Data: data, Size: MinChunk}, header)

	header, err = NewFileHeader(id, data, 200064, true, 3)
	require.NoError(t, err)
	assert.Equal(t, int64(3), header.Expected)

	header, err = NewFileHeader(id, data, MinChunk, false, 7)
	require.NoError(t, err)
	assert.Zero(t, header.Expected, "версия без признака наличия не считается")

	header, err = NewFileHeader(id, make([]byte, MaxItemData), MinChunk, false, 0)
	require.NoError(t, err)
	assert.Len(t, header.Data, MaxItemData)
}

func TestNewFileHeaderRejects(t *testing.T) {
	t.Parallel()

	id := string(NewUserID())
	tests := []struct {
		name        string
		id          string
		data        []byte
		size        int64
		hasExpected bool
		expected    int64
	}{
		{name: "id не UUID", id: "abc", data: []byte("m"), size: MinChunk},
		{name: "пустые метаданные", id: id, data: nil, size: MinChunk},
		{name: "метаданные длиннее 64 КиБ", id: id, data: make([]byte, MaxItemData+1), size: MinChunk},
		{name: "размер 15", id: id, data: []byte("m"), size: 15},
		{name: "размер 0", id: id, data: []byte("m"), size: 0},
		{name: "отрицательный размер", id: id, data: []byte("m"), size: -1},
		{name: "версия 0", id: id, data: []byte("m"), size: MinChunk, hasExpected: true, expected: 0},
		{name: "отрицательная версия", id: id, data: []byte("m"), size: MinChunk, hasExpected: true, expected: -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := NewFileHeader(tt.id, tt.data, tt.size, tt.hasExpected, tt.expected)
			require.ErrorIs(t, err, ErrInvalidArgument)
		})
	}
}

func TestChunkBounds(t *testing.T) {
	t.Parallel()

	assert.Equal(t, 16, MinChunk)
	assert.Equal(t, 65552, MaxChunk)
}
