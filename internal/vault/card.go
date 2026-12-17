package vault

import (
	"errors"
	"strings"
)

var (
	// ErrCardNumber - номер карты не из 12-19 цифр.
	ErrCardNumber = errors.New("номер карты должен содержать от 12 до 19 цифр")
	// ErrCardLuhn - номер карты не проходит проверку Луна.
	ErrCardLuhn = errors.New("номер карты не проходит проверку Луна")
	// ErrCardExpiry - срок карты не в формате MM/YY.
	ErrCardExpiry = errors.New("срок карты не в формате MM/YY")
	// ErrCardCVV - CVV не из 3 или 4 цифр.
	ErrCardCVV = errors.New("CVV должен состоять из 3 или 4 цифр")
)

// Card - данные записи с банковской картой.
type Card struct {
	// Number - номер карты из цифр без пробелов и дефисов.
	Number string `json:"number"`
	// Holder - держатель карты.
	Holder string `json:"holder"`
	// Expiry - срок действия в формате MM/YY.
	Expiry string `json:"expiry"`
	// CVV - код проверки из 3 или 4 цифр, может быть пустым.
	CVV string `json:"cvv,omitempty"`
}

// Validate проверяет номер, срок и CVV карты.
func (c Card) Validate() error {
	if err := CheckCardNumber(c.Number); err != nil {
		return err
	}
	if err := CheckExpiry(c.Expiry); err != nil {
		return err
	}
	return CheckCVV(c.CVV)
}

// NormalizeCardNumber убирает из номера карты пробелы и дефисы.
func NormalizeCardNumber(s string) string {
	return strings.NewReplacer(" ", "", "-", "").Replace(s)
}

// CheckCardNumber проверяет, что номер из 12-19 цифр и проходит проверку Луна.
func CheckCardNumber(number string) error {
	if len(number) < 12 || len(number) > 19 || !allDigits(number) {
		return ErrCardNumber
	}
	sum := 0
	double := false
	for i := len(number) - 1; i >= 0; i-- {
		d := int(number[i] - '0')
		if double {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	if sum%10 != 0 {
		return ErrCardLuhn
	}
	return nil
}

// CheckExpiry проверяет срок карты в формате MM/YY с месяцем от 01 до 12, истёкший срок ошибкой не считается.
func CheckExpiry(expiry string) error {
	if len(expiry) != 5 || expiry[2] != '/' || !allDigits(expiry[:2]) || !allDigits(expiry[3:]) {
		return ErrCardExpiry
	}
	if month := expiry[:2]; month < "01" || month > "12" {
		return ErrCardExpiry
	}
	return nil
}

// CheckCVV проверяет, что CVV пустой или из 3 или 4 цифр.
func CheckCVV(cvv string) error {
	if cvv == "" {
		return nil
	}
	if (len(cvv) != 3 && len(cvv) != 4) || !allDigits(cvv) {
		return ErrCardCVV
	}
	return nil
}

func allDigits(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
