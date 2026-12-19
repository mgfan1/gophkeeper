package crypto

import (
	"testing"
)

var fuzzKey = []byte("0123456789abcdef0123456789abcdef")

var fuzzPlaintexts = map[string]bool{
	`{"login":"alice","password":"secret"}`: true,
	`{"text":"заметка"}`:                    true,
	"":                                      true,
}

func FuzzOpenRecord(f *testing.F) {
	for plaintext := range fuzzPlaintexts {
		sealed, err := SealRecord(fuzzKey, recordID, "login", []byte(plaintext))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(sealed, recordID, "login")
	}
	f.Add([]byte{0x02}, recordID, "card")
	f.Add([]byte{}, "a:b", "Login")

	f.Fuzz(func(t *testing.T, sealed []byte, id, typ string) {
		plaintext, err := OpenRecord(fuzzKey, id, typ, sealed)
		if err == nil && !fuzzPlaintexts[string(plaintext)] {
			t.Fatalf("открыт текст %q, которого не было в корпусе", plaintext)
		}
	})
}
