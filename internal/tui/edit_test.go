package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

func TestEditKeepsUntouchedValues(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	login := loginItem(idA, "почта", 3)
	login.Record.Note = "строка 1\nстрока 2"
	login.Record.Login.Password = "pa\tss"
	text := client.Item{
		ID: idB, Type: vault.TypeText, Version: 1, UpdatedAt: testNow,
		Record: vault.Record{Type: vault.TypeText, Name: "ключи", Text: &vault.Text{Text: "key:\tvalue\r\nnext"}},
	}
	m := h.loggedIn(login, text)
	h.client.EXPECT().UpdateRecord(mock.Anything, mock.Anything, idA, int64(3), mock.MatchedBy(func(r vault.Record) bool {
		return r.Name == "почта-2" && r.Note == "строка 1\nстрока 2" && r.Login.Password == "pa\tss"
	})).Return(4, nil).Once()
	h.client.EXPECT().UpdateRecord(mock.Anything, mock.Anything, idB, int64(1), mock.MatchedBy(func(r vault.Record) bool {
		return r.Name == "ключи-2" && r.Text.Text == "key:\tvalue\r\nnext"
	})).Return(2, nil).Once()
	h.expectList(login, text)
	h.expectList(login, text)

	m, _ = press(t, m, "enter", "e")
	assert.Contains(t, m.View(), "если его не трогать, оно сохранится как было")
	m, _ = press(t, m, "-2")
	m, cmd := press(t, m, "ctrl+s")
	m = settle(t, m, cmd)
	require.Equal(t, screenList, m.screen, m.View())

	m, _ = press(t, m, "down", "enter", "e", "-2")
	assert.Contains(t, m.View(), "если его не трогать, оно сохранится как было")
	m, cmd = press(t, m, "ctrl+s")
	m = settle(t, m, cmd)
	require.Equal(t, screenList, m.screen, m.View())
}

func TestFormLimits(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		keys  []string
		field string
		want  string
	}{
		{name: "ноль цифр", keys: []string{"a", "o", "почта", "tab", exampleKey, "tab", "tab", "tab"}, field: "digits"},
		{name: "нулевой период", keys: []string{"a", "o", "почта", "tab", exampleKey, "tab", "tab", "tab", "tab"}, field: "period"},
		{
			name: "текст больше 60 КиБ", keys: []string{"a", "t", "заметка", "tab", "tab", strings.Repeat("x", 61441)},
			field: "text", want: "текст больше 60 КиБ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t)
			m := h.loggedIn()
			m, _ = press(t, m, tt.keys...)
			if tt.field == "digits" || tt.field == "period" {
				in := &m.form.fields[m.form.focus].input
				in.SetValue("0")
			}
			m, cmd := press(t, m, "ctrl+s")

			assert.Nil(t, cmd)
			assert.Contains(t, m.form.errs, tt.field)
			if tt.want != "" {
				assert.Contains(t, m.View(), tt.want)
			}
		})
	}
}

func TestSecretFieldsWithoutEcho(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	m := h.loggedIn()

	card, _ := press(t, m, "a", "c", "карта", "tab", "4111111111111112", "tab", "IVAN", "tab", "12/29", "tab", "987")
	view := card.View()
	assert.NotContains(t, view, "4111111111111112")
	assert.NotContains(t, view, "987")
	card, _ = press(t, card, "ctrl+s")
	assert.Equal(t, "номер карты не проходит проверку Луна", card.form.errs["number"])

	code, _ := press(t, m, "a", "o", "почта", "tab", rfcKey)
	assert.NotContains(t, code.View(), rfcKey)
}

func TestModelKeepsNoPassword(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	m := h.loggedIn(loginItem(idA, "почта", 1))

	assert.NotContains(t, fmt.Sprintf("%#v", m.login), testPassword)
	assert.NotContains(t, fmt.Sprintf("%+v", m), testPassword)
	assert.Empty(t, m.login.err)
}
