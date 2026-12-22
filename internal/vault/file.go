package vault

import (
	"errors"
	"fmt"
	"strings"
)

// FileSaltSize - размер соли загрузки файла.
const FileSaltSize = 16

// File - метаданные записи с файлом, само содержимое хранится кусками отдельно.
type File struct {
	// FileName - имя файла без каталогов.
	FileName string `json:"filename"`
	// Size - размер файла в байтах.
	Size int64 `json:"size"`
	// Salt - соль загрузки, из неё и id выводится ключ кусков.
	Salt []byte `json:"salt"`
}

// Validate проверяет имя, размер и соль файла.
func (f File) Validate() error {
	if err := CheckFileName(f.FileName); err != nil {
		return err
	}
	if f.Size < 0 {
		return errors.New("размер файла отрицательный")
	}
	if len(f.Salt) != FileSaltSize {
		return fmt.Errorf("соль файла %d байт, нужно %d", len(f.Salt), FileSaltSize)
	}
	return nil
}

// CheckFileName проверяет, что имя файла не пустое и не содержит каталогов.
func CheckFileName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("имя файла %q должно быть без каталогов", name)
	}
	return nil
}
