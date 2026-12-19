package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/otp"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

type recordFlags struct {
	fs        *flag.FlagSet
	name      *string
	note      *string
	noteFile  *string
	username  *string
	url       *string
	in        *string
	holder    *string
	expiry    *string
	path      *string
	issuer    *string
	account   *string
	digits    *int
	period    *int
	algorithm *string
	newSecret *bool
}

var typeFlags = map[vault.Type][]string{
	vault.TypeLogin: {"username", "url", "new-secret"},
	vault.TypeText:  {"in"},
	vault.TypeCard:  {"holder", "expiry", "new-secret"},
	vault.TypeFile:  {"path"},
	vault.TypeOTP:   {"issuer", "account", "digits", "period", "algorithm", "new-secret"},
}

var commonFlags = []string{"name", "note", "note-file"}

func defineRecordFlags(fs *flag.FlagSet, typ vault.Type, edit bool) *recordFlags {
	f := &recordFlags{fs: fs}
	f.name = fs.String("name", "", "название записи")
	f.note = fs.String("note", "", "заметка")
	f.noteFile = fs.String("note-file", "", "файл с заметкой, - значит stdin после секретов")
	all := typ == ""
	if all || typ == vault.TypeLogin {
		f.username = fs.String("username", "", "логин на сайте или в сервисе")
		f.url = fs.String("url", "", "адрес сайта")
	}
	if all || typ == vault.TypeText {
		f.in = fs.String("in", "", "файл с текстом, без флага текст читается из stdin")
	}
	if all || typ == vault.TypeCard {
		f.holder = fs.String("holder", "", "держатель карты")
		f.expiry = fs.String("expiry", "", "срок действия MM/YY")
	}
	if all || typ == vault.TypeFile {
		f.path = fs.String("path", "", "файл для загрузки, в edit заменяет содержимое")
	}
	if all || typ == vault.TypeOTP {
		f.issuer = fs.String("issuer", "", "издатель кода, обычно название сервиса")
		f.account = fs.String("account", "", "аккаунт у издателя")
		f.digits = fs.Int("digits", otp.Default.Digits, "число цифр кода: 6 или 8")
		f.period = fs.Int("period", otp.Default.Period, "период смены кода в секундах, от 15 до 120")
		f.algorithm = fs.String("algorithm", string(otp.Default.Algorithm), "алгоритм: SHA1, SHA256 или SHA512")
	}
	if edit {
		f.newSecret = fs.Bool("new-secret", false, "спросить новый пароль записи или номер и CVV карты")
	}
	return f
}

func (f *recordFlags) set() map[string]bool {
	set := map[string]bool{}
	f.fs.Visit(func(fl *flag.Flag) { set[fl.Name] = true })
	return set
}

func (f *recordFlags) checkNote(set map[string]bool) error {
	if set["note"] && set["note-file"] {
		return usageErrorf("укажите только один из флагов -note и -note-file")
	}
	return nil
}

func (f *recordFlags) textFromStdin(set map[string]bool) bool {
	return set["in"] && (*f.in == "" || *f.in == "-")
}

func (f *recordFlags) noteFromFile() (string, error) {
	if *f.noteFile == "" || *f.noteFile == "-" {
		return *f.note, nil
	}
	b, err := readTextFile(*f.noteFile)
	if err != nil {
		return "", fmt.Errorf("-note-file: %w", err)
	}
	return string(b), checkText("note", b)
}

func (a *app) addCommand() *command {
	var help strings.Builder
	help.WriteString("Пароль записи, номер карты и CVV спрашиваются без эха, флагов для них нет.\n")
	for _, typ := range vault.Types {
		fs := flag.NewFlagSet("add "+string(typ), flag.ContinueOnError)
		defineRecordFlags(fs, typ, false)
		fmt.Fprintf(&help, "\nФлаги add %s:\n", typ)
		fs.SetOutput(&help)
		fs.PrintDefaults()
	}
	return &command{
		name:    "add",
		args:    "login|text|card|file|otp [флаги]",
		summary: "новая запись, печатает её id",
		help:    strings.TrimSuffix(help.String(), "\n"),
		rawArgs: true,
		setup: func(*flag.FlagSet) action {
			return func(ctx context.Context, args []string) error {
				typ, f, err := a.parseAdd(args)
				if err != nil {
					return err
				}
				return a.add(ctx, typ, f)
			}
		},
	}
}

