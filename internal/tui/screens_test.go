package tui

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

func fileItem(id string) client.Item {
	return client.Item{
		ID: id, Type: vault.TypeFile, Version: 1, UpdatedAt: testNow,
		Record: vault.Record{
			Type: vault.TypeFile, Name: "отчёт",
			File: &vault.File{FileName: "report.pdf", Size: 2048, Salt: []byte("0123456789abcdef")},
		},
	}
}

func TestFilterByType(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	m := h.loggedIn(loginItem(idA, "почта", 1), loginItem(idB, "банк", 1), cardItem(idC))

	m, _ = press(t, m, "tab", "tab", "tab", "tab")

	assert.Equal(t, vault.TypeCard, filters[m.filter])
	view := m.View()
	assert.Contains(t, view, "фильтр card")
	assert.Contains(t, view, "зарплатная")
	assert.NotContains(t, view, "почта")
	assert.NotContains(t, view, "банк")
}

func TestNavigation(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	m := h.loggedIn(loginItem(idA, "почта", 1), loginItem(idB, "банк", 1))

	m, _ = press(t, m, "down", "enter")
	require.Equal(t, screenView, m.screen)
	assert.Contains(t, m.View(), "GophKeeper: банк")

	m, _ = press(t, m, "esc")
	assert.Equal(t, screenList, m.screen)
	assert.Equal(t, 1, m.cursor)
	assert.Contains(t, m.View(), "> 3f2a0d44")
}

func TestQuit(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	m := h.loggedIn(loginItem(idA, "почта", 1))

	_, cmd := press(t, m, "q")
	requireQuit(t, cmd)

	screens := map[string][]string{
		"вход":      nil,
		"список":    {},
		"просмотр":  {"enter"},
		"выбор":     {"a"},
		"форма":     {"a", "l", "моя почта"},
		"удаление":  {"d"},
		"просмотр2": {"enter", "r"},
	}
	for name, keys := range screens {
		model := m
		if keys == nil {
			model = New(h.deps(), nil)
		}
		model, _ = press(t, model, keys...)
		_, cmd := press(t, model, "ctrl+c")
		requireQuit(t, cmd)
		assert.NotEmpty(t, model.View(), name)
	}
}

func TestSecretsHidden(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	m := h.loggedIn(loginItem(idA, "почта", 1), cardItem(idB), otpItem(idC))

	tests := []struct {
		row    int
		hidden []string
		shown  []string
	}{
		{row: 0, hidden: []string{"s3cret-pass"}, shown: []string{"пароль: s3cret-pass"}},
		{row: 1, hidden: []string{"4111111111111111", "CVV: 123"}, shown: []string{"номер: 4111111111111111", "CVV: 123"}},
		{row: 2, hidden: []string{rfcKey}, shown: []string{"секрет: " + rfcKey}},
	}
	for _, tt := range tests {
		model := m
		model.cursor = tt.row
		model, _ = press(t, model, "enter")
		view := model.View()
		assert.Contains(t, view, mask)
		for _, s := range tt.hidden {
			assert.NotContains(t, view, s)
		}

		model, _ = press(t, model, "r")
		for _, s := range tt.shown {
			assert.Contains(t, model.View(), s)
		}

		model, _ = press(t, model, "esc", "enter")
		for _, s := range tt.hidden {
			assert.NotContains(t, model.View(), s, "показ сброшен при уходе")
		}
	}
	m.cursor = 1
	m, _ = press(t, m, "enter")
	assert.Contains(t, m.View(), "номер: **** 1111")
}

func TestOTPCodeTicks(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	m := h.loggedIn(otpItem(idA))
	h.now = time.Unix(1111111109, 0)

	m, cmd := press(t, m, "enter")
	require.NotNil(t, cmd)
	assert.Contains(t, m.View(), "код: 07081804, осталось 1 сек")

	h.now = time.Unix(1111111110, 0)
	m, cmd = step(t, m, tickMsg{id: m.tick})
	require.NotNil(t, cmd)
	assert.Contains(t, m.View(), "код: 14050471, осталось 30 сек")

	stale := m.tick
	m, _ = press(t, m, "esc")
	h.now = time.Unix(1111111140, 0)
	m, cmd = step(t, m, tickMsg{id: stale})
	assert.Nil(t, cmd, "после ухода с экрана тики не продолжаются")
	assert.Equal(t, "14050471", m.code)
}

