package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"fmt"
)

const (
	formatV1  byte = 0x01
	aadPrefix      = "gophkeeper/v1/item|"
	uuidSize       = 36

	// RecordOverhead - на сколько байт шифротекст записи длиннее открытого текста.
	RecordOverhead = 1 + 12 + 16
)

var (
	// ErrDecrypt - запись или кусок файла не открываются: чужой ключ, другая запись или изменённые данные.
	ErrDecrypt = errors.New("данные не расшифровываются: другой ключ или данные изменены")
	// ErrUnknownFormat - запись в формате, который этот клиент не знает.
	ErrUnknownFormat = errors.New("неизвестный формат записи, обновите клиент")
)

// SealRecord запечатывает открытый текст записи с id и типом в формат 0x01 | nonce | шифротекст.
func SealRecord(recordKey []byte, id, typ string, plaintext []byte) ([]byte, error) {
	if err := checkLabel(id, typ); err != nil {
		return nil, err
	}
	aead, err := recordAEAD(recordKey)
	if err != nil {
		return nil, err
	}
	sealed := make([]byte, 1, RecordOverhead+len(plaintext))
	sealed[0] = formatV1
	return aead.Seal(sealed, nil, plaintext, recordAAD(formatV1, id, typ)), nil //nolint:gosec // nonce создаёт NewGCMWithRandomNonce
}

// OpenRecord открывает запись, запечатанную тем же ключом с тем же id и типом.
func OpenRecord(recordKey []byte, id, typ string, sealed []byte) ([]byte, error) {
	if err := checkLabel(id, typ); err != nil {
		return nil, err
	}
	if len(sealed) > 0 && sealed[0] != formatV1 {
		return nil, ErrUnknownFormat
	}
	if len(sealed) < RecordOverhead {
		return nil, ErrDecrypt
	}
	aead, err := recordAEAD(recordKey)
	if err != nil {
		return nil, err
	}
	plaintext, err := aead.Open(nil, nil, sealed[1:], recordAAD(formatV1, id, typ))
	if err != nil {
		return nil, ErrDecrypt
	}
	return plaintext, nil
}

func recordAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("ключ записи: %w", err)
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func recordAAD(format byte, id, typ string) []byte {
	aad := make([]byte, 0, len(aadPrefix)+len(id)+len(typ)+3)
	aad = append(aad, aadPrefix...)
	aad = append(aad, format, '|')
	aad = append(aad, id...)
	aad = append(aad, '|')
	return append(aad, typ...)
}

func checkLabel(id, typ string) error {
	if !isCanonicalUUID(id) {
		return fmt.Errorf("id записи %q не UUID в канонической форме", id)
	}
	if typ == "" {
		return errors.New("тип записи не задан")
	}
	for _, c := range []byte(typ) {
		if c < 'a' || c > 'z' {
			return fmt.Errorf("тип записи %q не из строчных латинских букв", typ)
		}
	}
	return nil
}

func isCanonicalUUID(s string) bool {
	if len(s) != uuidSize {
		return false
	}
	for i := range len(s) {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
				return false
			}
		}
	}
	return true
}
