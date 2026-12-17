package cli

import (
	"context"
	"fmt"
	"iter"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/encoding/charmap"

	"github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/crypto"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

const (
	idA = "3f2a9c10-5b7e-4d21-9a0c-1e2f3a4b5c6d"
	idB = "3f2a0d44-8e1a-4c3b-b2d9-7a6f5e4d3c2b"
)

func (h *harness) expectCreate(keys crypto.Keys, got *vault.Record) {
	h.client.EXPECT().CreateRecord(mock.Anything, keys.RecordKey, mock.Anything).
		RunAndReturn(func(_ context.Context, _ []byte, record vault.Record) (string, error) {
			*got = record
			return idA, nil
		})
}

func writeFile(t *testing.T, name string, data []byte) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return path
}

func TestAddLogin(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	keys := h.loggedIn()
	var got vault.Record
	h.expectCreate(keys, &got)

	code := h.run(testPassword+"\nhunter22\n", "add", "login", "-name", "почта", "-username", "alice",
		"-url", "https://mail.example.com")

	require.Equal(t, 0, code, h.stderr.String())
	assert.Equal(t, idA+"\n", h.stdout.String())
	assert.Equal(t, vault.Record{
		Type: vault.TypeLogin, Name: "почта",
		Login: &vault.Login{Username: "alice", Password: "hunter22", URL: "https://mail.example.com"},
	}, got)
	assert.Contains(t, h.stderr.String(), "Пароль записи: ")
}

func TestAddText(t *testing.T) {
	t.Parallel()

	t.Run("текст после пароля из того же ввода", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys := h.loggedIn()
		var got vault.Record
		h.expectCreate(keys, &got)

		require.Equal(t, 0, h.run(testPassword+"\nсекретная заметка", "add", "text", "-name", "заметка"))
		assert.Equal(t, "секретная заметка", got.Text.Text)
	})

	t.Run("длинная строка без перевода строки", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys := h.loggedIn()
		var got vault.Record
		h.expectCreate(keys, &got)
		long := strings.Repeat("x", 60000)

		require.Equal(t, 0, h.run(testPassword+"\n"+long, "add", "text", "-name", "журнал"))
		assert.Equal(t, long, got.Text.Text)
	})

	t.Run("файл и заметка из stdin", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys := h.loggedIn()
		var got vault.Record
		h.expectCreate(keys, &got)
		in := writeFile(t, "note.txt", []byte("текст из файла"))

		require.Equal(t, 0, h.run(testPassword+"\nкоды\n", "add", "text", "-name", "x", "-in", in, "-note-file", "-"))
		assert.Equal(t, "текст из файла", got.Text.Text)
		assert.Equal(t, "коды\n", got.Note)
	})
}

