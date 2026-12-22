package crypto

import (
	"bytes"
	"encoding/hex"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/unicode/norm"

	"github.com/mgfan1/gophkeeper/internal/account"
)

var (
	testParams = KDFParams{Time: 1, Memory: 1024, Threads: 1}
	hugeParams = KDFParams{Time: 1, Memory: math.MaxUint32, Threads: 1}
)

func derive(t *testing.T, password, login string) Keys {
	t.Helper()

	keys, err := DeriveKeys([]byte(password), login, testParams)
	require.NoError(t, err)
	return keys
}

func allKeys(k Keys) [][]byte {
	return [][]byte{k.AuthKey, k.RecordKey, k.FileRootKey, k.Verifier}
}

func TestSameKeysOnOtherDevice(t *testing.T) {
	t.Parallel()

	first := derive(t, "correct horse battery", "Alice")
	second := derive(t, "correct horse battery", " alice ")

	assert.Equal(t, first, second)
	assert.Len(t, first.AuthKey, 32)
	assert.Len(t, first.RecordKey, 32)
	assert.Len(t, first.FileRootKey, 32)
	assert.Len(t, first.Verifier, 16)
}

func TestKeysIndependent(t *testing.T) {
	t.Parallel()

	keys := allKeys(derive(t, "correct horse battery", "alice"))
	for i := range keys {
		for j := range i {
			assert.NotEqual(t, keys[i][:16], keys[j][:16], "ключи %d и %d", i, j)
		}
	}

	bob := allKeys(derive(t, "correct horse battery", "bob"))
	for i := range keys {
		assert.NotEqual(t, keys[i], bob[i], "ключ %d", i)
	}
}

func TestKnownAnswer(t *testing.T) {
	t.Parallel()

	keys, err := DeriveKeys([]byte("correct horse battery staple"), "alice", DefaultKDFParams)
	require.NoError(t, err)

	assert.Equal(t, "f4fc62019853f24960f422354c9026ecad13cdb59350349f45c2056570d783b0", hex.EncodeToString(keys.AuthKey))
	assert.Equal(t, "a40db0ad4b174b0b9968c1057e1b69c6826f2ead91eff7029303a54a734f945e", hex.EncodeToString(keys.RecordKey))
	assert.Equal(t, "591308582be91cf89f029b880981d9cd52a36b538400321eac21422bac322fb4", hex.EncodeToString(keys.FileRootKey))
	assert.Equal(t, "6a35e7b7c9b6914694ac471195dc92ad", hex.EncodeToString(keys.Verifier))
	assert.Equal(t, KDFParams{Time: 3, Memory: 64 * 1024, Threads: 4}, DefaultKDFParams)
}

func TestPasswordFromCmdPipe(t *testing.T) {
	t.Parallel()

	cp866, err := charmap.CodePage866.NewEncoder().Bytes([]byte("пароль-12345"))
	require.NoError(t, err)

	keys, err := DeriveKeys(cp866, "alice", hugeParams)

	require.ErrorIs(t, err, ErrPasswordNotUTF8)
	assert.Contains(t, err.Error(), "терминале")
	assert.Contains(t, err.Error(), "UTF-8")
	assert.Empty(t, keys.AuthKey)
}

func TestPasswordLength(t *testing.T) {
	t.Parallel()

	keys, err := DeriveKeys([]byte("абвгдежзи"), "alice", hugeParams)
	require.ErrorIs(t, err, ErrPasswordTooShort)
	assert.Empty(t, keys.AuthKey)

	keys = derive(t, "абвгдежзий", "alice")
	assert.Len(t, keys.AuthKey, 32)
}

func TestPasswordNFD(t *testing.T) {
	t.Parallel()

	nfc := norm.NFC.String("пароль-йод-2026")
	nfd := norm.NFD.String(nfc)
	require.NotEqual(t, nfc, nfd)
	require.Contains(t, nfd, "й")

	assert.Equal(t, derive(t, nfc, "alice"), derive(t, nfd, "alice"))
}

func TestCallerPasswordUnchanged(t *testing.T) {
	t.Parallel()

	for _, password := range []string{"correct horse battery", norm.NFD.String("пароль-йод-2026")} {
		buf := []byte(password)
		_, err := DeriveKeys(buf, "alice", testParams)
		require.NoError(t, err)
		assert.Equal(t, []byte(password), buf)
	}
}

func TestDeriveKeysInvalidLogin(t *testing.T) {
	t.Parallel()

	_, err := DeriveKeys([]byte("correct horse battery"), "a", hugeParams)

	require.ErrorIs(t, err, account.ErrInvalidLogin)
}

func TestCheckVerifier(t *testing.T) {
	t.Parallel()

	saved := derive(t, "password A 2026", "alice").Verifier

	require.NoError(t, derive(t, "password A 2026", "alice").CheckVerifier(saved))
	require.ErrorIs(t, derive(t, "password B 2026", "alice").CheckVerifier(saved), ErrWrongPassword)
	require.ErrorIs(t, derive(t, "password A 2026", "alice").CheckVerifier(saved[:15]), ErrWrongPassword)
	require.ErrorIs(t, derive(t, "password A 2026", "alice").CheckVerifier(bytes.Repeat(saved, 2)), ErrWrongPassword)
}

func TestDeriveKeysRejectsZeroParams(t *testing.T) {
	t.Parallel()

	for _, params := range []KDFParams{{}, {Time: 1, Memory: 1024}, {Memory: 1024, Threads: 1}} {
		require.NotPanics(t, func() {
			_, err := DeriveKeys([]byte("correct horse 1"), "alice", params)
			require.Error(t, err)
		}, "%+v", params)
	}
}
