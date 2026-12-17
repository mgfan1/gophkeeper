package otp

import (
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // RFC 6238 требует HMAC-SHA1
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"strings"
	"time"
)

// Algorithm - хеш-функция HMAC кода.
type Algorithm string

const (
	// SHA1 - HMAC-SHA1, алгоритм по умолчанию в приложениях-аутентификаторах.
	SHA1 Algorithm = "SHA1"
	// SHA256 - HMAC-SHA256.
	SHA256 Algorithm = "SHA256"
	// SHA512 - HMAC-SHA512.
	SHA512 Algorithm = "SHA512"
)

const (
	minPeriod = 15
	maxPeriod = 120
)

var (
	// ErrSecret - секрет пустой или не декодируется как base32.
	ErrSecret = errors.New("секрет OTP не в base32")
	// ErrDigits - число цифр не 6 и не 8.
	ErrDigits = errors.New("число цифр кода должно быть 6 или 8")
	// ErrPeriod - период вне границ.
	ErrPeriod = fmt.Errorf("период кода должен быть от %d до %d сек", minPeriod, maxPeriod)
	// ErrAlgorithm - неизвестный алгоритм.
	ErrAlgorithm = errors.New("алгоритм должен быть SHA1, SHA256 или SHA512")
)

var secretEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// Params - параметры кода TOTP.
type Params struct {
	// Digits - число цифр кода.
	Digits int
	// Period - период смены кода в секундах.
	Period int
	// Algorithm - хеш-функция HMAC.
	Algorithm Algorithm
}

// Default - параметры, которые подразумевают приложения-аутентификаторы: 6 цифр, 30 сек, SHA1.
var Default = Params{Digits: 6, Period: 30, Algorithm: SHA1}

// Validate проверяет число цифр, период и алгоритм.
func (p Params) Validate() error {
	if p.Digits != 6 && p.Digits != 8 {
		return ErrDigits
	}
	if p.Period < minPeriod || p.Period > maxPeriod {
		return ErrPeriod
	}
	if _, err := newHash(p.Algorithm); err != nil {
		return err
	}
	return nil
}

// ParseAlgorithm принимает имя алгоритма без учёта регистра.
func ParseAlgorithm(name string) (Algorithm, error) {
	alg := Algorithm(strings.ToUpper(name))
	if _, err := newHash(alg); err != nil {
		return "", err
	}
	return alg, nil
}

// NormalizeSecret приводит секрет к верхнему регистру без пробелов и знаков = в конце и проверяет, что он декодируется.
func NormalizeSecret(secret string) (string, error) {
	s := strings.Join(strings.Fields(strings.ToUpper(secret)), "")
	s = strings.TrimRight(s, "=")
	if _, err := DecodeSecret(s); err != nil {
		return "", err
	}
	return s, nil
}

// DecodeSecret декодирует нормализованный секрет base32 без дополнения.
func DecodeSecret(secret string) ([]byte, error) {
	key, err := secretEncoding.DecodeString(secret)
	if err != nil || len(key) == 0 || secretEncoding.EncodeToString(key) != secret {
		return nil, ErrSecret
	}
	return key, nil
}

// HOTP возвращает код RFC 4226 для счётчика counter.
func HOTP(key []byte, counter uint64, digits int, alg Algorithm) (string, error) {
	h, err := newHash(alg)
	if err != nil {
		return "", err
	}
	if digits != 6 && digits != 8 {
		return "", ErrDigits
	}
	mac := hmac.New(h, key)
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	bin := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	mod := uint32(1)
	for range digits {
		mod *= 10
	}
	return fmt.Sprintf("%0*d", digits, bin%mod), nil
}

// Code - код TOTP и сколько он ещё действует.
type Code struct {
	// Value - код из заданного числа цифр.
	Value string
	// Remaining - секунды до смены кода.
	Remaining int
}

// TOTP возвращает код RFC 6238 на момент now.
func TOTP(key []byte, now time.Time, p Params) (Code, error) {
	if err := p.Validate(); err != nil {
		return Code{}, err
	}
	unix := now.Unix()
	if unix < 0 {
		return Code{}, errors.New("время до 1970 года")
	}
	period := int64(p.Period)
	counter := uint64(unix / period) //nolint:gosec // unix выше проверено на неотрицательность
	value, err := HOTP(key, counter, p.Digits, p.Algorithm)
	if err != nil {
		return Code{}, err
	}
	return Code{Value: value, Remaining: int(period - unix%period)}, nil
}

func newHash(alg Algorithm) (func() hash.Hash, error) {
	switch alg {
	case SHA1:
		return sha1.New, nil
	case SHA256:
		return sha256.New, nil
	case SHA512:
		return sha512.New, nil
	default:
		return nil, ErrAlgorithm
	}
}