func TestAddRejectsBeforePassword(t *testing.T) {
	t.Parallel()

	big := writeFile(t, "big.txt", []byte(strings.Repeat("x", 70<<10)))
	cp1251, err := charmap.Windows1251.NewEncoder().Bytes([]byte("заметка"))
	require.NoError(t, err)
	note1251 := writeFile(t, "note-1251.txt", cp1251)
	codes := writeFile(t, "codes.txt", []byte("1111\n2222\n"))

	tests := map[string]struct {
		args []string
		code int
		want string
	}{
		"нет названия":          {[]string{"add", "login"}, 2, "-name"},
		"нет срока карты":       {[]string{"add", "card", "-name", "зарплатная", "-holder", "IVAN PETROV"}, 2, "-expiry"},
		"неверный срок карты":   {[]string{"add", "card", "-name", "x", "-holder", "A", "-expiry", "13/29"}, 2, "срок карты не в формате MM/YY"},
		"флаг с паролем":        {[]string{"add", "login", "-name", "почта", "-password", "hunter22"}, 2, "-password"},
		"флаг с номером":        {[]string{"add", "card", "-name", "x", "-holder", "A", "-expiry", "12/29", "-number", "4111111111111111"}, 2, "-number"},
		"две заметки":           {[]string{"add", "login", "-name", "почта", "-note", "a", "-note-file", codes}, 2, "укажите только один из флагов -note и -note-file"},
		"заметка stdin без -in": {[]string{"add", "text", "-name", "x", "-note-file", "-"}, 2, "-note-file -"},
		"неизвестный тип":       {[]string{"add", "photo", "-name", "x"}, 2, "photo"},
		"нет типа":              {[]string{"add"}, 2, "укажите тип записи"},
		"лишний аргумент":       {[]string{"add", "login", "-name", "x", "extra"}, 2, "extra"},
		"большой файл":          {[]string{"add", "text", "-name", "журнал", "-in", big}, 1, "текст больше 60 КиБ"},
		"текст в CP1251":        {[]string{"add", "text", "-name", "заметка", "-in", note1251}, 1, "поле text не в UTF-8, двоичные данные сохраните командой gophkeeper add file"},
		"заметка в CP1251":      {[]string{"add", "login", "-name", "x", "-note-file", note1251}, 1, "поле note не в UTF-8"},
		"файла нет":             {[]string{"add", "text", "-name", "x", "-in", filepath.Join(t.TempDir(), "missing.txt")}, 1, "-in"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t)
			h.loggedIn()
			code := h.run(testPassword+"\n", tt.args...)

			assert.Equal(t, tt.code, code)
			assert.Contains(t, h.stderr.String(), tt.want)
			assert.NotContains(t, h.stderr.String(), "Мастер-пароль")
			assert.Empty(t, h.dials)
		})
	}
}

func TestAddCard(t *testing.T) {
	t.Parallel()

	t.Run("номер нечётной длины", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys := h.loggedIn()
		var got vault.Record
		h.expectCreate(keys, &got)

		code := h.run(testPassword+"\n3782 822463 10005\n\n", "add", "card", "-name", "x", "-holder", "A", "-expiry", "12/29")

		require.Equal(t, 0, code, h.stderr.String())
		assert.Equal(t, vault.Card{Number: "378282246310005", Holder: "A", Expiry: "12/29"}, *got.Card)
	})

	t.Run("номер с опечаткой", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()

		code := h.run(testPassword+"\n4111111111111112\n123\n", "add", "card", "-name", "x", "-holder", "A", "-expiry", "12/29")

		assert.Equal(t, 1, code)
		assert.Contains(t, h.stderr.String(), "номер карты не проходит проверку Луна")
		assert.NotContains(t, h.stderr.String(), "CVV")
	})

	t.Run("неверный CVV", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()

		code := h.run(testPassword+"\n4111111111111111\n12\n", "add", "card", "-name", "x", "-holder", "A", "-expiry", "12/29")

		assert.Equal(t, 1, code)
		assert.Contains(t, h.stderr.String(), "CVV должен состоять из 3 или 4 цифр")
	})
}

