package vault

import (
	"github.com/mgfan1/gophkeeper/internal/otp"
)

// OTP - данные записи с секретом одноразовых кодов TOTP.
type OTP struct {
	// Secret - секрет base32 в верхнем регистре без пробелов и дополнения.
	Secret string `json:"secret"`
	// Issuer - издатель, обычно название сервиса.
	Issuer string `json:"issuer"`
	// Account - аккаунт владельца у издателя.
	Account string `json:"account"`
	// Digits - число цифр кода, 0 значит 6.
	Digits int `json:"digits"`
	// Period - период смены кода в секундах, 0 значит 30.
	Period int `json:"period"`
	// Algorithm - SHA1, SHA256 или SHA512, пустая строка значит SHA1.
	Algorithm string `json:"algorithm"`
}

// Params возвращает параметры кода, незаданные поля берутся из otp.Default.
func (o OTP) Params() otp.Params {
	p := otp.Default
	if o.Digits != 0 {
		p.Digits = o.Digits
	}
	if o.Period != 0 {
		p.Period = o.Period
	}
	if o.Algorithm != "" {
		p.Algorithm = otp.Algorithm(o.Algorithm)
	}
	return p
}

// Validate проверяет секрет и параметры кода.
func (o OTP) Validate() error {
	if _, err := otp.DecodeSecret(o.Secret); err != nil {
		return err
	}
	return o.Params().Validate()
}
