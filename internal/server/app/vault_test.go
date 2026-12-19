package app

import (
	"context"
	"iter"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/mgfan1/gophkeeper/internal/domain"
)

const testItemID = domain.ItemID("3f2504e0-4f89-41d3-9a0c-0305e82c3301")

func newTestVault(t *testing.T) (*Vault, *mockItems, *mockClock, context.Context, domain.UserID) {
	t.Helper()

	items, clock := newMockItems(t), newMockClock(t)
	userID := domain.NewUserID()
	return NewVault(items, nil, clock, testMaxFileSize), items, clock, domain.ContextWithUserID(t.Context(), userID), userID
}

func TestVaultCreateItem(t *testing.T) {
	t.Parallel()

	v, items, clock, ctx, userID := newTestVault(t)
	clock.EXPECT().Now().Return(testNow)
	want := domain.Item{
		ID: testItemID, UserID: userID, Type: domain.ItemCard, Data: []byte("data"), Version: 1, UpdatedAt: testNow,
	}
	items.EXPECT().CreateItem(mock.Anything, want).Return(1, nil)

	version, err := v.CreateItem(ctx, testItemID, domain.ItemCard, []byte("data"))

	require.NoError(t, err)
	assert.Equal(t, int64(1), version)
}

func TestVaultUpdateItem(t *testing.T) {
	t.Parallel()

	v, items, clock, ctx, userID := newTestVault(t)
	clock.EXPECT().Now().Return(testNow)
	want := domain.Item{ID: testItemID, UserID: userID, Data: []byte("new"), UpdatedAt: testNow}
	items.EXPECT().UpdateItem(mock.Anything, want, int64(3)).Return(0, domain.ErrConflict)

	_, err := v.UpdateItem(ctx, testItemID, 3, []byte("new"))

	require.ErrorIs(t, err, domain.ErrConflict)
}

func TestVaultDeleteAndGet(t *testing.T) {
	t.Parallel()

	v, items, _, ctx, userID := newTestVault(t)
	stored := domain.Item{ID: testItemID, UserID: userID, Version: 2}
	items.EXPECT().DeleteItem(mock.Anything, userID, testItemID, int64(2)).Return(errBroken)
	items.EXPECT().Item(mock.Anything, userID, testItemID).Return(stored, nil)

	err := v.DeleteItem(ctx, testItemID, 2)
	require.ErrorIs(t, err, errBroken)

	got, err := v.GetItem(ctx, testItemID)
	require.NoError(t, err)
	assert.Equal(t, stored, got)
}

func TestVaultListItems(t *testing.T) {
	t.Parallel()

	v, items, _, ctx, userID := newTestVault(t)
	stored := []domain.Item{{ID: testItemID, UserID: userID}, {ID: "second", UserID: userID}}
	items.EXPECT().Items(mock.Anything, userID, domain.ItemLogin).
		RunAndReturn(func(context.Context, domain.UserID, domain.ItemType) iter.Seq2[domain.Item, error] {
			return func(yield func(domain.Item, error) bool) {
				for _, item := range stored {
					if !yield(item, nil) {
						return
					}
				}
			}
		})

	var got []domain.Item
	for item, err := range v.ListItems(ctx, domain.ItemLogin) {
		require.NoError(t, err)
		got = append(got, item)
	}
	assert.Equal(t, stored, got)
}

func TestVaultWithoutOwner(t *testing.T) {
	t.Parallel()

	v, _, _, _, _ := newTestVault(t)
	ctx := t.Context()

	_, err := v.CreateItem(ctx, testItemID, domain.ItemLogin, []byte("x"))
	require.ErrorIs(t, err, domain.ErrUnauthenticated)
	_, err = v.UpdateItem(ctx, testItemID, 1, []byte("x"))
	require.ErrorIs(t, err, domain.ErrUnauthenticated)
	err = v.DeleteItem(ctx, testItemID, 1)
	require.ErrorIs(t, err, domain.ErrUnauthenticated)
	_, err = v.GetItem(ctx, testItemID)
	require.ErrorIs(t, err, domain.ErrUnauthenticated)

	var errs []error
	for _, err := range v.ListItems(ctx, 0) {
		errs = append(errs, err)
	}
	require.Len(t, errs, 1)
	require.ErrorIs(t, errs[0], domain.ErrUnauthenticated)
}