func TestAddSecretsAndSession(t *testing.T) {
	t.Parallel()

	t.Run("пароль записи в кодовой странице консоли", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		cp866, err := charmap.CodePage866.NewEncoder().String("Пароль-2026")
		require.NoError(t, err)

		assert.Equal(t, 1, h.run(testPassword+"\n"+cp866+"\n", "add", "login", "-name", "почта"))
		assert.Contains(t, h.stderr.String(), "поле password не в UTF-8, введите его в терминале")
	})

	t.Run("опечатка в мастер-пароле", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.openSession("token", testNow.Add(time.Hour))

		assert.Equal(t, 1, h.run("wrong password\nhunter22\n", "add", "login", "-name", "почта"))
		assert.Contains(t, h.stderr.String(), "неверный мастер-пароль")
		assert.NotContains(t, h.stderr.String(), "Пароль записи")
		assert.Empty(t, h.dials)
	})

	t.Run("сессия другого сервера", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.openSession("token", testNow.Add(time.Hour))

		assert.Equal(t, 1, h.run(testPassword+"\n", "-server", "vault.local:3200", "list"))
		assert.Contains(t, h.stderr.String(), "сессия открыта для сервера localhost:3200, выполните gophkeeper login")
		assert.Empty(t, h.dials)
	})

	t.Run("таймаут при создании", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		h.client.EXPECT().CreateRecord(mock.Anything, mock.Anything, mock.Anything).Return(idA, client.ErrTimeout)

		assert.Equal(t, 1, h.run(testPassword+"\nhunter22\n", "add", "login", "-name", "почта"))
		assert.Contains(t, h.stderr.String(),
			"сервер не ответил вовремя, запись "+idA+" могла сохраниться: проверьте gophkeeper show "+idA)
	})

	t.Run("обрыв связи на повторе создания", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		h.client.EXPECT().CreateRecord(mock.Anything, mock.Anything, mock.Anything).
			Return(idA, fmt.Errorf("%w: connection reset", client.ErrUnavailable))

		assert.Equal(t, 1, h.run(testPassword+"\nhunter22\n", "add", "login", "-name", "почта"))
		assert.Contains(t, h.stderr.String(), "сервер недоступен: connection reset, запись "+idA+" могла сохраниться")
	})

	t.Run("заметка из файла", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys := h.loggedIn()
		var got vault.Record
		h.expectCreate(keys, &got)
		codes := writeFile(t, "codes.txt", []byte("1111\n2222\n"))

		require.Equal(t, 0, h.run(testPassword+"\nhunter22\n", "add", "login", "-name", "почта", "-note-file", codes))
		assert.Equal(t, "1111\n2222\n", got.Note)
		assert.Equal(t, idA+"\n", h.stdout.String())
	})
}

func TestRelogin(t *testing.T) {
	t.Parallel()

	t.Run("истёкшая сессия", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys := h.openSession("expired", testNow.Add(-time.Minute))
		h.client.EXPECT().Login(mock.Anything, "alice", keys.AuthKey).Return(testGrant, nil).Once()
		h.client.EXPECT().SetToken("new-token").Once()
		h.client.EXPECT().ListRecords(mock.Anything, keys.RecordKey, vault.Type("")).Return(itemsOf(nil, nil)).Once()

		require.Equal(t, 0, h.run(testPassword+"\n", "list"), h.stderr.String())
		sess, err := h.store().Load()
		require.NoError(t, err)
		assert.Equal(t, "new-token", sess.Token)
	})

	t.Run("токен отклонён сервером", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys := h.loggedIn()
		h.client.EXPECT().ListRecords(mock.Anything, keys.RecordKey, vault.Type("")).
			Return(itemsOf(nil, client.ErrSessionInvalid)).Once()
		h.client.EXPECT().Login(mock.Anything, "alice", keys.AuthKey).Return(testGrant, nil).Once()
		h.client.EXPECT().SetToken("new-token").Once()
		h.client.EXPECT().ListRecords(mock.Anything, keys.RecordKey, vault.Type("")).
			Return(itemsOf([]client.Item{loginItem(idA, "почта")}, nil)).Once()

		require.Equal(t, 0, h.run(testPassword+"\n", "list"), h.stderr.String())
		sess, err := h.store().Load()
		require.NoError(t, err)
		assert.Equal(t, "new-token", sess.Token)
	})

	t.Run("недействительный токен", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys := h.loggedIn()
		h.client.EXPECT().ListRecords(mock.Anything, keys.RecordKey, vault.Type("")).
			Return(itemsOf(nil, client.ErrSessionInvalid)).Twice()
		h.client.EXPECT().Login(mock.Anything, "alice", keys.AuthKey).Return(testGrant, nil).Once()
		h.client.EXPECT().SetToken("new-token").Once()

		assert.Equal(t, 1, h.run(testPassword+"\n", "list"))
		assert.Contains(t, h.stderr.String(), "сессия недействительна, выполните gophkeeper login")
	})
}

