package vault

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"
)

// FormatVersion - версия формата JSON записи, которую пишет этот клиент.
const FormatVersion = 1

// Type - тип записи, имя совпадает со значением флага -type и с типом в AAD шифротекста.
type Type string

const (
	// TypeLogin - логин и пароль.
	TypeLogin Type = "login"
	// TypeText - произвольный текст.
	TypeText Type = "text"
	// TypeCard - банковская карта.
	TypeCard Type = "card"
	// TypeFile - файл.
	TypeFile Type = "file"
	// TypeOTP - секрет одноразовых кодов.
	TypeOTP Type = "otp"
)

// Types - известные типы записей в порядке справки.
var Types = []Type{TypeLogin, TypeText, TypeCard, TypeFile, TypeOTP}

var (
	// ErrNotUTF8 - строковое поле записи не в UTF-8.
	ErrNotUTF8 = errors.New("не в UTF-8")
	// ErrTypeMismatch - тип в расшифрованной записи не совпадает с типом записи на сервере.
	ErrTypeMismatch = errors.New("тип записи не совпадает с типом на сервере")
)

// Login - данные записи с логином и паролем.
type Login struct {
	// Username - логин на сайте или в сервисе.
	Username string `json:"username"`
	// Password - пароль в открытом виде, на сервер уходит только внутри шифротекста.
	Password string `json:"password"`
	// URL - адрес сайта, формат не проверяется.
	URL string `json:"url"`
}

// Text - данные записи с произвольным текстом.
type Text struct {
	// Text - текст в UTF-8.
	Text string `json:"text"`
}

// Record - запись владельца в открытом виде, заполнен ровно один блок данных по типу.
type Record struct {
	// Type - тип записи, задаёт, какой блок данных заполнен.
	Type Type
	// Name - название записи, не может быть пустым.
	Name string
	// Note - заметка в свободной форме, может быть пустой.
	Note string
	// Login - данные записи типа login.
	Login *Login
	// Text - данные записи типа text.
	Text *Text
	// Card - данные записи типа card.
	Card *Card
	// File - метаданные записи типа file.
	File *File
	// OTP - данные записи типа otp.
	OTP *OTP
}

type wireRecord struct {
	V     int    `json:"v"`
	Type  Type   `json:"type"`
	Name  string `json:"name"`
	Note  string `json:"note,omitempty"`
	Login *Login `json:"login,omitempty"`
	Text  *Text  `json:"text,omitempty"`
	Card  *Card  `json:"card,omitempty"`
	File  *File  `json:"file,omitempty"`
	OTP   *OTP   `json:"otp,omitempty"`
}

// ParseType возвращает тип по имени, неизвестное имя даёт ошибку.
func ParseType(name string) (Type, error) {
	for _, t := range Types {
		if string(t) == name {
			return t, nil
		}
	}
	return "", fmt.Errorf("неизвестный тип записи %q", name)
}

// Marshal проверяет запись и возвращает её JSON для шифрования.
func Marshal(r Record) ([]byte, error) {
	if err := r.validate(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	err := enc.Encode(wireRecord{
		V: FormatVersion, Type: r.Type, Name: r.Name, Note: r.Note, Login: r.Login, Text: r.Text, Card: r.Card,
		File: r.File, OTP: r.OTP,
	})
	if err != nil {
		return nil, fmt.Errorf("кодирование записи: %w", err)
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// Unmarshal разбирает расшифрованный JSON записи и проверяет, что её тип совпадает с want.
func Unmarshal(data []byte, want Type) (Record, error) {
	var w wireRecord
	if err := json.Unmarshal(data, &w); err != nil {
		return Record{}, fmt.Errorf("запись повреждена: %w", err)
	}
	if w.V != FormatVersion {
		return Record{}, fmt.Errorf("неизвестная версия формата записи: %d", w.V)
	}
	if w.Type != want {
		return Record{}, ErrTypeMismatch
	}
	r := Record{
		Type: w.Type, Name: w.Name, Note: w.Note, Login: w.Login, Text: w.Text, Card: w.Card, File: w.File, OTP: w.OTP,
	}
	if err := r.checkShape(); err != nil {
		return Record{}, err
	}
	return r, nil
}

func (r Record) validate() error {
	if err := r.checkShape(); err != nil {
		return err
	}
	for _, f := range r.fields() {
		if !utf8.ValidString(f.value) {
			return fmt.Errorf("поле %s %w", f.name, ErrNotUTF8)
		}
	}
	if r.Card != nil {
		return r.Card.Validate()
	}
	if r.File != nil {
		return r.File.Validate()
	}
	if r.OTP != nil {
		return r.OTP.Validate()
	}
	return nil
}

func (r Record) checkShape() error {
	if _, err := ParseType(string(r.Type)); err != nil {
		return err
	}
	if r.Name == "" {
		return errors.New("у записи нет названия")
	}
	blocks := map[Type]bool{
		TypeLogin: r.Login != nil, TypeText: r.Text != nil, TypeCard: r.Card != nil, TypeFile: r.File != nil,
		TypeOTP: r.OTP != nil,
	}
	count := 0
	for _, present := range blocks {
		if present {
			count++
		}
	}
	if count != 1 || !blocks[r.Type] {
		return fmt.Errorf("у записи типа %s должен быть ровно один блок данных %s", r.Type, r.Type)
	}
	return nil
}

type field struct {
	name, value string
}

func (r Record) fields() []field {
	fields := []field{{"name", r.Name}, {"note", r.Note}}
	switch {
	case r.Login != nil:
		fields = append(fields, field{"username", r.Login.Username}, field{"password", r.Login.Password},
			field{"url", r.Login.URL})
	case r.Text != nil:
		fields = append(fields, field{"text", r.Text.Text})
	case r.Card != nil:
		fields = append(fields, field{"number", r.Card.Number}, field{"holder", r.Card.Holder},
			field{"expiry", r.Card.Expiry}, field{"cvv", r.Card.CVV})
	case r.File != nil:
		fields = append(fields, field{"filename", r.File.FileName})
	case r.OTP != nil:
		fields = append(fields, field{"secret", r.OTP.Secret}, field{"issuer", r.OTP.Issuer},
			field{"account", r.OTP.Account}, field{"algorithm", r.OTP.Algorithm})
	}
	return fields
}