func (a *app) parseAdd(args []string) (vault.Type, *recordFlags, error) {
	probe := flag.NewFlagSet("add", flag.ContinueOnError)
	probe.SetOutput(io.Discard)
	defineRecordFlags(probe, "", false)
	positional, err := parseInterspersed(probe, args)
	if errors.Is(err, flag.ErrHelp) {
		a.printCommandHelp(a.find("add"))
		return "", nil, flag.ErrHelp
	}
	if err != nil {
		return "", nil, asUsageError(err)
	}
	if len(positional) == 0 {
		return "", nil, usageErrorf("укажите тип записи: login, text, card, file или otp")
	}
	typ, err := vault.ParseType(positional[0])
	if err != nil {
		return "", nil, usageErrorf("%v", err)
	}

	fs := flag.NewFlagSet("add "+string(typ), flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	f := defineRecordFlags(fs, typ, false)
	rest, err := parseInterspersed(fs, args)
	if err != nil {
		return "", nil, asUsageError(err)
	}
	if len(rest) > 1 {
		return "", nil, usageErrorf("лишний аргумент %q", rest[1])
	}
	return typ, f, nil
}

func asUsageError(err error) error {
	if _, ok := errors.AsType[*usageError](err); ok {
		return err
	}
	return usageErrorf("%v", err)
}

func (a *app) add(ctx context.Context, typ vault.Type, f *recordFlags) error {
	set := f.set()
	if *f.name == "" {
		return usageErrorf("укажите -name")
	}
	if err := f.checkNote(set); err != nil {
		return err
	}
	if typ == vault.TypeCard {
		if *f.holder == "" {
			return usageErrorf("укажите -holder")
		}
		if *f.expiry == "" {
			return usageErrorf("укажите -expiry")
		}
		if err := vault.CheckExpiry(*f.expiry); err != nil {
			return usageErrorf("%v", err)
		}
	}
	var upload fileSource
	if typ == vault.TypeFile {
		if *f.path == "" {
			return usageErrorf("укажите -path")
		}
		var err error
		if upload, err = statFile(*f.path); err != nil {
			return err
		}
	}
	var params otp.Params
	if typ == vault.TypeOTP {
		var err error
		if params, err = f.otpParams(map[string]bool{"digits": true, "period": true, "algorithm": true}, otp.Default); err != nil {
			return err
		}
	}
	textFromStdin := typ == vault.TypeText && (*f.in == "" || *f.in == "-")
	if textFromStdin && *f.noteFile == "-" {
		return usageErrorf("-note-file - нельзя без -in: stdin занят текстом записи")
	}

	var text []byte
	if typ == vault.TypeText && !textFromStdin {
		var err error
		if text, err = readTextFile(*f.in); err != nil {
			return fmt.Errorf("-in: %w", err)
		}
		if err := checkText("text", text); err != nil {
			return err
		}
	}
	note, err := f.noteFromFile()
	if err != nil {
		return err
	}

	v, err := a.openVault(ctx)
	if err != nil {
		return err
	}
	defer v.close()

	record := vault.Record{Type: typ, Name: *f.name, Note: note}
	switch typ {
	case vault.TypeLogin:
		password, err := a.secretField(ctx, "Пароль записи: ", "password")
		if err != nil {
			return err
		}
		record.Login = &vault.Login{Username: *f.username, Password: password, URL: *f.url}
	case vault.TypeCard:
		card, err := a.cardSecrets(ctx)
		if err != nil {
			return err
		}
		card.Holder, card.Expiry = *f.holder, *f.expiry
		record.Card = &card
	case vault.TypeText:
		if textFromStdin {
			if text, err = a.in.rest(ctx, "Текст записи"); err != nil {
				return err
			}
			if err := checkText("text", text); err != nil {
				return err
			}
		}
		record.Text = &vault.Text{Text: string(text)}
	case vault.TypeOTP:
		secret, err := a.otpSecret(ctx)
		if err != nil {
			return err
		}
		record.OTP = &vault.OTP{
			Secret: secret, Issuer: *f.issuer, Account: *f.account,
			Digits: params.Digits, Period: params.Period, Algorithm: string(params.Algorithm),
		}
	}
	if *f.noteFile == "-" {
		if record.Note, err = a.stdinNote(ctx); err != nil {
			return err
		}
	}
	if typ == vault.TypeFile {
		record.File = &vault.File{FileName: upload.name}
		id, _, err := a.uploadFile(ctx, v, upload, client.FileUpload{Record: record})
		if err != nil {
			return err
		}
		fmt.Fprintln(a.stdout, id)
		return nil
	}

	var id string
	var createErr error
	err = v.do(ctx, func() error {
		id, createErr = v.client.CreateRecord(ctx, v.keys.RecordKey, record)
		return createErr
	})
	if id != "" && client.MaybeApplied(createErr) && errors.Is(err, createErr) {
		return fmt.Errorf("%w, запись %s могла сохраниться: проверьте gophkeeper show %s", err, id, id)
	}
	if err != nil {
		return err
	}
	fmt.Fprintln(a.stdout, id)
	return nil
}

func (a *app) secretField(ctx context.Context, prompt, field string) (string, error) {
	b, err := a.in.secret(ctx, prompt)
	if err != nil {
		return "", err
	}
	defer clear(b)
	if err := checkSecret(field, b); err != nil {
		return "", err
	}
	return string(b), nil
}

func (a *app) cardSecrets(ctx context.Context) (vault.Card, error) {
	number, err := a.secretField(ctx, "Номер карты: ", "number")
	if err != nil {
		return vault.Card{}, err
	}
	number = vault.NormalizeCardNumber(number)
	if err := vault.CheckCardNumber(number); err != nil {
		return vault.Card{}, err
	}
	cvv, err := a.secretField(ctx, "CVV, пустая строка если его нет: ", "cvv")
	if err != nil {
		return vault.Card{}, err
	}
	if err := vault.CheckCVV(cvv); err != nil {
		return vault.Card{}, err
	}
	return vault.Card{Number: number, CVV: cvv}, nil
}

func (a *app) stdinNote(ctx context.Context) (string, error) {
	b, err := a.in.rest(ctx, "Заметка")
	if err != nil {
		return "", err
	}
	return string(b), checkText("note", b)
}

func (a *app) listCommand() *command {
	return &command{
		name:    "list",
		summary: "список записей, сначала последние изменённые",
		setup: func(fs *flag.FlagSet) action {
			typeName := fs.String("type", "", "только записи этого типа: login, text, card, file или otp")
			return func(ctx context.Context, args []string) error {
				if len(args) > 0 {
					return usageErrorf("лишний аргумент %q", args[0])
				}
				var typ vault.Type
				if *typeName != "" {
					var err error
					if typ, err = vault.ParseType(*typeName); err != nil {
						return usageErrorf("%v, допустимые типы: login, text, card, file, otp", err)
					}
				}
				v, err := a.openVault(ctx)
				if err != nil {
					return err
				}
				defer v.close()
				items, err := v.list(ctx, typ)
				if err != nil {
					return err
				}
				if len(items) == 0 {
					fmt.Fprintln(a.stderr, "записей нет")
					return nil
				}
				return a.printList(items)
			}
		},
	}
}

func (a *app) showCommand() *command {
	return &command{
		name:    "show",
		args:    "<id>",
		summary: "запись по id или его префиксу от 4 символов, секреты скрыты без -reveal",
		setup: func(fs *flag.FlagSet) action {
			reveal := fs.Bool("reveal", false, "показать пароль, номер карты и CVV")
			return func(ctx context.Context, args []string) error {
				id, err := idArg(args)
				if err != nil {
					return err
				}
				v, err := a.openVault(ctx)
				if err != nil {
					return err
				}
				defer v.close()
				item, err := v.find(ctx, id)
				if err != nil {
					return err
				}
				a.printItem(item, *reveal)
				return nil
			}
		},
	}
}

func (a *app) editCommand() *command {
	return &command{
		name:    "edit",
		args:    "<id>",
		summary: "правка записи: меняются только поля из указанных флагов",
		setup: func(fs *flag.FlagSet) action {
			f := defineRecordFlags(fs, "", true)
			return func(ctx context.Context, args []string) error {
				id, err := idArg(args)
				if err != nil {
					return err
				}
				set := f.set()
				if len(set) == 0 {
					return usageErrorf("нечего менять: укажите флаги или -new-secret")
				}
				if err := f.checkNote(set); err != nil {
					return err
				}
				if set["name"] && *f.name == "" {
					return usageErrorf("укажите непустое -name")
				}
				if f.textFromStdin(set) && *f.noteFile == "-" {
					return usageErrorf("-note-file - нельзя вместе с -in -: stdin занят текстом записи")
				}
				if set["expiry"] {
					if err := vault.CheckExpiry(*f.expiry); err != nil {
						return usageErrorf("%v", err)
					}
				}
				if _, err := f.otpParams(set, otp.Default); err != nil {
					return err
				}
				return a.edit(ctx, id, f, set)
			}
		},
	}
}

func (a *app) edit(ctx context.Context, id string, f *recordFlags, set map[string]bool) error {
	var upload fileSource
	if set["path"] {
		var err error
		if upload, err = statFile(*f.path); err != nil {
			return err
		}
	}
	var text []byte
	if set["in"] && !f.textFromStdin(set) {
		var err error
		if text, err = readTextFile(*f.in); err != nil {
			return fmt.Errorf("-in: %w", err)
		}
		if err := checkText("text", text); err != nil {
			return err
		}
	}
	note, err := f.noteFromFile()
	if err != nil {
		return err
	}

	v, err := a.openVault(ctx)
	if err != nil {
		return err
	}
	defer v.close()
	item, err := v.find(ctx, id)
	if err != nil {
		return err
	}
	for name := range set {
		if !slices.Contains(commonFlags, name) && !slices.Contains(typeFlags[item.Type], name) {
			return fmt.Errorf("флаг -%s не подходит к записи типа %s", name, item.Type)
		}
	}

	record := item.Record
	if set["name"] {
		record.Name = *f.name
	}
	if set["note"] || set["note-file"] {
		record.Note = note
	}
	switch item.Type {
	case vault.TypeLogin:
		login := *record.Login
		if set["username"] {
			login.Username = *f.username
		}
		if set["url"] {
			login.URL = *f.url
		}
		if *f.newSecret {
			if login.Password, err = a.secretField(ctx, "Новый пароль записи: ", "password"); err != nil {
				return err
			}
		}
		record.Login = &login
	case vault.TypeCard:
		card := *record.Card
		if set["holder"] {
			card.Holder = *f.holder
		}
		if set["expiry"] {
			card.Expiry = *f.expiry
		}
		if *f.newSecret {
			secrets, err := a.cardSecrets(ctx)
			if err != nil {
				return err
			}
			card.Number, card.CVV = secrets.Number, secrets.CVV
		}
		record.Card = &card
	case vault.TypeOTP:
		code := *record.OTP
		params, err := f.otpParams(set, code.Params())
		if err != nil {
			return err
		}
		code.Digits, code.Period, code.Algorithm = params.Digits, params.Period, string(params.Algorithm)
		if set["issuer"] {
			code.Issuer = *f.issuer
		}
		if set["account"] {
			code.Account = *f.account
		}
		if *f.newSecret {
			if code.Secret, err = a.otpSecret(ctx); err != nil {
				return err
			}
		}
		record.OTP = &code
	case vault.TypeText:
		if f.textFromStdin(set) {
			if text, err = a.in.rest(ctx, "Текст записи"); err != nil {
				return err
			}
			if err := checkText("text", text); err != nil {
				return err
			}
		}
		if set["in"] {
			record.Text = &vault.Text{Text: string(text)}
		}
	}
	if *f.noteFile == "-" {
		if record.Note, err = a.stdinNote(ctx); err != nil {
			return err
		}
	}
	if set["path"] {
		file := *record.File
		file.FileName = upload.name
		record.File = &file
		_, version, err := a.uploadFile(ctx, v, upload, client.FileUpload{ID: item.ID, Expected: item.Version, Record: record})
		if err != nil {
			return err
		}
		fmt.Fprintf(a.stdout, "запись %s изменена, версия %d\n", item.ID[:idPrefixLen], version)
		return nil
	}

	var version int64
	err = v.do(ctx, func() (err error) {
		version, err = v.client.UpdateRecord(ctx, v.keys.RecordKey, item.ID, item.Version, record)
		return err
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "запись %s изменена, версия %d\n", item.ID[:idPrefixLen], version)
	return nil
}

func (a *app) deleteCommand() *command {
	return &command{
		name:    "delete",
		args:    "<id>",
		summary: "удаление записи по id или его префиксу",
		setup: func(*flag.FlagSet) action {
			return func(ctx context.Context, args []string) error {
				id, err := idArg(args)
				if err != nil {
					return err
				}
				v, err := a.openVault(ctx)
				if err != nil {
					return err
				}
				defer v.close()
				item, err := v.find(ctx, id)
				if err != nil && item.ID == "" {
					return err
				}
				err = v.do(ctx, func() error { return v.client.DeleteRecord(ctx, item.ID, item.Version) })
				if err != nil {
					return err
				}
				fmt.Fprintf(a.stdout, "запись %s удалена\n", item.ID[:idPrefixLen])
				return nil
			}
		},
	}
}
