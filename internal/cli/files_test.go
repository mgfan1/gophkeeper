package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/encoding/charmap"

	"github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/crypto"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

var testSalt = []byte("0123456789abcdef")

func fileItem(id string, version int64) client.Item {
	return client.Item{
		ID: id, Type: vault.TypeFile, Version: version, UpdatedAt: testNow,
		Record: vault.Record{
			Type: vault.TypeFile, Name: "отчёт", Note: "за декабрь",
			File: &vault.File{FileName: "report.pdf", Size: 200000, Salt: testSalt},
		},
	}
}

type uploaded struct {
	up      client.FileUpload
	content string
}

func (h *harness) expectUpload(keys crypto.Keys, got *uploaded, id string, version int64, err error) {
	h.client.EXPECT().UploadFile(mock.Anything, keys, mock.Anything).
		RunAndReturn(func(_ context.Context, _ crypto.Keys, up client.FileUpload) (string, int64, error) {
			b, readErr := io.ReadAll(up.Content)
			require.NoError(h.t, readErr)
			*got = uploaded{up: up, content: string(b)}
			if id == "" {
				id = up.ID
			}
			return id, version, err
		}).Once()
}

func TestAddFile(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	keys := h.loggedIn()
	path := writeFile(t, "report.pdf", []byte("содержимое отчёта"))
	var got uploaded
	h.expectUpload(keys, &got, idA, 1, nil)

	code := h.run(testPassword+"\n", "add", "file", "-name", "отчёт", "-path", path, "-note", "за декабрь")

	require.Equal(t, 0, code, h.stderr.String())
	assert.Equal(t, idA+"\n", h.stdout.String())
	assert.Equal(t, "содержимое отчёта", got.content)
	assert.Equal(t, int64(len("содержимое отчёта")), got.up.Size)
	assert.Empty(t, got.up.ID)
	assert.Zero(t, got.up.Expected)
	assert.Equal(t, vault.Record{
		Type: vault.TypeFile, Name: "отчёт", Note: "за декабрь", File: &vault.File{FileName: "report.pdf"},
	}, got.up.Record)
}

func TestAddFileRejects(t *testing.T) {
	t.Parallel()

	cp1251, err := charmap.Windows1251.NewEncoder().String("отчёт.pdf")
	require.NoError(t, err)
	tests := []struct {
		name     string
		args     []string
		wantCode int
		want     string
	}{
		{name: "нет пути", args: []string{"-name", "x"}, wantCode: 2, want: "укажите -path"},
		{name: "каталог вместо файла", args: []string{"-name", "x", "-path", "."}, wantCode: 1, want: "не обычный файл"},
		{name: "файла нет", args: []string{"-name", "x", "-path", "нет-такого.pdf"}, wantCode: 1, want: "-path"},
		{name: "имя файла не в UTF-8", args: []string{"-name", "x", "-path", cp1251}, wantCode: 2, want: "флаг -path не в UTF-8"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t)
			code := h.run(testPassword+"\n", append([]string{"add", "file"}, tt.args...)...)

			assert.Equal(t, tt.wantCode, code)
			assert.Contains(t, h.stderr.String(), tt.want)
			assert.NotContains(t, h.stderr.String(), "Мастер-пароль", "проверка до запроса мастер-пароля")
		})
	}
}

func TestAddFileUploadErrors(t *testing.T) {
	t.Parallel()

	t.Run("обрыв загрузки на клиенте", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys := h.loggedIn()
		var got uploaded
		h.expectUpload(keys, &got, idA, 0, fmt.Errorf("%w: %w", client.ErrUploadInterrupted, client.ErrUnavailable))

		assert.Equal(t, 1, h.run(testPassword+"\n", "add", "file", "-name", "x", "-path", writeFile(t, "a.bin", []byte("x"))))
		assert.Contains(t, h.stderr.String(), "загрузка прервалась: сервер недоступен")
		assert.Contains(t, h.stderr.String(), "файл "+idA+" мог сохраниться: проверьте gophkeeper show "+idA)
	})

	t.Run("сервер занят загрузками", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys := h.loggedIn()
		var got uploaded
		h.expectUpload(keys, &got, idA, 0, client.ErrTooManyUploads)

		assert.Equal(t, 1, h.run(testPassword+"\n", "add", "file", "-name", "x", "-path", writeFile(t, "a.bin", []byte("x"))))
		assert.Contains(t, h.stderr.String(), "слишком много одновременных загрузок, повторите позже")
		assert.NotContains(t, h.stderr.String(), "show")
	})

	t.Run("отказ токена при загрузке", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys := h.loggedIn()
		var got uploaded
		h.expectUpload(keys, &got, idA, 0, client.ErrSessionInvalid)
		h.client.EXPECT().Login(mock.Anything, "alice", keys.AuthKey).Return(client.Grant{}, client.ErrBadCredentials).Once()

		assert.Equal(t, 1, h.run(testPassword+"\n", "add", "file", "-name", "x", "-path", writeFile(t, "a.bin", []byte("x"))))
		assert.Contains(t, h.stderr.String(), "сессия недействительна")
		assert.NotContains(t, h.stderr.String(), "show")
	})

	t.Run("вход заново начинает загрузку сначала", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys := h.loggedIn()
		var first, second uploaded
		h.expectUpload(keys, &first, idA, 0, client.ErrSessionInvalid)
		h.client.EXPECT().Login(mock.Anything, "alice", keys.AuthKey).Return(testGrant, nil).Once()
		h.client.EXPECT().SetToken("new-token").Once()
		h.expectUpload(keys, &second, idB, 1, nil)

		require.Equal(t, 0, h.run(testPassword+"\n", "add", "file", "-name", "x",
			"-path", writeFile(t, "a.bin", []byte("всё содержимое"))), h.stderr.String())
		assert.Equal(t, "всё содержимое", second.content, "файл читается с начала")
		assert.Equal(t, idB+"\n", h.stdout.String())
	})
}

