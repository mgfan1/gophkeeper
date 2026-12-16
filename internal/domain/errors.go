package domain

import (
	"errors"
	"fmt"
)

var (
	// ErrInvalidArgument - запрос не прошёл проверку ввода, подробности добавляются через %w.
	ErrInvalidArgument = errors.New("неверный запрос")
	// ErrNotFound - запрошенного объекта нет.
	ErrNotFound = errors.New("не найдено")
	// ErrAlreadyExists - объект с таким ключом уже есть.
	ErrAlreadyExists = errors.New("уже существует")
	// ErrOverloaded - сервер не дождался свободного слота для тяжёлого вычисления.
	ErrOverloaded = errors.New("сервер перегружен")
	// ErrUnauthenticated - вызов без проверенного пользователя.
	ErrUnauthenticated = errors.New("пользователь не определён")
	// ErrBadCredentials - неверный логин или ключ входа, обёрнута в ErrUnauthenticated.
	ErrBadCredentials = fmt.Errorf("%w: неверный логин или ключ входа", ErrUnauthenticated)
	// ErrConflict - версия записи не совпала с ожидаемой, правка не применена.
	ErrConflict = errors.New("конфликт версий")
	// ErrBusy - строку записи держит другая транзакция, обёрнута в ErrConflict.
	ErrBusy = fmt.Errorf("%w: запись занята другой транзакцией", ErrConflict)
)
