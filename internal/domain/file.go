package domain

import "errors"

const (
	// MinChunk - длина пустого последнего куска: только тег шифрования.
	MinChunk = 16
	// MaxChunk - длина полного куска: 64 КиБ открытого текста и 16 байт тега.
	MaxChunk = 64<<10 + MinChunk
)

// ErrTooLarge - размер файла больше предела сервера или объявленного размера.
var ErrTooLarge = errors.New("размер больше допустимого")

// FileHeader - заголовок загрузки файла.
type FileHeader struct {
	// ID - id записи файла.
	ID ItemID
	// Data - зашифрованные метаданные файла.
	Data []byte
	// Size - объявленный размер шифротекста всех кусков.
	Size int64
	// Expected - версия заменяемого файла, 0 значит новый файл.
	Expected int64
}

// NewFileHeader проверяет поля заголовка загрузки, hasExpected сообщает, что версия задана.
func NewFileHeader(id string, data []byte, size int64, hasExpected bool, expected int64) (FileHeader, error) {
	itemID, err := ParseItemID(id)
	if err != nil {
		return FileHeader{}, err
	}
	if len(data) == 0 || len(data) > MaxItemData {
		return FileHeader{}, Invalidf("метаданные файла должны быть от 1 до %d байт", MaxItemData)
	}
	if size < MinChunk {
		return FileHeader{}, Invalidf("размер файла меньше %d байт", MinChunk)
	}
	if hasExpected && expected < 1 {
		return FileHeader{}, Invalidf("ожидаемая версия файла меньше 1")
	}
	if !hasExpected {
		expected = 0
	}
	return FileHeader{ID: itemID, Data: data, Size: size, Expected: expected}, nil
}

// FilePart - часть скачивания: первой идёт запись файла, затем куски по порядку.
type FilePart struct {
	// Item - запись файла, заполнена только в первой части.
	Item *Item
	// Chunk - кусок шифротекста.
	Chunk []byte
}
