package cli

import (
	"errors"
	"fmt"
	"text/tabwriter"

	"github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

const (
	timeLayout = "2006-01-02 15:04"
	mask       = "********"
)

func (a *app) printList(items []client.Item) error {
	w := tabwriter.NewWriter(a.stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tТИП\tНАЗВАНИЕ\tИЗМЕНЕНА")
	broken := 0
	for _, item := range items {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n",
			item.ID[:idPrefixLen], item.Type, itemName(item), item.UpdatedAt.In(a.deps.loc).Format(timeLayout))
		if item.Err != nil {
			broken++
			fmt.Fprintf(a.stderr, "запись %s не расшифровалась: %v\n", item.ID, item.Err)
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if broken > 0 {
		return errors.New("не все записи расшифровались")
	}
	return nil
}

func (a *app) printItem(item client.Item, reveal bool) {
	secret := func(s string) string {
		if reveal || s == "" {
			return vault.Line(s)
		}
		return mask
	}
	r := item.Record
	w := a.stdout
	fmt.Fprintf(w, "id: %s\n", item.ID)
	fmt.Fprintf(w, "тип: %s\n", item.Type)
	fmt.Fprintf(w, "название: %s\n", vault.Line(r.Name))
	fmt.Fprintf(w, "версия: %d\n", item.Version)
	fmt.Fprintf(w, "изменена: %s\n", item.UpdatedAt.In(a.deps.loc).Format(timeLayout))
	fmt.Fprintf(w, "заметка: %s\n", vault.Line(r.Note))
	switch {
	case r.Login != nil:
		fmt.Fprintf(w, "логин: %s\n", vault.Line(r.Login.Username))
		fmt.Fprintf(w, "пароль: %s\n", secret(r.Login.Password))
		fmt.Fprintf(w, "адрес: %s\n", vault.Line(r.Login.URL))
	case r.Card != nil:
		number := r.Card.Number
		if !reveal && len(number) > 4 {
			number = "**** " + number[len(number)-4:]
		}
		fmt.Fprintf(w, "номер: %s\n", vault.Line(number))
		fmt.Fprintf(w, "держатель: %s\n", vault.Line(r.Card.Holder))
		fmt.Fprintf(w, "срок: %s\n", vault.Line(r.Card.Expiry))
		fmt.Fprintf(w, "CVV: %s\n", secret(r.Card.CVV))
	case r.OTP != nil:
		params := r.OTP.Params()
		fmt.Fprintf(w, "издатель: %s\n", vault.Line(r.OTP.Issuer))
		fmt.Fprintf(w, "аккаунт: %s\n", vault.Line(r.OTP.Account))
		fmt.Fprintf(w, "цифр: %d\n", params.Digits)
		fmt.Fprintf(w, "период: %d сек\n", params.Period)
		fmt.Fprintf(w, "алгоритм: %s\n", params.Algorithm)
		fmt.Fprintf(w, "секрет: %s\n", secret(r.OTP.Secret))
	case r.File != nil:
		fmt.Fprintf(w, "имя файла: %s\n", vault.Line(r.File.FileName))
		fmt.Fprintf(w, "размер: %d байт\n", r.File.Size)
	case r.Text != nil:
		fmt.Fprintf(w, "\n%s\n", vault.Block(r.Text.Text))
	}
}