func TestList(t *testing.T) {
	t.Parallel()

	t.Run("список карт", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys := h.loggedIn()
		h.client.EXPECT().ListRecords(mock.Anything, keys.RecordKey, vault.TypeCard).
			Return(itemsOf([]client.Item{cardItem(idA)}, nil))

		require.Equal(t, 0, h.run(testPassword+"\n", "list", "-type", "card"))
		lines := strings.Split(strings.TrimSpace(h.stdout.String()), "\n")
		require.Len(t, lines, 2)
		assert.Equal(t, []string{"ID", "ТИП", "НАЗВАНИЕ", "ИЗМЕНЕНА"}, strings.Fields(lines[0]))
		assert.Equal(t, []string{"3f2a9c10", "card", "зарплатная"}, strings.Fields(lines[1])[:3])
		assert.Contains(t, lines[1], "2026-12-17 16:00")
	})

	t.Run("пустое хранилище", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		h.client.EXPECT().ListRecords(mock.Anything, mock.Anything, vault.Type("")).Return(itemsOf(nil, nil))

		require.Equal(t, 0, h.run(testPassword+"\n", "list"))
		assert.Empty(t, h.stdout.String())
		assert.Contains(t, h.stderr.String(), "записей нет")
	})

	t.Run("неизвестный тип", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		assert.Equal(t, 2, h.run("", "list", "-type", "photo"))
		assert.Contains(t, h.stderr.String(), "login, text, card")
	})

	t.Run("запись не расшифровалась", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		broken := client.Item{ID: idB, Type: vault.TypeLogin, UpdatedAt: testNow, Err: crypto.ErrDecrypt}
		h.client.EXPECT().ListRecords(mock.Anything, mock.Anything, vault.Type("")).
			Return(itemsOf([]client.Item{loginItem(idA, "почта"), broken, cardItem(vault.NewItemID())}, nil))

		assert.Equal(t, 1, h.run(testPassword+"\n", "list"))
		lines := strings.Split(strings.TrimSpace(h.stdout.String()), "\n")
		assert.Len(t, lines, 4)
		assert.Contains(t, h.stdout.String(), "<не расшифровано>")
		assert.Contains(t, h.stderr.String(), idB)
	})

	t.Run("управляющие символы в id", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		h.client.EXPECT().ListRecords(mock.Anything, mock.Anything, vault.Type("")).
			Return(itemsOf([]client.Item{loginItem(idA, "почта")}, client.ErrBadID))

		assert.Equal(t, 1, h.run(testPassword+"\n", "list"))
		assert.Contains(t, h.stderr.String(), "сервер вернул неверный id записи")
		assert.NotContains(t, h.stdout.String()+h.stderr.String(), "\x1b")
		assert.Empty(t, h.stdout.String())
	})
}

