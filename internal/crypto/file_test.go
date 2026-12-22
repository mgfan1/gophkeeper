package crypto

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"iter"
	"slices"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var fileRootKey = bytes.Repeat([]byte{3}, 32)

func randomFile(t *testing.T, size int) []byte {
	t.Helper()

	b := make([]byte, size)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return b
}

func newFileKey(t *testing.T) []byte {
	t.Helper()

	key, _, err := NewFileKey(fileRootKey, recordID)
	require.NoError(t, err)
	return key
}

func sealAll(t *testing.T, key []byte, r io.Reader) [][]byte {
	t.Helper()

	var chunks [][]byte
	for chunk, err := range SealChunks(key, r) {
		require.NoError(t, err)
		chunks = append(chunks, chunk)
	}
	return chunks
}

func openAll(key []byte, chunks [][]byte) ([]byte, error) {
	var out bytes.Buffer
	err := OpenChunks(key, chunksOf(chunks), &out)
	return out.Bytes(), err
}

func chunksOf(chunks [][]byte) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		for _, chunk := range chunks {
			if !yield(chunk, nil) {
				return
			}
		}
	}
}

func TestFileKeys(t *testing.T) {
	t.Parallel()

	firstKey, firstSalt, err := NewFileKey(fileRootKey, recordID)
	require.NoError(t, err)
	secondKey, secondSalt, err := NewFileKey(fileRootKey, recordID)
	require.NoError(t, err)
	assert.NotEqual(t, firstSalt, secondSalt)
	assert.NotEqual(t, firstKey, secondKey)
	assert.Len(t, firstSalt, FileSaltSize)

	again, err := FileKey(fileRootKey, firstSalt, recordID)
	require.NoError(t, err)
	assert.Equal(t, firstKey, again)

	otherID, err := FileKey(fileRootKey, firstSalt, "7c9e6679-7425-40de-944b-e07fc1f90ae7")
	require.NoError(t, err)
	assert.NotEqual(t, firstKey, otherID)

	keys := derive(t, "correct horse battery", "alice")
	fromKeys, err := FileKey(keys.FileRootKey, firstSalt, recordID)
	require.NoError(t, err)
	assert.NotEqual(t, keys.RecordKey, fromKeys)

	_, err = FileKey(fileRootKey, firstSalt[:15], recordID)
	require.Error(t, err)
	_, _, err = NewFileKey(fileRootKey, "a:b")
	require.Error(t, err)
}

func TestReplacedFile(t *testing.T) {
	t.Parallel()

	file := randomFile(t, 3*ChunkSize)
	first := sealAll(t, newFileKey(t), bytes.NewReader(file))
	secondKey := newFileKey(t)
	second := sealAll(t, secondKey, bytes.NewReader(file))

	_, err := openAll(secondKey, first)
	require.ErrorIs(t, err, ErrDecrypt)

	mixed := slices.Clone(second)
	mixed[1] = first[1]
	_, err = openAll(secondKey, mixed)
	require.ErrorIs(t, err, ErrDecrypt)
}

func TestFileSizes(t *testing.T) {
	t.Parallel()

	key := newFileKey(t)
	for size, want := range map[int]int{1: 1, ChunkSize - 1: 1, ChunkSize: 1, ChunkSize + 1: 2, 200000: 4} {
		file := randomFile(t, size)
		chunks := sealAll(t, key, bytes.NewReader(file))
		require.Len(t, chunks, want, "размер %d", size)

		got, err := openAll(key, chunks)
		require.NoError(t, err)
		assert.Equal(t, file, got, "размер %d", size)
	}
}

func TestSourceInPortions(t *testing.T) {
	t.Parallel()

	key := newFileKey(t)
	file := randomFile(t, 200000)
	readers := map[string]io.Reader{
		"половина": iotest.HalfReader(bytes.NewReader(file)),
		"по байту": iotest.OneByteReader(bytes.NewReader(file)),
	}
	for name, r := range readers {
		chunks := sealAll(t, key, r)
		require.Len(t, chunks, 4, name)
		for _, chunk := range chunks[:len(chunks)-1] {
			assert.Len(t, chunk, SealedChunkSize, name)
		}
		got, err := openAll(key, chunks)
		require.NoError(t, err, name)
		assert.Equal(t, file, got, name)
	}
}