func TestEditFile(t *testing.T) {
	t.Parallel()

	t.Run("правка названия файла", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys := h.loggedIn()
		item := fileItem(idA, 1)
		h.client.EXPECT().GetRecord(mock.Anything, keys.RecordKey, idA).Return(item, nil)
		want := item.Record
		want.Name = "отчёт-2026"
		h.client.EXPECT().UpdateRecord(mock.Anything, keys.RecordKey, idA, int64(1), want).Return(2, nil)

		require.Equal(t, 0, h.run(testPassword+"\n", "edit", idA, "-name", "отчёт-2026"), h.stderr.String())
		assert.Contains(t, h.stdout.String(), "версия 2")
	})

	t.Run("замена содержимого", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys := h.loggedIn()
		h.client.EXPECT().GetRecord(mock.Anything, keys.RecordKey, idA).Return(fileItem(idA, 1), nil)
		var got uploaded
		h.expectUpload(keys, &got, idA, 2, nil)

		path := writeFile(t, "report-v2.pdf", []byte("вторая версия"))
		require.Equal(t, 0, h.run(testPassword+"\n", "edit", idA, "-path", path), h.stderr.String())
		assert.Contains(t, h.stdout.String(), "версия 2")
		assert.Equal(t, idA, got.up.ID)
		assert.Equal(t, int64(1), got.up.Expected)
		assert.Equal(t, "report-v2.pdf", got.up.Record.File.FileName)
		assert.Equal(t, "отчёт", got.up.Record.Name)
		assert.Equal(t, "вторая версия", got.content)
	})

	t.Run("конфликт при замене", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys := h.loggedIn()
		h.client.EXPECT().GetRecord(mock.Anything, keys.RecordKey, idA).Return(fileItem(idA, 1), nil)
		var got uploaded
		h.expectUpload(keys, &got, idA, 0, client.ErrConflict)

		assert.Equal(t, 1, h.run(testPassword+"\n", "edit", idA, "-path", writeFile(t, "v2.pdf", []byte("x"))))
		assert.Contains(t, h.stderr.String(), "запись изменили на другом устройстве, повторите команду")
	})

	t.Run("замена содержимого у записи не файла", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		h.client.EXPECT().GetRecord(mock.Anything, mock.Anything, idA).Return(loginItem(idA, "почта"), nil)

		assert.Equal(t, 1, h.run(testPassword+"\n", "edit", idA, "-path", writeFile(t, "report.pdf", []byte("x"))))
		assert.Contains(t, h.stderr.String(), "флаг -path не подходит к записи типа login")
	})
}

func outDir(t *testing.T) (dir, out string) {
	t.Helper()

	dir = t.TempDir()
	return dir, filepath.Join(dir, "copy.pdf")
}

func requireEmptyDir(t *testing.T, dir string) {
	t.Helper()

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, entries, "в каталоге -out остались файлы")
}

func (h *harness) expectDownload(keys crypto.Keys, content string, err error) {
	h.client.EXPECT().DownloadFile(mock.Anything, keys, idA, mock.Anything).
		RunAndReturn(func(_ context.Context, _ crypto.Keys, _ string, w io.Writer) (client.Item, error) {
			_, writeErr := io.WriteString(w, content)
			require.NoError(h.t, writeErr)
			return fileItem(idA, 1), err
		}).Once()
}

func TestDownload(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	keys := h.loggedIn()
	h.client.EXPECT().GetRecord(mock.Anything, keys.RecordKey, idA).Return(fileItem(idA, 1), nil)
	h.expectDownload(keys, "содержимое файла", nil)
	dir, out := outDir(t)

	require.Equal(t, 0, h.run(testPassword+"\n", "download", idA, "-out", out), h.stderr.String())

	got, err := os.ReadFile(filepath.Clean(out))
	require.NoError(t, err)
	assert.Equal(t, "содержимое файла", string(got))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1, "временный файл остался")
	if runtime.GOOS != "windows" {
		info, err := os.Stat(out)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
}

