package domain

import (
	"fmt"
	"time"
)

// MaxItemData - предел шифротекста записи в байтах.
const MaxItemData = 64 << 10

// ItemID - id записи: UUID в канонической форме из 36 символов в нижнем регистре, его создаёт клиент.
type ItemID string

// ParseItemID принимает id записи только в канонической форме UUID в нижнем регистре.
func ParseItemID(s string) (ItemID, error) {
	if !isCanonicalUUID(s) {
		return "", fmt.Errorf("%w: id записи не UUID в канонической форме", ErrInvalidArgument)
	}
	return ItemID(s), nil
}

// ItemType - тип записи, значения совпадают с контрактом gRPC и хранятся в базе.
type ItemType int16

const (
	// ItemLogin - логин и пароль.
	ItemLogin ItemType = 1
	// ItemText - произвольный текст.
	ItemText ItemType = 2
	// ItemFile - файл.
	ItemFile ItemType = 3
	// ItemCard - банковская карта.
	ItemCard ItemType = 4
	// ItemOTP - секрет одноразовых кодов.
	ItemOTP ItemType = 5
)

// Valid сообщает, что тип входит в список известных типов.
func (t ItemType) Valid() bool {
	return t >= ItemLogin && t <= ItemOTP
}

// Item - запись владельца, содержимое которой сервер не видит.
type Item struct {
	// ID - id записи.
	ID ItemID
	// UserID - владелец записи.
	UserID UserID
	// Type - тип записи.
	Type ItemType
	// Data - шифротекст записи.
	Data []byte
	// Version - версия записи, начинается с 1.
	Version int64
	// FileSize - размер шифротекста файла у записи типа ItemFile, у остальных 0.
	FileSize int64
	// UpdatedAt - время последней правки.
	UpdatedAt time.Time
}
