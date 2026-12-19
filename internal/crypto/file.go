package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"iter"
	"math"
)

const (
	// ChunkSize - размер куска открытого текста файла.
	ChunkSize = 64 << 10
	// SealedChunkSize - размер запечатанного куска: кусок и тег GCM.
	SealedChunkSize = ChunkSize + 16
	// FileSaltSize - размер соли загрузки файла.
	FileSaltSize = 16

	infoFilePrefix = "gophkeeper/v1/file:"
	tagSize        = 16
)

var errTooManyChunks = errors.New("файл больше 2^32 кусков")

// NewFileKey создаёт соль новой загрузки файла id и выводит из неё ключ файла.
func NewFileKey(fileRootKey []byte, id string) (key, salt []byte, err error) {
	salt = make([]byte, FileSaltSize)
	if _, err := rand.Read(salt); err != nil {
		return nil, nil, fmt.Errorf("соль файла: %w", err)
	}
	key, err = FileKey(fileRootKey, salt, id)
	if err != nil {
		return nil, nil, err
	}
	return key, salt, nil
}

// FileKey выводит ключ загрузки файла id из сохранённой соли.
func FileKey(fileRootKey, salt []byte, id string) ([]byte, error) {
	if !isCanonicalUUID(id) {
		return nil, fmt.Errorf("id файла %q не UUID в канонической форме", id)
	}
	if len(salt) != FileSaltSize {
		return nil, fmt.Errorf("соль файла %d байт, нужно %d", len(salt), FileSaltSize)
	}
	key, err := hkdf.Key(sha256.New, fileRootKey, salt, infoFilePrefix+id, keySize)
	if err != nil {
		return nil, fmt.Errorf("ключ файла: %w", err)
	}
	return key, nil
}

// SealChunks читает r кусками по ChunkSize и отдаёт их запечатанными, последний кусок узнаёт чтением вперёд.
func SealChunks(fileKey []byte, r io.Reader) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		if r == nil {
			yield(nil, errors.New("нет источника кусков"))
			return
		}
		aead, err := chunkAEAD(fileKey)
		if err != nil {
			yield(nil, err)
			return
		}
		current, next := make([]byte, ChunkSize), make([]byte, ChunkSize)
		n, err := readChunk(r, current)
		if err != nil {
			yield(nil, err)
			return
		}
		for index := uint32(0); ; index++ {
			var m int
			if n == ChunkSize {
				if m, err = readChunk(r, next); err != nil {
					yield(nil, err)
					return
				}
			}
			last := n < ChunkSize || m == 0
			if !last && index == math.MaxUint32 {
				yield(nil, errTooManyChunks)
				return
			}
			if !yield(aead.Seal(nil, chunkNonce(index, last), current[:n], nil), nil) || last {
				return
			}
			current, next, n = next, current, m
		}
	}
}

// OpenChunks открывает куски по порядку и пишет в w открытый текст каждого куска только после его проверки.
func OpenChunks(fileKey []byte, chunks iter.Seq2[[]byte, error], w io.Writer) error {
	if chunks == nil || w == nil {
		return errors.New("нет кусков или приёмника открытого текста")
	}
	aead, err := chunkAEAD(fileKey)
	if err != nil {
		return err
	}
	var pending []byte
	var index uint32
	havePending := false
	for chunk, err := range chunks {
		if err != nil {
			return err
		}
		if len(chunk) < tagSize || len(chunk) > SealedChunkSize {
			return ErrDecrypt
		}
		if havePending {
			if err := openChunk(aead, pending, index, false, w); err != nil {
				return err
			}
			if index == math.MaxUint32 {
				return errTooManyChunks
			}
			index++
		}
		pending, havePending = chunk, true
	}
	if !havePending {
		return ErrDecrypt
	}
	return openChunk(aead, pending, index, true, w)
}

func openChunk(aead cipher.AEAD, sealed []byte, index uint32, last bool, w io.Writer) error {
	plaintext, err := aead.Open(nil, chunkNonce(index, last), sealed, nil)
	if err != nil {
		return ErrDecrypt
	}
	if _, err := w.Write(plaintext); err != nil {
		return fmt.Errorf("запись файла: %w", err)
	}
	return nil
}

func readChunk(r io.Reader, buf []byte) (int, error) {
	n, err := io.ReadFull(r, buf)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return n, nil
	}
	if err != nil {
		return n, fmt.Errorf("чтение файла: %w", err)
	}
	return n, nil
}

func chunkAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("ключ файла: %w", err)
	}
	return cipher.NewGCM(block)
}

func chunkNonce(index uint32, last bool) []byte {
	nonce := make([]byte, 12)
	binary.BigEndian.PutUint32(nonce[7:11], index)
	if last {
		nonce[11] = 1
	}
	return nonce
}
