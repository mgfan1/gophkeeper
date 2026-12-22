package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

type fileSource struct {
	path string
	name string
	size int64
}

func statFile(path string) (fileSource, error) {
	info, err := os.Stat(path)
	if err != nil {
		return fileSource{}, fmt.Errorf("-path: %w", err)
	}
	if !info.Mode().IsRegular() {
		return fileSource{}, fmt.Errorf("-path: %s не обычный файл", path)
	}
	name := filepath.Base(path)
	if err := vault.CheckFileName(name); err != nil {
		return fileSource{}, fmt.Errorf("-path: %w", err)
	}
	return fileSource{path: path, name: name, size: info.Size()}, nil
}

func (a *app) uploadFile(ctx context.Context, v *vaultSession, src fileSource, up client.FileUpload) (string, int64, error) {
	var id string
	var version int64
	err := v.do(ctx, func() error {
		f, err := os.Open(src.path)
		if err != nil {
			return fmt.Errorf("-path: %w", err)
		}
		defer func() { _ = f.Close() }()
		up.Content, up.Size = f, src.size
		id, version, err = v.client.UploadFile(ctx, v.keys, up)
		return err
	})
	if errors.Is(err, client.ErrUploadInterrupted) {
		return id, 0, fmt.Errorf("%w, файл %s мог сохраниться: проверьте gophkeeper show %s", err, id, id)
	}
	return id, version, err
}

func (a *app) downloadCommand() *command {
	return &command{
		name:    "download",
		args:    "<id>",
		summary: "сохраняет файл из записи типа file, существующий файл не перезаписывается",
		setup: func(fs *flag.FlagSet) action {
			out := fs.String("out", "", "куда сохранить файл")
			return func(ctx context.Context, args []string) error {
				id, err := idArg(args)
				if err != nil {
					return err
				}
				if *out == "" {
					return usageErrorf("укажите -out")
				}
				return a.download(ctx, id, *out)
			}
		},
	}
}

func (a *app) download(ctx context.Context, id, out string) (err error) {
	placeholder, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // путь задаёт владелец
	if err != nil {
		return fmt.Errorf("-out: %w", err)
	}
	if err := placeholder.Close(); err != nil {
		_ = os.Remove(out)
		return fmt.Errorf("-out: %w", err)
	}
	var tmp *os.File
	defer func() {
		if err == nil {
			return
		}
		if tmp != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
		_ = os.Remove(out)
	}()

	v, err := a.openVault(ctx)
	if err != nil {
		return err
	}
	defer v.close()
	item, err := v.find(ctx, id)
	if err != nil {
		return err
	}
	if item.Type != vault.TypeFile {
		return fmt.Errorf("запись %s типа %s, скачать можно только запись типа file", item.ID[:idPrefixLen], item.Type)
	}

	tmp, err = os.CreateTemp(filepath.Dir(out), ".gophkeeper-*")
	if err != nil {
		return fmt.Errorf("временный файл: %w", err)
	}
	var got client.Item
	err = v.do(ctx, func() (err error) {
		if err := tmp.Truncate(0); err != nil {
			return err
		}
		if _, err := tmp.Seek(0, io.SeekStart); err != nil {
			return err
		}
		got, err = v.client.DownloadFile(ctx, v.keys, item.ID, tmp)
		return err
	})
	if err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("временный файл: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("временный файл: %w", err)
	}
	if err := os.Rename(tmp.Name(), out); err != nil {
		return fmt.Errorf("-out: %w", err)
	}
	fmt.Fprintf(a.stdout, "файл %s сохранён в %s\n", vault.Line(got.Record.File.FileName), out)
	return nil
}
