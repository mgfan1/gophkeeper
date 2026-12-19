package crypto

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	recordID = "3f2504e0-4f89-41d3-9a0c-0305e82c3301"
	otherID  = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
)

var (
	recordKey = bytes.Repeat([]byte{1}, 32)
	otherKey  = bytes.Repeat([]byte{2}, 32)
)

func seal(t *testing.T, key []byte, id, typ string, plaintext []byte) []byte {
	t.Helper()

	sealed, err := SealRecord(key, id, typ, plaintext)
	require.NoError(t, err)
	return sealed
}

func TestSealRecordTwice(t *testing.T) {
	t.Parallel()

	plaintext := []byte(`{"login":"alice","password":"secret"}`)
	first := seal(t, recordKey, recordID, "login", plaintext)
	second := seal(t, recordKey, recordID, "login", plaintext)

	assert.NotEqual(t, first, second)
	assert.Equal(t, byte(0x01), first[0])
	assert.Len(t, first, len(plaintext)+RecordOverhead)
	for _, sealed := range [][]byte{first, second} {
		got, err := OpenRecord(recordKey, recordID, "login", sealed)
		require.NoError(t, err)
		assert.Equal(t, plaintext, got)
	}
}

func TestSealRecordLimit(t *testing.T) {
	t.Parallel()

	sealed := seal(t, recordKey, recordID, "text", make([]byte, 65507))

	assert.Len(t, sealed, 65536)
	assert.Equal(t, 29, RecordOverhead)
}

func TestSealRecordInvalidLabel(t *testing.T) {
	t.Parallel()

	tests := map[string][2]string{
		"id с двоеточием":       {"a:b", "login"},
		"id в верхнем регистре": {"3F2504E0-4F89-41D3-9A0C-0305E82C3301", "login"},
		"тип с заглавной":       {recordID, "Login"},
		"тип с разделителем":    {recordID, "lo|gin"},
		"пустой тип":            {recordID, ""},
	}
	for name, label := range tests {
		sealed, err := SealRecord(recordKey, label[0], label[1], []byte("x"))
		require.Error(t, err, name)
		assert.Nil(t, sealed, name)
		_, err = OpenRecord(recordKey, label[0], label[1], seal(t, recordKey, recordID, "login", []byte("x")))
		require.Error(t, err, name)
	}
}

func TestFormatByteInAAD(t *testing.T) {
	t.Parallel()

	sealed := seal(t, recordKey, recordID, "login", []byte("secret"))
	block, err := aes.NewCipher(recordKey)
	require.NoError(t, err)
	aead, err := cipher.NewGCMWithRandomNonce(block)
	require.NoError(t, err)

	_, err = aead.Open(nil, nil, sealed[1:], recordAAD(0x02, recordID, "login"))
	require.Error(t, err)
	got, err := aead.Open(nil, nil, sealed[1:], recordAAD(0x01, recordID, "login"))
	require.NoError(t, err)
	assert.Equal(t, []byte("secret"), got)
}

func TestOpenRecordRejects(t *testing.T) {
	t.Parallel()

	sealed := seal(t, recordKey, recordID, "login", []byte("secret"))
	other := seal(t, recordKey, otherID, "login", []byte("other"))

	tests := map[string]struct {
		key    []byte
		id     string
		typ    string
		sealed []byte
	}{
		"подмена записи сервером": {recordKey, recordID, "login", other},
		"другой id":      {recordKey, otherID, "login", sealed},
		"другой тип":     {recordKey, recordID, "card", sealed},
		"чужой ключ":     {otherKey, recordID, "login", sealed},
		"пустые данные":  {recordKey, recordID, "login", nil},
		"короче 29 байт": {recordKey, recordID, "login", sealed[:RecordOverhead-1]},
	}
	for name, tt := range tests {
		_, err := OpenRecord(tt.key, tt.id, tt.typ, tt.sealed)
		require.ErrorIs(t, err, ErrDecrypt, name)
	}
}

func TestOpenRecordChangedByte(t *testing.T) {
	t.Parallel()

	sealed := seal(t, recordKey, recordID, "login", []byte("secret"))
	for i := range sealed {
		changed := bytes.Clone(sealed)
		changed[i] ^= 0x80
		_, err := OpenRecord(recordKey, recordID, "login", changed)
		if i == 0 {
			require.ErrorIs(t, err, ErrUnknownFormat)
			continue
		}
		require.ErrorIs(t, err, ErrDecrypt, "байт %d", i)
	}
}

func TestOpenRecordUnknownFormat(t *testing.T) {
	t.Parallel()

	sealed := seal(t, recordKey, recordID, "login", []byte("secret"))
	sealed[0] = 0x02

	_, err := OpenRecord(recordKey, recordID, "login", sealed)

	require.ErrorIs(t, err, ErrUnknownFormat)
	assert.Contains(t, err.Error(), "обновите клиент")
}