func TestFileWithoutForm(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	m := h.loggedIn(fileItem(idA))

	m, _ = press(t, m, "enter")
	assert.Contains(t, m.View(), "имя файла: report.pdf")
	m, _ = press(t, m, "e")

	assert.Equal(t, screenView, m.screen)
	assert.Contains(t, m.View(), "gophkeeper edit "+idA+" -path <файл>")
	assert.Contains(t, m.View(), "gophkeeper download "+idA)
}

func TestSaveLogin(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	m := h.loggedIn(cardItem(idC))
	keys := h.keys()
	want := vault.Record{
		Type: vault.TypeLogin, Name: "почта",
		Login: &vault.Login{Username: "alice", Password: "hunter22", URL: "https://mail.example.com"},
	}
	h.client.EXPECT().CreateRecord(mock.Anything, keys.RecordKey, want).Return(idA, nil).Once()
	created := loginItem(idA, "почта", 1)
	h.expectList(created, cardItem(idC))

	m, _ = press(t, m, "a", "l", "почта", "tab", "alice", "tab", "hunter22", "tab", "https://mail.example.com")
	assert.NotContains(t, m.View(), "hunter22", "пароль вводится без эха")
	m, cmd := press(t, m, "ctrl+s")
	m = settle(t, m, cmd)

	assert.Equal(t, screenList, m.screen)
	assert.Equal(t, "запись сохранена", m.status)
	lines := strings.Split(m.View(), "\n")
	var rows []string
	for _, line := range lines {
		if strings.HasPrefix(line, "> ") || strings.HasPrefix(line, "  3") || strings.HasPrefix(line, "  7") {
			rows = append(rows, line)
		}
	}
	require.NotEmpty(t, rows)
	assert.Contains(t, rows[0], "почта", "новая запись первая")
}

func TestFormValidation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		keys []string
		want string
	}{
		{
			name: "неверный номер карты",
			keys: []string{"a", "c", "карта", "tab", "4111111111111112", "tab", "IVAN", "tab", "12/29", "tab", "123"},
			want: "проверку Луна",
		},
		{
			name: "неверный срок",
			keys: []string{"a", "c", "карта", "tab", "4111111111111111", "tab", "IVAN", "tab", "13/27", "tab", "123"},
			want: "срок карты не в формате MM/YY",
		},
		{name: "секрет не в base32", keys: []string{"a", "o", "почта", "tab", "JBSWY3DPEHPK3PX1"}, want: "секрет OTP не в base32"},
		{name: "пустое название", keys: []string{"a", "t"}, want: "укажите название"},
		{name: "лишняя цифра", keys: []string{"a", "o", "почта", "tab", "JBSWY3DPEHPK3PXP", "tab", "tab", "tab", "7"}, want: "6 или 8"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t)
			m := h.loggedIn()
			m, _ = press(t, m, tt.keys...)
			m, cmd := press(t, m, "ctrl+s")

			assert.Nil(t, cmd)
			assert.Equal(t, screenForm, m.screen)
			assert.Contains(t, m.View(), tt.want)
		})
	}
}

func TestSaveTextAndOTP(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	m := h.loggedIn()
	h.client.EXPECT().CreateRecord(mock.Anything, mock.Anything, vault.Record{
		Type: vault.TypeText, Name: "заметка", Text: &vault.Text{Text: "строка"},
	}).Return(idA, nil).Once()
	h.client.EXPECT().CreateRecord(mock.Anything, mock.Anything, vault.Record{
		Type: vault.TypeOTP, Name: "почта",
		OTP: &vault.OTP{Secret: exampleKey, Digits: 6, Period: 30, Algorithm: "SHA1"},
	}).Return(idB, nil).Once()
	h.expectList()
	h.expectList()

	m, _ = press(t, m, "a", "t", "заметка", "tab", "tab", "строка")
	m, cmd := press(t, m, "ctrl+s")
	m = settle(t, m, cmd)
	require.Equal(t, screenList, m.screen, m.View())

	m, _ = press(t, m, "a", "o", "почта", "tab", "jbsw y3dp ehpk 3pxp")
	m, cmd = press(t, m, "ctrl+s")
	m = settle(t, m, cmd)
	require.Equal(t, screenList, m.screen, m.View())
}