func TestShow(t *testing.T) {
	t.Parallel()

	items := []client.Item{cardItem(idA), loginItem(idB, "почта")}
	expectList := func(h *harness) {
		h.client.EXPECT().ListRecords(mock.Anything, mock.Anything, vault.Type("")).Return(itemsOf(items, nil))
	}

	t.Run("карта без -reveal", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		expectList(h)

		require.Equal(t, 0, h.run(testPassword+"\n", "show", "3F2A9"))
		assert.Contains(t, h.stdout.String(), "номер: **** 1111")
		assert.Contains(t, h.stdout.String(), "CVV: ********")
		assert.NotContains(t, h.stdout.String(), "4111111111111111")
		assert.Contains(t, h.stdout.String(), "id: "+idA)
	})

	t.Run("флаг до и после id", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		expectList(h)

		require.Equal(t, 0, h.run(testPassword+"\n", "show", "-reveal", "3f2a9"))
		before := h.stdout.String()
		require.Equal(t, 0, h.run(testPassword+"\n", "show", "3f2a9", "-reveal"))
		assert.Equal(t, before, h.stdout.String())
		assert.Contains(t, before, "номер: 4111111111111111")
		assert.Contains(t, before, "CVV: 123")
	})

	t.Run("управляющие символы экранируются", func(t *testing.T) {
		t.Parallel()

		trap := loginItem(idB, "\x1b[2Jловушка")
		trap.Record.Note = "строка\nвторая"
		h := newHarness(t)
		h.loggedIn()
		h.client.EXPECT().ListRecords(mock.Anything, mock.Anything, vault.Type("")).Return(itemsOf([]client.Item{trap}, nil))

		require.Equal(t, 0, h.run(testPassword+"\n", "show", idB[:6]))
		out := h.stdout.String()
		assert.NotContains(t, out, "\x1b")
		assert.Contains(t, out, `название: \x1b[2Jловушка`)
		assert.Contains(t, out, `заметка: строка\nвторая`)
	})

	t.Run("полный id заглавными", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		h.client.EXPECT().GetRecord(mock.Anything, mock.Anything, idB).Return(loginItem(idB, "почта"), nil)

		require.Equal(t, 0, h.run(testPassword+"\n", "show", strings.ToUpper(idB)))
		assert.Contains(t, h.stdout.String(), "пароль: ********")
		assert.Contains(t, h.stdout.String(), "логин: alice")
	})

	t.Run("неоднозначный префикс", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		expectList(h)

		assert.Equal(t, 1, h.run(testPassword+"\n", "show", "3f2a"))
		assert.Contains(t, h.stderr.String(), "префикс 3f2a подходит к нескольким записям")
		assert.Contains(t, h.stderr.String(), "3f2a9c10")
		assert.Contains(t, h.stderr.String(), "3f2a0d44")
	})

	t.Run("записи нет", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		expectList(h)

		assert.Equal(t, 1, h.run(testPassword+"\n", "show", "7777"))
		assert.Contains(t, h.stderr.String(), "запись не найдена")
	})

	t.Run("ошибки аргументов", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		assert.Equal(t, 2, h.run("", "show", "3f2"))
		assert.Contains(t, h.stderr.String(), "id короче 4 символов")
		assert.Equal(t, 2, h.run("", "show", "3f2a9", "-reveal", "7777"))
		assert.Contains(t, h.stderr.String(), `"7777"`)
		assert.Equal(t, 2, h.run("", "show"))
	})

	t.Run("текст целиком после пустой строки", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		text := client.Item{ID: idA, Type: vault.TypeText, Version: 1, UpdatedAt: testNow,
			Record: vault.Record{Type: vault.TypeText, Name: "заметка", Text: &vault.Text{Text: "строка 1\nстрока 2"}}}
		h.client.EXPECT().GetRecord(mock.Anything, mock.Anything, idA).Return(text, nil)

		require.Equal(t, 0, h.run(testPassword+"\n", "show", idA))
		assert.Contains(t, h.stdout.String(), "\n\nстрока 1\nстрока 2\n")
	})
}

