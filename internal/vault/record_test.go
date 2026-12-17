package vault

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/encoding/charmap"
)

func sampleRecords() map[Type]Record {
	return map[Type]Record{
		TypeLogin: {
			Type: TypeLogin, Name: "почта", Note: "рабочая <почта> & пароль",
			Login: &Login{Username: "alice", Password: "hunter22", URL: "https://mail.example.com/?a=1&b=2"},
		},
		TypeText: {Type: TypeText, Name: "заметка", Text: &Text{Text: "строка\nвторая строка"}},
		TypeCard: {
			Type: TypeCard, Name: "зарплатная",
			Card: &Card{Number: "4111111111111111", Holder: "IVAN PETROV", Expiry: "12/29", CVV: "123"},
		},
		TypeFile: {
			Type: TypeFile, Name: "отчёт", Note: "за декабрь",
			File: &File{FileName: "отчёт 2026.pdf", Size: 200000, Salt: []byte("0123456789abcdef")},
		},
		TypeOTP: {
			Type: TypeOTP, Name: "почта",
			OTP: &OTP{Secret: exampleKey, Issuer: "Почта", Account: "alice", Digits: 6, Period: 30, Algorithm: "SHA1"},
		},
	}
}

func TestRecordRoundTrip(t *testing.T) {
	t.Parallel()

	for typ, record := range sampleRecords() {
		data, err := Marshal(record)
		require.NoError(t, err, typ)
		assert.Contains(t, string(data), `"v":1`, typ)
		assert.Contains(t, string(data), `"type":"`+string(typ)+`"`, typ)
		assert.NotContains(t, string(data), "u003c", typ)
		assert.False(t, strings.HasSuffix(string(data), "\n"), typ)

		got, err := Unmarshal(data, typ)
		require.NoError(t, err, typ)
		assert.Equal(t, record, got, typ)
	}
}

func TestMarshalRejectsShape(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		record Record
		want   string
	}{
		"нет блока":         {Record{Type: TypeLogin, Name: "почта"}, "ровно один блок данных login"},
		"два блока":         {Record{Type: TypeLogin, Name: "почта", Login: &Login{}, Text: &Text{}}, "ровно один блок"},
		"блок другого типа": {Record{Type: TypeLogin, Name: "почта", Text: &Text{Text: "x"}}, "ровно один блок"},
		"нет названия":      {Record{Type: TypeText, Text: &Text{Text: "x"}}, "у записи нет названия"},
		"неизвестный тип":   {Record{Type: "photo", Name: "x", Text: &Text{}}, `неизвестный тип записи "photo"`},
		"неверная карта": {
			Record{Type: TypeCard, Name: "x", Card: &Card{Number: "4111111111111112", Holder: "A", Expiry: "12/29"}},
			"проверку Луна",
		},
	}
	for name, tt := range tests {
		_, err := Marshal(tt.record)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), tt.want, name)
	}
}

func TestMarshalNotUTF8(t *testing.T) {
	t.Parallel()

	cp1251, err := charmap.Windows1251.NewEncoder().String("пароль")
	require.NoError(t, err)
	tests := map[string]func(r *Record){
		"name":     func(r *Record) { r.Name = cp1251 },
		"note":     func(r *Record) { r.Note = cp1251 },
		"username": func(r *Record) { r.Login.Username = cp1251 },
		"password": func(r *Record) { r.Login.Password = cp1251 },
		"url":      func(r *Record) { r.Login.URL = cp1251 },
		"text":     func(r *Record) { r.Text.Text = cp1251 },
		"number":   func(r *Record) { r.Card.Number = cp1251 },
		"holder":   func(r *Record) { r.Card.Holder = cp1251 },
		"expiry":   func(r *Record) { r.Card.Expiry = cp1251 },
		"cvv":      func(r *Record) { r.Card.CVV = cp1251 },
		"filename": func(r *Record) { r.File.FileName = cp1251 },
		"issuer":   func(r *Record) { r.OTP.Issuer = cp1251 },
		"account":  func(r *Record) { r.OTP.Account = cp1251 },
	}
	typeOf := map[string]Type{
		"username": TypeLogin, "password": TypeLogin, "url": TypeLogin, "text": TypeText,
		"number": TypeCard, "holder": TypeCard, "expiry": TypeCard, "cvv": TypeCard, "filename": TypeFile,
		"issuer": TypeOTP, "account": TypeOTP,
	}
	for field, spoil := range tests {
		types := []Type{typeOf[field]}
		if types[0] == "" {
			types = Types
		}
		for _, typ := range types {
			record := sampleRecords()[typ]
			spoil(&record)
			_, err := Marshal(record)
			require.ErrorIs(t, err, ErrNotUTF8, field)
			assert.Equal(t, "поле "+field+" не в UTF-8", err.Error())
		}
	}
}

func TestUnmarshalRejects(t *testing.T) {
	t.Parallel()

	_, err := Unmarshal([]byte(`{"v":1,"type":"login","name":"почта","login":{"username":"a"}}`), TypeCard)
	require.ErrorIs(t, err, ErrTypeMismatch)
	assert.Equal(t, "тип записи не совпадает с типом на сервере", err.Error())

	_, err = Unmarshal([]byte(`{"v":2,"type":"login","name":"почта","login":{}}`), TypeLogin)
	require.Error(t, err)
	assert.Equal(t, "неизвестная версия формата записи: 2", err.Error())

	broken := map[string]string{
		"нет блока":    `{"v":1,"type":"login","name":"почта"}`,
		"два блока":    `{"v":1,"type":"login","name":"почта","login":{},"text":{"text":"x"}}`,
		"нет названия": `{"v":1,"type":"login","login":{"username":"a"}}`,
		"не JSON":      `{"v":1,`,
		"без версии":   `{"type":"text","name":"x","text":{"text":"x"}}`,
	}
	for name, data := range broken {
		_, err := Unmarshal([]byte(data), TypeLogin)
		require.Error(t, err, name)
	}
}

func TestParseType(t *testing.T) {
	t.Parallel()

	for _, typ := range Types {
		got, err := ParseType(string(typ))
		require.NoError(t, err)
		assert.Equal(t, typ, got)
	}
	_, err := ParseType("photo")
	require.Error(t, err)
	_, err = ParseType("Login")
	require.Error(t, err)
}
