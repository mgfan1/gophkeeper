package certgen

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	// CAFile - имя файла сертификата CA.
	CAFile = "ca.pem"
	// ServerCertFile - имя файла сертификата сервера.
	ServerCertFile = "server.pem"
	// ServerKeyFile - имя файла ключа сервера.
	ServerKeyFile = "server-key.pem"
)

// ErrExists - один из файлов выпуска уже есть в каталоге.
var ErrExists = errors.New("файл уже существует")

// WriteFiles пишет сертификаты и ключ сервера в каталог dir и не трогает каталог, если там есть хоть один из файлов.
func (b *Bundle) WriteFiles(dir string) error {
	files := []struct {
		name string
		data []byte
		perm os.FileMode
	}{
		{CAFile, b.CACert, 0o644},
		{ServerCertFile, b.ServerCert, 0o644},
		{ServerKeyFile, b.ServerKey, 0o600},
	}
	for _, f := range files {
		path := filepath.Join(dir, f.name)
		if _, err := os.Lstat(path); err == nil {
			return fmt.Errorf("%s: %w", path, ErrExists)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("check %s: %w", path, err)
		}
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	for _, f := range files {
		if err := writeNew(filepath.Join(dir, f.name), f.data, f.perm); err != nil {
			return err
		}
	}
	return nil
}

func writeNew(path string, data []byte, perm os.FileMode) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm) //nolint:gosec // каталог задаёт флаг -out
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s: %w", path, ErrExists)
	}
	if err != nil {
		return fmt.Errorf("create %s: %w", path, err)
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close %s: %w", path, err)
	}
	return nil
}