func TestEmptyFile(t *testing.T) {
	t.Parallel()

	key := newFileKey(t)
	chunks := sealAll(t, key, bytes.NewReader(nil))

	require.Len(t, chunks, 1)
	assert.Len(t, chunks[0], 16)
	got, err := openAll(key, chunks)
	require.NoError(t, err)
	assert.Empty(t, got)

	_, err = openAll(key, nil)
	require.ErrorIs(t, err, ErrDecrypt)
}

func TestBrokenFile(t *testing.T) {
	t.Parallel()

	key := newFileKey(t)
	chunks := sealAll(t, key, bytes.NewReader(randomFile(t, 3*ChunkSize-100)))
	require.Len(t, chunks, 3)

	t.Run("обрезанный файл", func(t *testing.T) {
		got, err := openAll(key, chunks[:2])
		require.ErrorIs(t, err, ErrDecrypt)
		assert.Len(t, got, ChunkSize)
	})

	t.Run("переставленные куски", func(t *testing.T) {
		_, err := openAll(key, [][]byte{chunks[1], chunks[0], chunks[2]})
		require.ErrorIs(t, err, ErrDecrypt)
	})

	t.Run("лишний кусок", func(t *testing.T) {
		_, err := openAll(key, [][]byte{chunks[0], chunks[1], chunks[2], chunks[2]})
		require.ErrorIs(t, err, ErrDecrypt)
	})

	t.Run("изменённый кусок", func(t *testing.T) {
		changed := slices.Clone(chunks)
		changed[1] = bytes.Clone(chunks[1])
		changed[1][100] ^= 1
		_, err := openAll(key, changed)
		require.ErrorIs(t, err, ErrDecrypt)
	})

	t.Run("слишком длинный кусок", func(t *testing.T) {
		long := append(bytes.Clone(chunks[1]), 0)
		require.Len(t, long, 65553)
		got, err := openAll(key, [][]byte{chunks[0], long})
		require.ErrorIs(t, err, ErrDecrypt)
		assert.Empty(t, got)
	})
}

type countingReader struct {
	r     io.Reader
	reads int
}

func (c *countingReader) Read(p []byte) (int, error) {
	c.reads++
	return c.r.Read(p)
}

func TestSealChunksStopsReading(t *testing.T) {
	t.Parallel()

	src := &countingReader{r: bytes.NewReader(randomFile(t, 5*ChunkSize))}
	for _, err := range SealChunks(newFileKey(t), src) {
		require.NoError(t, err)
		break
	}
	readsAtBreak := src.reads

	assert.Equal(t, 2, readsAtBreak)
	assert.Equal(t, readsAtBreak, src.reads)
}

func TestChunkErrors(t *testing.T) {
	t.Parallel()

	key := newFileKey(t)
	broken := errors.New("диск отвалился")
	var errs []error
	for _, err := range SealChunks(key, io.MultiReader(bytes.NewReader(randomFile(t, ChunkSize)), iotest.ErrReader(broken))) {
		errs = append(errs, err)
	}
	require.Len(t, errs, 1)
	require.ErrorIs(t, errs[0], broken)

	failing := func(yield func([]byte, error) bool) { yield(nil, broken) }
	require.ErrorIs(t, OpenChunks(key, failing, io.Discard), broken)

	chunks := sealAll(t, key, bytes.NewReader([]byte("file")))
	require.ErrorIs(t, OpenChunks(key, chunksOf(chunks), errWriter{broken}), broken)

	for _, err := range SealChunks([]byte("short"), bytes.NewReader(nil)) {
		require.Error(t, err)
	}
	require.Error(t, OpenChunks([]byte("short"), chunksOf(chunks), io.Discard))
}

type errWriter struct{ err error }

func (w errWriter) Write([]byte) (int, error) { return 0, w.err }

func TestChunksWithoutSource(t *testing.T) {
	t.Parallel()

	key := make([]byte, 32)
	for _, err := range SealChunks(key, nil) {
		require.Error(t, err)
	}
	require.Error(t, OpenChunks(key, nil, io.Discard))
}