func TestEdit(t *testing.T) {
	t.Parallel()

	t.Run("очистка заметки", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys := h.loggedIn()
		item := loginItem(idA, "почта")
		h.client.EXPECT().GetRecord(mock.Anything, keys.RecordKey, idA).Return(item, nil)
		want := item.Record
		want.Note = ""
		h.client.EXPECT().UpdateRecord(mock.Anything, keys.RecordKey, idA, int64(2), want).Return(3, nil)

		require.Equal(t, 0, h.run(testPassword+"\n", "edit", idA, "-note", ""), h.stderr.String())
		assert.Contains(t, h.stdout.String(), "версия 3")
	})

	t.Run("новый пароль записи", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys := h.loggedIn()
		item := loginItem(idA, "почта")
		h.client.EXPECT().GetRecord(mock.Anything, keys.RecordKey, idA).Return(item, nil)
		h.client.EXPECT().UpdateRecord(mock.Anything, keys.RecordKey, idA, int64(2), mock.MatchedBy(func(r vault.Record) bool {
			return r.Login.Password == "new-secret-1" && r.Login.Username == "bob" && r.Name == "почта"
		})).Return(3, nil)

		require.Equal(t, 0, h.run(testPassword+"\nnew-secret-1\n", "edit", "-new-secret", "-username", "bob", idA))
	})

	t.Run("новые номер и CVV карты", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		h.client.EXPECT().GetRecord(mock.Anything, mock.Anything, idA).Return(cardItem(idA), nil)
		h.client.EXPECT().UpdateRecord(mock.Anything, mock.Anything, idA, int64(1), mock.MatchedBy(func(r vault.Record) bool {
			return r.Card.Number == "378282246310005" && r.Card.CVV == "9876" && r.Card.Holder == "IVAN PETROV"
		})).Return(2, nil)

		require.Equal(t, 0, h.run(testPassword+"\n378282246310005\n9876\n", "edit", idA, "-new-secret"))
	})

	t.Run("конфликт при правке", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		h.client.EXPECT().GetRecord(mock.Anything, mock.Anything, idA).Return(loginItem(idA, "почта"), nil)
		h.client.EXPECT().UpdateRecord(mock.Anything, mock.Anything, idA, int64(2), mock.Anything).Return(0, client.ErrConflict)

		assert.Equal(t, 1, h.run(testPassword+"\n", "edit", idA, "-name", "новое"))
		assert.Contains(t, h.stderr.String(), "запись изменили на другом устройстве, повторите команду")
	})

	t.Run("флаг чужого типа", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		h.client.EXPECT().GetRecord(mock.Anything, mock.Anything, idA).Return(loginItem(idA, "почта"), nil)

		assert.Equal(t, 1, h.run(testPassword+"\n", "edit", idA, "-holder", "IVAN PETROV"))
		assert.Contains(t, h.stderr.String(), "флаг -holder не подходит к записи типа login")
	})

	t.Run("новый текст из файла", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		text := client.Item{ID: idA, Type: vault.TypeText, Version: 4, UpdatedAt: testNow,
			Record: vault.Record{Type: vault.TypeText, Name: "заметка", Text: &vault.Text{Text: "старый"}}}
		h.client.EXPECT().GetRecord(mock.Anything, mock.Anything, idA).Return(text, nil)
		h.client.EXPECT().UpdateRecord(mock.Anything, mock.Anything, idA, int64(4), mock.MatchedBy(func(r vault.Record) bool {
			return r.Text.Text == "новый"
		})).Return(5, nil)

		require.Equal(t, 0, h.run(testPassword+"\n", "edit", idA, "-in", writeFile(t, "new.txt", []byte("новый"))))
	})

	t.Run("нечего менять", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		assert.Equal(t, 2, h.run("", "edit", idA))
		assert.Contains(t, h.stderr.String(), "нечего менять: укажите флаги или -new-secret")
	})
}

func TestDelete(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.loggedIn()
	h.client.EXPECT().ListRecords(mock.Anything, mock.Anything, vault.Type("")).
		Return(itemsOf([]client.Item{loginItem(idA, "почта"), cardItem(vault.NewItemID())}, nil))
	h.client.EXPECT().DeleteRecord(mock.Anything, idA, int64(2)).Return(nil)

	require.Equal(t, 0, h.run(testPassword+"\n", "delete", "3f2a9"), h.stderr.String())
	assert.Equal(t, "запись 3f2a9c10 удалена\n", h.stdout.String())
}

func TestCanceledCall(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.loggedIn()
	ctx, cancel := context.WithCancel(t.Context())
	h.client.EXPECT().ListRecords(mock.Anything, mock.Anything, vault.Type("")).
		RunAndReturn(func(ctx context.Context, _ []byte, _ vault.Type) iter.Seq2[client.Item, error] {
			return func(yield func(client.Item, error) bool) {
				cancel()
				<-ctx.Done()
				yield(client.Item{}, client.ErrCanceled)
			}
		})

	assert.Equal(t, 1, h.runCtx(ctx, testPassword+"\n", "list"))
	assert.Contains(t, h.stderr.String(), "запрос отменён")
}

