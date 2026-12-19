package app

import (
	"context"
	"fmt"
	"iter"

	"github.com/mgfan1/gophkeeper/internal/domain"
)

// Vault - сценарии работы с записями владельца из контекста вызова.
type Vault struct {
	items       Items
	files       Files
	clock       Clock
	maxFileSize int64
}

// NewVault создаёт сценарии работы с записями и файлами не больше maxFileSize байт шифротекста.
func NewVault(items Items, files Files, clock Clock, maxFileSize int64) *Vault {
	return &Vault{items: items, files: files, clock: clock, maxFileSize: maxFileSize}
}

// CreateItem сохраняет новую запись владельца и возвращает её версию.
func (v *Vault) CreateItem(ctx context.Context, id domain.ItemID, typ domain.ItemType, data []byte) (int64, error) {
	userID, err := owner(ctx)
	if err != nil {
		return 0, fmt.Errorf("create item: %w", err)
	}
	item := domain.Item{ID: id, UserID: userID, Type: typ, Data: data, Version: 1, UpdatedAt: v.clock.Now()}
	version, err := v.items.CreateItem(ctx, item)
	if err != nil {
		return 0, fmt.Errorf("create item: %w", err)
	}
	return version, nil
}

// UpdateItem заменяет данные записи владельца версии expected и возвращает новую версию.
func (v *Vault) UpdateItem(ctx context.Context, id domain.ItemID, expected int64, data []byte) (int64, error) {
	userID, err := owner(ctx)
	if err != nil {
		return 0, fmt.Errorf("update item: %w", err)
	}
	item := domain.Item{ID: id, UserID: userID, Data: data, UpdatedAt: v.clock.Now()}
	version, err := v.items.UpdateItem(ctx, item, expected)
	if err != nil {
		return 0, fmt.Errorf("update item: %w", err)
	}
	return version, nil
}

// DeleteItem удаляет запись владельца версии expected.
func (v *Vault) DeleteItem(ctx context.Context, id domain.ItemID, expected int64) error {
	userID, err := owner(ctx)
	if err != nil {
		return fmt.Errorf("delete item: %w", err)
	}
	if err := v.items.DeleteItem(ctx, userID, id, expected); err != nil {
		return fmt.Errorf("delete item: %w", err)
	}
	return nil
}

// GetItem возвращает запись владельца по id.
func (v *Vault) GetItem(ctx context.Context, id domain.ItemID) (domain.Item, error) {
	userID, err := owner(ctx)
	if err != nil {
		return domain.Item{}, fmt.Errorf("get item: %w", err)
	}
	item, err := v.items.Item(ctx, userID, id)
	if err != nil {
		return domain.Item{}, fmt.Errorf("get item: %w", err)
	}
	return item, nil
}

// ListItems отдаёт записи владельца от последних изменённых, тип 0 значит все типы.
func (v *Vault) ListItems(ctx context.Context, typ domain.ItemType) iter.Seq2[domain.Item, error] {
	userID, err := owner(ctx)
	if err != nil {
		return func(yield func(domain.Item, error) bool) {
			yield(domain.Item{}, fmt.Errorf("list items: %w", err))
		}
	}
	return v.items.Items(ctx, userID, typ)
}

func owner(ctx context.Context) (domain.UserID, error) {
	userID, ok := domain.UserIDFromContext(ctx)
	if !ok {
		return "", domain.ErrUnauthenticated
	}
	return userID, nil
}
