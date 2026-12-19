package cli

import (
	"context"
	"io"
	"iter"

	"github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/crypto"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

// Client - вызовы сервера GophKeeper, которые нужны командам.
type Client interface {
	// SetToken задаёт токен сессии для следующих вызовов записей.
	SetToken(token string)
	// Register регистрирует владельца и возвращает токен.
	Register(ctx context.Context, login string, authKey []byte) (client.Grant, error)
	// Login входит по ключу входа и возвращает новый токен.
	Login(ctx context.Context, login string, authKey []byte) (client.Grant, error)
	// CreateRecord шифрует и сохраняет новую запись, id возвращается и при ошибке.
	CreateRecord(ctx context.Context, recordKey []byte, record vault.Record) (string, error)
	// UpdateRecord шифрует и заменяет запись версии expected, возвращает новую версию.
	UpdateRecord(ctx context.Context, recordKey []byte, id string, expected int64, record vault.Record) (int64, error)
	// DeleteRecord удаляет запись версии expected.
	DeleteRecord(ctx context.Context, id string, expected int64) error
	// GetRecord получает и открывает запись по полному id.
	GetRecord(ctx context.Context, recordKey []byte, id string) (client.Item, error)
	// ListRecords отдаёт записи владельца, тип "" значит все типы.
	ListRecords(ctx context.Context, recordKey []byte, typ vault.Type) iter.Seq2[client.Item, error]
	// UploadFile шифрует и загружает файл, возвращает id и версию, id и при ошибке.
	UploadFile(ctx context.Context, keys crypto.Keys, up client.FileUpload) (string, int64, error)
	// DownloadFile скачивает файл id и пишет расшифрованное содержимое в w.
	DownloadFile(ctx context.Context, keys crypto.Keys, id string, w io.Writer) (client.Item, error)
	// Close закрывает соединение с сервером.
	Close() error
}
