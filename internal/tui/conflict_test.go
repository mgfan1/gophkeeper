package tui

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

func renamed(name string) any {
	return mock.MatchedBy(func(r vault.Record) bool { return r.Name == name })
}

func (h *harness) staleSave(t *testing.T) Model {
	t.Helper()

	m := h.loggedIn(loginItem(idA, "почта", 3))
	h.client.EXPECT().UpdateRecord(mock.Anything, mock.Anything, idA, int64(3), renamed("почта-2")).
		Return(0, client.ErrConflict).Once()

	m, _ = press(t, m, "enter", "e", "-2")
	m, cmd := press(t, m, "ctrl+s")
	m = settle(t, m, cmd)
	require.Equal(t, screenConflict, m.screen, m.View())
	return m
}

func TestSaveStaleVersion(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	m := h.staleSave(t)

	view := m.View()
	assert.Contains(t, view, "запись изменили на другом устройстве")
	assert.Contains(t, view, "r перечитать запись")
	assert.Contains(t, view, "o перенести свои правки")
	assert.Contains(t, view, "esc отменить")
}

func TestConflictReread(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	m := h.staleSave(t)
	fresh := loginItem(idA, "почта с телефона", 4)
	h.client.EXPECT().GetRecord(mock.Anything, mock.Anything, idA).Return(fresh, nil).Once()

	m, cmd := press(t, m, "r")
	m = settle(t, m, cmd)

	require.Equal(t, screenForm, m.screen)
	assert.Contains(t, m.View(), "версия 4")
	assert.Equal(t, "почта с телефона", m.form.value("name"), "правки владельца отброшены")
	assert.Equal(t, int64(4), m.form.version)
}

func phoneVersion() client.Item {
	fresh := loginItem(idA, "почта с телефона", 4)
	fresh.Record.Login.Password = "new-pass-from-phone"
	return fresh
}

func mergedSave() any {
	return mock.MatchedBy(func(r vault.Record) bool {
		return r.Name == "почта-2" && r.Login.Password == "new-pass-from-phone" && r.Login.Username == "alice"
	})
}

func TestConflictOverlay(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	m := h.staleSave(t)
	h.client.EXPECT().GetRecord(mock.Anything, mock.Anything, idA).Return(phoneVersion(), nil).Once()
	h.client.EXPECT().UpdateRecord(mock.Anything, mock.Anything, idA, int64(4), mergedSave()).Return(5, nil).Once()
	h.expectList(loginItem(idA, "почта-2", 5))

	m, cmd := press(t, m, "o")
	m = settle(t, m, cmd)
	require.Equal(t, screenForm, m.screen)
	view := m.View()
	assert.Contains(t, view, "версия 4")
	assert.Contains(t, view, "ваши правки перенесены на версию 4")
	assert.Equal(t, "почта-2", m.form.value("name"), "своя правка переносится")
	assert.Equal(t, "new-pass-from-phone", m.form.value("password"), "правка с другого устройства остаётся")

	m, cmd = press(t, m, "ctrl+s")
	m = settle(t, m, cmd)

	assert.Equal(t, screenList, m.screen)
	assert.Contains(t, m.View(), "почта-2")
}

func TestConflictCancel(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	m := h.staleSave(t)
	h.expectList(loginItem(idA, "почта с телефона", 4))

	m, cmd := press(t, m, "esc")
	m = settle(t, m, cmd)

	assert.Equal(t, screenList, m.screen)
	assert.Nil(t, m.form)
	assert.Contains(t, m.View(), "почта с телефона")
}

func (h *harness) staleDelete(t *testing.T) Model {
	t.Helper()

	m := h.loggedIn(loginItem(idA, "почта", 2))
	h.client.EXPECT().DeleteRecord(mock.Anything, idA, int64(2)).Return(client.ErrConflict).Once()
	h.client.EXPECT().GetRecord(mock.Anything, mock.Anything, idA).Return(loginItem(idA, "почта", 3), nil).Once()

	m, _ = press(t, m, "d")
	m, cmd := press(t, m, "y")
	m = settle(t, m, cmd)
	require.Equal(t, screenConflict, m.screen)
	assert.Contains(t, m.View(), "r показать новую версию без удаления")
	return m
}