func TestCanceledPasswordPrompt(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.loggedIn()
	reading := make(chan struct{})
	restored := false
	h.term = &terminal{
		readPassword: func() ([]byte, error) {
			close(reading)
			select {}
		},
		saveState: func() (func(), error) { return func() { restored = true }, nil },
	}
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		<-reading
		cancel()
	}()

	code := h.runCtx(ctx, "", "list")

	assert.Equal(t, 1, code)
	assert.Contains(t, h.stderr.String(), "запрос отменён")
	assert.True(t, restored)
	assert.Empty(t, h.dials)
}

func TestAddArguments(t *testing.T) {
	t.Parallel()

	t.Run("справка add", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		for _, flagName := range []string{"-h", "--help"} {
			require.Equal(t, 0, h.run("", "add", flagName), h.stderr.String())
			assert.True(t, strings.HasPrefix(h.stdout.String(), "Использование: gophkeeper add"), h.stdout.String())
		}
	})

	t.Run("флаги до типа записи", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys := h.loggedIn()
		var got vault.Record
		h.expectCreate(keys, &got)

		require.Equal(t, 0, h.run(testPassword+"\nhunter22\n", "add", "-name", "почта", "login", "-username", "alice"),
			h.stderr.String())
		assert.Equal(t, "почта", got.Name)
		assert.Equal(t, "alice", got.Login.Username)
	})

	t.Run("флаг другого типа", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		assert.Equal(t, 2, h.run("", "add", "login", "-name", "почта", "-holder", "IVAN"))
		assert.NotContains(t, h.stderr.String(), "Мастер-пароль")
	})

	t.Run("второй тип записи", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		assert.Equal(t, 2, h.run("", "add", "login", "card", "-name", "почта"))
		assert.Contains(t, h.stderr.String(), `лишний аргумент "card"`)
	})
}

func TestAddTextLimits(t *testing.T) {
	t.Parallel()

	cp1251, err := charmap.Windows1251.NewEncoder().String("заметка")
	require.NoError(t, err)

	t.Run("ровно 60 КиБ", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys := h.loggedIn()
		var got vault.Record
		h.expectCreate(keys, &got)

		require.Equal(t, 0, h.run(testPassword+"\n"+strings.Repeat("x", 61440), "add", "text", "-name", "x"))
		assert.Len(t, got.Text.Text, 61440)
	})

	tests := []struct {
		name  string
		stdin string
		args  []string
		want  string
	}{
		{
			name: "на байт больше 60 КиБ", stdin: testPassword + "\n" + strings.Repeat("x", 61441),
			args: []string{"add", "text", "-name", "x"}, want: "текст больше 60 КиБ",
		},
		{
			name: "текст из stdin не в UTF-8", stdin: testPassword + "\n" + cp1251,
			args: []string{"add", "text", "-name", "x"},
			want: "поле text не в UTF-8, двоичные данные сохраните командой gophkeeper add file",
		},
		{
			name: "заметка из stdin не в UTF-8", stdin: testPassword + "\nhunter22\n" + cp1251,
			args: []string{"add", "login", "-name", "x", "-note-file", "-"}, want: "поле note не в UTF-8",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t)
			h.loggedIn()
			assert.Equal(t, 1, h.run(tt.stdin, tt.args...))
			assert.Contains(t, h.stderr.String(), tt.want)
		})
	}
}