func TestDelete(t *testing.T) {
	t.Parallel()

	t.Run("подтверждение удаления", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		m := h.loggedIn(loginItem(idA, "почта", 2), cardItem(idC))
		h.client.EXPECT().DeleteRecord(mock.Anything, idA, int64(2)).Return(nil).Once()

		m, _ = press(t, m, "d")
		assert.Contains(t, m.View(), "Удалить запись почта? y/n")
		m, cmd := press(t, m, "y")
		m = settle(t, m, cmd)

		assert.Equal(t, screenList, m.screen)
		assert.NotContains(t, m.View(), "почта")
		assert.Contains(t, m.View(), "запись удалена")
	})

	t.Run("отмена удаления", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		m := h.loggedIn(loginItem(idA, "почта", 2))

		m, _ = press(t, m, "enter", "d", "n")
		assert.Equal(t, screenView, m.screen)
		m, _ = press(t, m, "esc", "d", "esc")
		assert.Equal(t, screenList, m.screen)
		assert.Contains(t, m.View(), "почта")
	})

	t.Run("запись уже удалена", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		m := h.loggedIn(loginItem(idA, "почта", 2))
		h.client.EXPECT().DeleteRecord(mock.Anything, idA, int64(2)).Return(client.ErrNotFound).Once()

		m, _ = press(t, m, "d")
		m, cmd := press(t, m, "y")
		m = settle(t, m, cmd)

		assert.Contains(t, m.View(), "запись уже удалена")
		assert.NotContains(t, m.View(), "почта")
	})

	t.Run("запись занята", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		m := h.loggedIn(loginItem(idA, "почта", 2))
		h.client.EXPECT().DeleteRecord(mock.Anything, idA, int64(2)).Return(client.ErrBusy).Once()

		m, _ = press(t, m, "d")
		m, cmd := press(t, m, "y")
		m = settle(t, m, cmd)

		assert.Equal(t, screenList, m.screen)
		assert.Contains(t, m.View(), "запись сейчас меняется на другом устройстве, повторите позже")
		assert.NotContains(t, m.View(), "перенести свои правки")
	})
}

func TestBrokenRecordInList(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	broken := client.Item{ID: idA, Type: vault.TypeLogin, Version: 1, UpdatedAt: testNow, Err: assert.AnError}
	m := h.loggedIn(broken)

	assert.Contains(t, m.View(), "<не расшифровано>")
	m, _ = press(t, m, "enter")
	assert.Equal(t, screenList, m.screen)
	assert.Contains(t, m.View(), "не расшифровалась")
	m, _ = press(t, m, "e")
	assert.Contains(t, m.View(), "можно только удалить")
}

func TestOTPTicksAfterCanceledDelete(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	m := h.loggedIn(otpItem(idA))
	h.now = time.Unix(1111111109, 0)

	m, _ = press(t, m, "enter", "d")
	h.now = time.Unix(1111111111, 0)
	m, cmd := press(t, m, "n")

	require.Equal(t, screenView, m.screen)
	require.NotNil(t, cmd, "тики снова идут")
	assert.Contains(t, m.View(), "код: 14050471")
}

func TestQuitOnScreensWithoutInput(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	m := h.loggedIn(loginItem(idA, "почта", 1))
	for name, keys := range map[string][]string{"выбор типа": {"a"}, "подтверждение": {"d"}} {
		model, _ := press(t, m, keys...)
		_, cmd := press(t, model, "q")
		requireQuit(t, cmd)
		assert.NotEmpty(t, name)
	}
	m.conflict, m.screen = &conflict{op: opSave, id: idA}, screenConflict
	_, cmd := press(t, m, "q")
	requireQuit(t, cmd)
}

