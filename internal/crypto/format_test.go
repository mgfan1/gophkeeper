package crypto

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fromHex(t *testing.T, s string) []byte {
	t.Helper()

	b, err := hex.DecodeString(s)
	require.NoError(t, err)
	return b
}

func TestRecordFormatKnownAnswer(t *testing.T) {
	t.Parallel()

	sealed := fromHex(t, "01244c06fd754e51af907a14f740841dee6528e62af4fbf9182826241a74f06322adc0")

	got, err := OpenRecord(recordKey, recordID, "login", sealed)

	require.NoError(t, err)
	assert.Equal(t, []byte("secret"), got)
	assert.Equal(t, []byte("gophkeeper/v1/item|\x01|"+recordID+"|login"), recordAAD(formatV1, recordID, "login"))
}

func TestFileFormatKnownAnswer(t *testing.T) {
	t.Parallel()

	key, err := FileKey(fileRootKey, bytes.Repeat([]byte{7}, 16), recordID)
	require.NoError(t, err)
	assert.Equal(t, "d67681871bdb70d342fa663825e8570faa3ddcd8f6fca9918e96de53c2a091e8", hex.EncodeToString(key))

	var out bytes.Buffer
	chunk := fromHex(t, "bcba2fb9c5947b63609e1952c757de162b35b83298")
	require.NoError(t, OpenChunks(key, chunksOf([][]byte{chunk}), &out))
	assert.Equal(t, "chunk", out.String())

	assert.Equal(t, "000000000000000102030401", hex.EncodeToString(chunkNonce(0x01020304, true)))
	assert.Equal(t, "000000000000000102030400", hex.EncodeToString(chunkNonce(0x01020304, false)))
}
