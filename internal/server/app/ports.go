package app

import (
	"context"
	"iter"
	"time"

	"github.com/mgfan1/gophkeeper/internal/domain"
)

// Users - хранилище пользователей.
type Users interface {
	// CreateUser сохраняет пользователя, занятый логин даёт domain.ErrAlreadyExists.
	CreateUser(ctx context.Context, user domain.User) error
	// UserByLogin возвращает пользователя по логину, неизвестный логин даёт domain.ErrNotFound.
	UserByLogin(ctx context.Context, login string) (domain.User, error)
}

// Items - хранилище записей владельцев.
type Items interface {
	// CreateItem сохраняет новую запись с версией 1, повтор с теми же данными тоже возвращает 1.
	CreateItem(ctx context.Context, item domain.Item) (int64, error)
	// UpdateItem заменяет данные записи версии expected и возвращает новую версию.
	UpdateItem(ctx context.Context, item domain.Item, expected int64) (int64, error)
	// DeleteItem удаляет запись версии expected.
	DeleteItem(ctx context.Context, userID domain.UserID, id domain.ItemID, expected int64) error
	// Item возвращает запись владельца по id.
	Item(ctx context.Context, userID domain.UserID, id domain.ItemID) (domain.Item, error)
	// Items отдаёт записи владельца от последних изменённых, тип 0 значит все типы.
	Items(ctx context.Context, userID domain.UserID, typ domain.ItemType) iter.Seq2[domain.Item, error]
}

// Files - хранилище файлов.
type Files interface {
	// SaveFile сохраняет файл и куски из next одной транзакцией, expected 0 значит новый файл.
	SaveFile(ctx context.Context, item domain.Item, expected int64, next func() ([]byte, error)) (int64, error)
	// FileParts отдаёт запись файла, затем его куски одной версии.
	FileParts(ctx context.Context, userID domain.UserID, id domain.ItemID) iter.Seq2[domain.FilePart, error]
}

// Hasher - хеширование и сверка ключа входа.
type Hasher interface {
	// Hash возвращает хеш ключа входа.
	Hash(ctx context.Context, key []byte) ([]byte, error)
	// Compare сверяет ключ с хешем, несовпадение даёт domain.ErrBadCredentials.
	Compare(ctx context.Context, hash, key []byte) error
	// CompareDummy сверяет ключ с фиктивным хешем и даёт domain.ErrBadCredentials.
	CompareDummy(ctx context.Context, key []byte) error
}

// Tokens - выдача токенов сессии.
type Tokens interface {
	// Issue выдаёт токен пользователя userID, отсчёт срока идёт от now.
	Issue(userID domain.UserID, now time.Time) (domain.Token, error)
}

// Clock - источник текущего времени.
type Clock interface {
	// Now возвращает текущее время.
	Now() time.Time
}