func TestProgramExitsOnCtrlC(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	m := New(h.deps(), h.session(testServer))
	program := tea.NewProgram(m, tea.WithInput(strings.NewReader("\x03")), tea.WithOutput(io.Discard),
		tea.WithContext(t.Context()))

	_, err := program.Run()

	require.NoError(t, err)
}

func TestCreateTimeoutWarnsInsteadOfDuplicate(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	m := h.loggedIn()
	h.client.EXPECT().CreateRecord(mock.Anything, mock.Anything, mock.Anything).Return(idA, client.ErrTimeout).Once()
	h.expectList(loginItem(idA, "почта", 1))

	m, _ = press(t, m, "a", "l", "почта", "tab", "alice", "tab", "hunter22")
	m, cmd := press(t, m, "ctrl+s")
	m = settle(t, m, cmd)

	require.Equal(t, screenList, m.screen, "форма не остаётся для слепого повтора")
	assert.Nil(t, m.form)
	view := m.View()
	assert.Contains(t, view, "сервер не ответил вовремя")
	assert.Contains(t, view, "запись "+idA[:idPrefixLen]+" могла сохраниться")
}

func manyItems(n int) []client.Item {
	items := make([]client.Item, n)
	for i := range items {
		id := fmt.Sprintf("%08d-0000-4000-8000-000000000000", i)
		items[i] = loginItem(id, fmt.Sprintf("запись-%02d", i), 1)
	}
	return items
}

func TestLongListFitsTerminal(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	m := h.loggedIn(manyItems(40)...)
	m, _ = step(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})

	view := m.View()
	assert.LessOrEqual(t, strings.Count(view, "\n"), 24)
	assert.Contains(t, view, "GophKeeper: записи")
	assert.Contains(t, view, "> 00000000")
	assert.Contains(t, view, "записи 1-14 из 40")

	m, _ = press(t, m, slices.Repeat([]string{"down"}, 30)...)
	view = m.View()
	assert.LessOrEqual(t, strings.Count(view, "\n"), 24)
	assert.Contains(t, view, "> 00000030", "курсор всегда на экране")
	assert.NotContains(t, view, "00000000")
}

func TestLongTextScrolls(t *testing.T) {
	t.Parallel()

	lines := make([]string, 60)
	for i := range lines {
		lines[i] = fmt.Sprintf("строка %02d", i)
	}
	item := client.Item{
		ID: idB, Type: vault.TypeText, Version: 1, UpdatedAt: testNow,
		Record: vault.Record{Type: vault.TypeText, Name: "заметки", Text: &vault.Text{Text: strings.Join(lines, "\n")}},
	}
	h := newHarness(t)
	m := h.loggedIn(item)
	m, _ = step(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})

	m, _ = press(t, m, "enter")
	view := m.View()
	assert.LessOrEqual(t, strings.Count(view, "\n"), 24)
	assert.Contains(t, view, "GophKeeper: заметки")
	assert.Contains(t, view, "строка 00")

	m, _ = press(t, m, slices.Repeat([]string{"down"}, 50)...)
	view = m.View()
	assert.Contains(t, view, "выше ещё 50 строк")
	assert.Contains(t, view, "строка 50")
	assert.NotContains(t, view, "строка 49")
}

func TestControlCharsEscaped(t *testing.T) {
	t.Parallel()

	item := client.Item{
		ID: idB, Type: vault.TypeText, Version: 1, UpdatedAt: testNow,
		Record: vault.Record{Type: vault.TypeText, Name: "\x1b[2Jловушка", Text: &vault.Text{Text: "a\x1b]52;c;eA==\x07\nb"}},
	}
	h := newHarness(t)
	m := h.loggedIn(item)

	assert.NotContains(t, m.View(), "\x1b[2J")
	assert.Contains(t, m.View(), `\x1b[2Jловушка`)
	m, _ = press(t, m, "enter")
	view := m.View()
	assert.NotContains(t, view, "\x1b]52")
	assert.Contains(t, view, `a\x1b]52;c;eA==\x07`)
}
