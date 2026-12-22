package crypto

import (
	"crypto/hkdf"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
	"golang.org/x/text/unicode/norm"

	"github.com/mgfan1/gophkeeper/internal/account"
)

const (
	keySize          = 32
	verifierSize     = 16
	saltSize         = 16
	minPasswordRunes = 10

	saltPrefix   = "gophkeeper/v1/"
	infoAuth     = "gophkeeper/v1/auth"
	infoRecord   = "gophkeeper/v1/record"
	infoFileRoot = "gophkeeper/v1/file-root"
	infoVerify   = "gophkeeper/v1/verify"
)

var (
	// ErrPasswordNotUTF8 - в мастер-пароле есть байты не в UTF-8.
	ErrPasswordNotUTF8 = errors.New("мастер-пароль не в кодировке UTF-8: введите его в терминале или передайте в UTF-8")
	// ErrPasswordTooShort - мастер-пароль короче 10 символов.
	ErrPasswordTooShort = fmt.Errorf("мастер-пароль короче %d символов", minPasswordRunes)
	// ErrWrongPassword - verifier введённого пароля не совпал с сохранённым.
	ErrWrongPassword = errors.New("неверный мастер-пароль")
)

// KDFParams - параметры Argon2id.
type KDFParams struct {
	// Time - число проходов.
	Time uint32
	// Memory - память в КиБ.
	Memory uint32
	// Threads - степень параллельности.
	Threads uint8
}

// DefaultKDFParams - параметры рабочей сборки по RFC 9106: t=3, m=64 МиБ, p=4.
var DefaultKDFParams = KDFParams{Time: 3, Memory: 64 * 1024, Threads: 4}

// Keys - ключи, выведенные из мастер-пароля.
type Keys struct {
	// AuthKey - ключ входа, единственный ключ, который уходит на сервер.
	AuthKey []byte
	// RecordKey - ключ AES-GCM записей.
	RecordKey []byte
	// FileRootKey - вход HKDF для ключей файлов.
	FileRootKey []byte
	// Verifier - значение для проверки пароля без сервера.
	Verifier []byte
}

// DeriveKeys выводит ключи из мастер-пароля и логина, срез password не меняет.
func DeriveKeys(password []byte, login string, params KDFParams) (Keys, error) {
	if params.Time < 1 || params.Threads < 1 {
		return Keys{}, fmt.Errorf("параметры Argon2id: число проходов %d и потоков %d должны быть не меньше 1",
			params.Time, params.Threads)
	}
	if !utf8.Valid(password) {
		return Keys{}, ErrPasswordNotUTF8
	}
	canonical, err := account.Canonical(login)
	if err != nil {
		return Keys{}, err
	}
	normalized := norm.NFC.Append(nil, password...)
	defer clear(normalized)
	if utf8.RuneCount(normalized) < minPasswordRunes {
		return Keys{}, ErrPasswordTooShort
	}

	salt := sha256.Sum256([]byte(saltPrefix + canonical))
	master := argon2.IDKey(normalized, salt[:saltSize], params.Time, params.Memory, params.Threads, keySize)
	defer clear(master)

	var keys Keys
	for _, k := range []struct {
		dst  *[]byte
		info string
		size int
	}{
		{&keys.AuthKey, infoAuth, keySize},
		{&keys.RecordKey, infoRecord, keySize},
		{&keys.FileRootKey, infoFileRoot, keySize},
		{&keys.Verifier, infoVerify, verifierSize},
	} {
		if *k.dst, err = hkdf.Key(sha256.New, master, nil, k.info, k.size); err != nil {
			return Keys{}, fmt.Errorf("вывод ключа %s: %w", k.info, err)
		}
	}
	return keys, nil
}

// CheckVerifier сверяет verifier ключей с сохранённым за постоянное время.
func (k Keys) CheckVerifier(saved []byte) error {
	if subtle.ConstantTimeCompare(k.Verifier, saved) != 1 {
		return ErrWrongPassword
	}
	return nil
}