func TestDownloadFailures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want string
	}{
		{name: "обрыв посреди скачивания", err: fmt.Errorf("%w: connection reset", client.ErrUnavailable), want: "сервер недоступен"},
		{name: "стрим короче размера", err: client.ErrTruncated, want: "файл обрезан"},
		{name: "нет последнего куска", err: client.ErrCorrupted, want: "файл повреждён или обрезан"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t)
			keys := h.loggedIn()
			h.client.EXPECT().GetRecord(mock.Anything, keys.RecordKey, idA).Return(fileItem(idA, 1), nil)
			h.expectDownload(keys, "начало файла", tt.err)
			dir, out := outDir(t)

			assert.Equal(t, 1, h.run(testPassword+"\n", "download", idA, "-out", out))
			assert.Contains(t, h.stderr.String(), tt.want)
			requireEmptyDir(t, dir)
		})
	}

	t.Run("файл уже существует", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		_, out := outDir(t)
		require.NoError(t, os.WriteFile(out, []byte("прежний"), 0o600))

		assert.Equal(t, 1, h.run(testPassword+"\n", "download", idA, "-out", out))
		assert.NotContains(t, h.stderr.String(), "Мастер-пароль", "отказ до запроса к серверу")
		got, err := os.ReadFile(filepath.Clean(out))
		require.NoError(t, err)
		assert.Equal(t, "прежний", string(got))
	})

	t.Run("запись не файл", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		h.client.EXPECT().GetRecord(mock.Anything, mock.Anything, idA).Return(loginItem(idA, "почта"), nil)
		dir, out := outDir(t)

		assert.Equal(t, 1, h.run(testPassword+"\n", "download", idA, "-out", out))
		assert.Contains(t, h.stderr.String(), "скачать можно только запись типа file")
		requireEmptyDir(t, dir)
	})

	t.Run("неверный мастер-пароль", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		dir, out := outDir(t)

		assert.Equal(t, 1, h.run("не тот пароль\n", "download", idA, "-out", out))
		requireEmptyDir(t, dir)
	})

	t.Run("нет -out", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		assert.Equal(t, 2, h.run("", "download", idA))
		assert.Contains(t, h.stderr.String(), "укажите -out")
	})
}

func TestShowAndListFile(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	keys := h.loggedIn()
	h.client.EXPECT().GetRecord(mock.Anything, keys.RecordKey, idA).Return(fileItem(idA, 1), nil)
	h.client.EXPECT().ListRecords(mock.Anything, keys.RecordKey, vault.TypeFile).
		Return(itemsOf([]client.Item{fileItem(idA, 1)}, nil))

	require.Equal(t, 0, h.run(testPassword+"\n", "show", idA))
	assert.Contains(t, h.stdout.String(), "тип: file\n")
	assert.Contains(t, h.stdout.String(), "название: отчёт\n")
	assert.Contains(t, h.stdout.String(), "имя файла: report.pdf\n")
	assert.Contains(t, h.stdout.String(), "размер: 200000 байт\n")

	require.Equal(t, 0, h.run(testPassword+"\n", "list", "-type", "file"))
	lines := strings.Split(strings.TrimSpace(h.stdout.String()), "\n")
	require.Len(t, lines, 2)
	assert.Equal(t, []string{"3f2a9c10", "file", "отчёт"}, strings.Fields(lines[1])[:3])
}

func TestDownloadAfterRelogin(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	keys := h.loggedIn()
	h.client.EXPECT().GetRecord(mock.Anything, keys.RecordKey, idA).Return(fileItem(idA, 1), nil)
	h.expectDownload(keys, "начало", client.ErrSessionInvalid)
	h.client.EXPECT().Login(mock.Anything, "alice", keys.AuthKey).Return(testGrant, nil).Once()
	h.client.EXPECT().SetToken("new-token").Once()
	fresh := fileItem(idA, 2)
	fresh.Record.File.FileName = "report-v2.pdf"
	h.client.EXPECT().DownloadFile(mock.Anything, keys, idA, mock.Anything).
		RunAndReturn(func(_ context.Context, _ crypto.Keys, _ string, w io.Writer) (client.Item, error) {
			_, err := io.WriteString(w, "весь файл")
			require.NoError(t, err)
			return fresh, nil
		}).Once()
	_, out := outDir(t)

	require.Equal(t, 0, h.run(testPassword+"\n", "download", idA, "-out", out), h.stderr.String())

	got, err := os.ReadFile(filepath.Clean(out))
	require.NoError(t, err)
	assert.Equal(t, "весь файл", string(got), "повтор пишет файл с начала")
	assert.Contains(t, h.stdout.String(), "файл report-v2.pdf сохранён")
}