func TestConflictOnDelete(t *testing.T) {
	t.Parallel()

	t.Run("удалить новую версию", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		m := h.staleDelete(t)
		h.client.EXPECT().DeleteRecord(mock.Anything, idA, int64(3)).Return(nil).Once()

		m, cmd := press(t, m, "o")
		m = settle(t, m, cmd)
		assert.Contains(t, m.View(), "удалить версию 3? y/n")
		m, cmd = press(t, m, "y")
		m = settle(t, m, cmd)

		assert.Equal(t, screenList, m.screen)
		assert.NotContains(t, m.View(), "почта")
	})

	t.Run("показать новую версию", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		m := h.staleDelete(t)

		m, cmd := press(t, m, "r")
		m = settle(t, m, cmd)

		assert.Equal(t, screenView, m.screen)
		assert.Contains(t, m.View(), "версия: 3")
	})
}

func TestBusyOnSave(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	m := h.loggedIn(loginItem(idA, "почта", 3))
	h.client.EXPECT().UpdateRecord(mock.Anything, mock.Anything, idA, int64(3), renamed("почта-2")).
		Return(0, client.ErrBusy).Once()

	m, _ = press(t, m, "enter", "e", "-2")
	m, cmd := press(t, m, "ctrl+s")
	m = settle(t, m, cmd)

	assert.Equal(t, screenForm, m.screen)
	view := m.View()
	assert.Contains(t, view, "запись сейчас меняется на другом устройстве, повторите позже")
	assert.NotContains(t, view, "перенести свои правки")
	assert.Equal(t, "почта-2", m.form.value("name"), "правки владельца остаются в форме")
}

func TestPasswordAskedOnce(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	m := h.loggedIn(loginItem(idA, "почта", 1), cardItem(idC))
	h.client.EXPECT().UpdateRecord(mock.Anything, mock.Anything, idA, int64(1), renamed("почта-2")).Return(2, nil).Once()
	h.expectList(loginItem(idA, "почта-2", 2), cardItem(idC))
	h.client.EXPECT().DeleteRecord(mock.Anything, idC, int64(1)).Return(nil).Once()

	m, _ = press(t, m, "enter", "e", "-2")
	m, cmd := press(t, m, "ctrl+s")
	m = settle(t, m, cmd)
	m, _ = press(t, m, "down", "d")
	m, cmd = press(t, m, "y")
	m = settle(t, m, cmd)

	assert.Equal(t, 1, h.derives)
	assert.Contains(t, m.View(), "почта-2")
	assert.NotContains(t, m.View(), "зарплатная")
}

func TestOverlayFailureKeepsForm(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	m := h.staleSave(t)
	h.client.EXPECT().GetRecord(mock.Anything, mock.Anything, idA).Return(phoneVersion(), nil).Once()
	h.client.EXPECT().UpdateRecord(mock.Anything, mock.Anything, idA, int64(4), mergedSave()).
		Return(0, client.ErrUnavailable).Once()
	h.client.EXPECT().UpdateRecord(mock.Anything, mock.Anything, idA, int64(4), mergedSave()).Return(5, nil).Once()
	h.expectList(loginItem(idA, "почта-2", 5))

	m, cmd := press(t, m, "o")
	m = settle(t, m, cmd)
	m, cmd = press(t, m, "ctrl+s")
	m = settle(t, m, cmd)

	require.Equal(t, screenForm, m.screen, "сбой сохранения оставляет форму новой версии")
	assert.Contains(t, m.View(), "сервер недоступен")
	assert.Equal(t, int64(4), m.form.version)

	m, cmd = press(t, m, "ctrl+s")
	m = settle(t, m, cmd)
	assert.Equal(t, screenList, m.screen)
}

func TestRereadRefreshesList(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	m := h.staleDelete(t)
	h.client.EXPECT().DeleteRecord(mock.Anything, idA, int64(3)).Return(nil).Once()

	m, cmd := press(t, m, "r")
	m = settle(t, m, cmd)
	m, _ = press(t, m, "esc", "d")
	m, cmd = press(t, m, "y")
	m = settle(t, m, cmd)

	assert.Contains(t, m.View(), "запись удалена")
}