func TestEditArguments(t *testing.T) {
	t.Parallel()

	t.Run("текст и заметка из stdin сразу", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		assert.Equal(t, 2, h.run(testPassword+"\nновый текст\n", "edit", idA, "-in", "-", "-note-file", "-"))
		assert.Contains(t, h.stderr.String(), "stdin занят текстом записи")
		assert.NotContains(t, h.stderr.String(), "Мастер-пароль")
	})

	t.Run("пустое название", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		assert.Equal(t, 2, h.run(testPassword+"\n", "edit", idA, "-name", ""))
		assert.Contains(t, h.stderr.String(), "укажите непустое -name")
	})

	t.Run("пустой -in читает stdin", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		text := client.Item{ID: idA, Type: vault.TypeText, Version: 4, UpdatedAt: testNow,
			Record: vault.Record{Type: vault.TypeText, Name: "заметка", Note: "оставить", Text: &vault.Text{Text: "старый"}}}
		h.client.EXPECT().GetRecord(mock.Anything, mock.Anything, idA).Return(text, nil)
		h.client.EXPECT().UpdateRecord(mock.Anything, mock.Anything, idA, int64(4), mock.MatchedBy(func(r vault.Record) bool {
			return r.Text.Text == "новый из stdin" && r.Note == "оставить"
		})).Return(5, nil)

		require.Equal(t, 0, h.run(testPassword+"\nновый из stdin", "edit", idA, "-in", ""), h.stderr.String())
	})
}

func TestDeleteBrokenRecord(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.loggedIn()
	broken := client.Item{ID: idA, Type: vault.TypeLogin, Version: 3, Err: crypto.ErrDecrypt}
	h.client.EXPECT().GetRecord(mock.Anything, mock.Anything, idA).Return(broken, crypto.ErrDecrypt)
	h.client.EXPECT().DeleteRecord(mock.Anything, idA, int64(3)).Return(nil)

	require.Equal(t, 0, h.run(testPassword+"\n", "delete", idA), h.stderr.String())
	assert.Equal(t, "запись 3f2a9c10 удалена\n", h.stdout.String())
}

func TestReloginLimits(t *testing.T) {
	t.Parallel()

	t.Run("истёкшая сессия и отказ нового токена", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys := h.openSession("expired", testNow.Add(-time.Minute))
		h.client.EXPECT().Login(mock.Anything, "alice", keys.AuthKey).Return(testGrant, nil).Once()
		h.client.EXPECT().SetToken("new-token").Once()
		h.client.EXPECT().ListRecords(mock.Anything, keys.RecordKey, vault.Type("")).
			Return(itemsOf(nil, client.ErrSessionInvalid)).Once()

		assert.Equal(t, 1, h.run(testPassword+"\n", "list"))
		assert.Contains(t, h.stderr.String(), "сессия недействительна, выполните gophkeeper login")
	})

	t.Run("срок истёк во время ввода секретов", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys := h.openSession("token", testNow.Add(time.Minute))
		h.client.EXPECT().SetToken("token").Once()
		prompts := 0
		h.term = &terminal{
			readPassword: func() ([]byte, error) {
				prompts++
				if prompts == 2 {
					h.now = testNow.Add(2 * time.Minute)
					return []byte("hunter22"), nil
				}
				return []byte(testPassword), nil
			},
			saveState: func() (func(), error) { return func() {}, nil },
		}
		h.client.EXPECT().Login(mock.Anything, "alice", keys.AuthKey).Return(testGrant, nil).Once()
		h.client.EXPECT().SetToken("new-token").Once()
		var got vault.Record
		h.expectCreate(keys, &got)

		require.Equal(t, 0, h.run("", "add", "login", "-name", "почта"), h.stderr.String())
		assert.Equal(t, "hunter22", got.Login.Password)
	})

	t.Run("вход заново не ответил", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys := h.loggedIn()
		h.client.EXPECT().CreateRecord(mock.Anything, keys.RecordKey, mock.Anything).
			Return(idA, client.ErrSessionInvalid).Once()
		h.client.EXPECT().Login(mock.Anything, "alice", keys.AuthKey).Return(client.Grant{}, client.ErrTimeout).Once()

		assert.Equal(t, 1, h.run(testPassword+"\nhunter22\n", "add", "login", "-name", "почта"))
		assert.Contains(t, h.stderr.String(), "сервер не ответил вовремя")
		assert.NotContains(t, h.stderr.String(), "могла сохраниться")
	})
}
