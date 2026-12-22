package crypto

import (
	"bytes"
	"testing"
)

func BenchmarkDeriveKeys(b *testing.B) {
	password := []byte("correct horse battery staple")
	for b.Loop() {
		if _, err := DeriveKeys(password, "alice", DefaultKDFParams); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSealRecord(b *testing.B) {
	plaintext := make([]byte, 4<<10)
	b.SetBytes(int64(len(plaintext)))
	for b.Loop() {
		if _, err := SealRecord(recordKey, recordID, "text", plaintext); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkOpenRecord(b *testing.B) {
	plaintext := make([]byte, 4<<10)
	sealed, err := SealRecord(recordKey, recordID, "text", plaintext)
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(plaintext)))
	for b.Loop() {
		if _, err := OpenRecord(recordKey, recordID, "text", sealed); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSealChunks(b *testing.B) {
	file := make([]byte, 1<<20)
	key, _, err := NewFileKey(fileRootKey, recordID)
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(file)))
	for b.Loop() {
		for _, err := range SealChunks(key, bytes.NewReader(file)) {
			if err != nil {
				b.Fatal(err)
			}
		}
	}
}
