package tui

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/otp"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

const maxText = 60 << 10

type formField struct {
	key   string
	input textinput.Model
	orig  string
	shown string
}

type form struct {
	typ       vault.Type
	id        string
	version   int64
	fields    []formField
	text      textarea.Model
	textOrig  string
	textShown string
	hasText   bool
	focus     int
	errs      map[string]string
	err       string
}

const lossyHint = "в значении есть табуляция, перевод строки или управляющие символы: если его не трогать, " +
	"оно сохранится как было, правка здесь их заменит, такое значение лучше менять командой gophkeeper edit"

func newForm(typ vault.Type, item *client.Item) *form {
	f := &form{typ: typ, errs: map[string]string{}}
	var r vault.Record
	if item != nil {
		f.id, f.version, r = item.ID, item.Version, item.Record
	}
	add := func(key, label string, secret bool, value string) {
		in := newInput(label+": ", secret)
		in.SetValue(value)
		f.fields = append(f.fields, formField{key: key, input: in, orig: value, shown: in.Value()})
	}
	add("name", "название", false, r.Name)
	switch typ {
	case vault.TypeLogin:
		l := vault.Login{}
		if r.Login != nil {
			l = *r.Login
		}
		add("username", "логин", false, l.Username)
		add("password", "пароль", true, l.Password)
		add("url", "адрес", false, l.URL)
	case vault.TypeCard:
		c := vault.Card{}
		if r.Card != nil {
			c = *r.Card
		}
		add("number", "номер", true, c.Number)
		add("holder", "держатель", false, c.Holder)
		add("expiry", "срок MM/YY", false, c.Expiry)
		add("cvv", "CVV", true, c.CVV)
	case vault.TypeOTP:
		o := vault.OTP{}
		if r.OTP != nil {
			o = *r.OTP
		}
		p := o.Params()
		add("secret", "секрет", true, o.Secret)
		add("issuer", "издатель", false, o.Issuer)
		add("account", "аккаунт", false, o.Account)
		add("digits", "цифр", false, strconv.Itoa(p.Digits))
		add("period", "период, сек", false, strconv.Itoa(p.Period))
		add("algorithm", "алгоритм", false, string(p.Algorithm))
	case vault.TypeText:
		f.hasText = true
		f.text = textarea.New()
		f.text.Cursor.SetMode(cursor.CursorStatic)
		f.text.ShowLineNumbers = false
		f.text.MaxHeight = 0
		if r.Text != nil {
			f.textOrig = r.Text.Text
			f.text.SetValue(f.textOrig)
		}
		f.textShown = f.text.Value()
	}
	add("note", "заметка", false, r.Note)
	f.focusAt(0)
	return f
}

func (f *form) size() int {
	if f.hasText {
		return len(f.fields) + 1
	}
	return len(f.fields)
}

func (f *form) focusAt(i int) {
	f.focus = (i + f.size()) % f.size()
	for j := range f.fields {
		f.fields[j].input.Blur()
	}
	if f.hasText {
		f.text.Blur()
	}
	if f.focus < len(f.fields) {
		f.fields[f.focus].input.Focus()
	} else {
		f.text.Focus()
	}
}

func (f *form) value(key string) string {
	for _, field := range f.fields {
		if field.key != key {
			continue
		}
		if field.input.Value() == field.shown {
			return field.orig
		}
		return field.input.Value()
	}
	return ""
}

func (f *form) textValue() string {
	if f.text.Value() == f.textShown {
		return f.textOrig
	}
	return f.text.Value()
}

func (f *form) carry(old *form) {
	for _, o := range old.fields {
		if o.input.Value() == o.shown {
			continue
		}
		for i := range f.fields {
			if f.fields[i].key == o.key {
				f.fields[i].input.SetValue(o.input.Value())
			}
		}
	}
	if old.hasText && f.hasText && old.text.Value() != old.textShown {
		f.text.SetValue(old.text.Value())
	}
}

func (f *form) update(msg tea.KeyMsg) tea.Cmd {
	var cmd tea.Cmd
	if f.focus < len(f.fields) {
		f.fields[f.focus].input, cmd = f.fields[f.focus].input.Update(msg)
	} else {
		f.text, cmd = f.text.Update(msg)
	}
	return cmd
}

func (f *form) record() (vault.Record, bool) {
	f.errs, f.err = map[string]string{}, ""
	r := vault.Record{Type: f.typ, Name: f.value("name"), Note: f.value("note")}
	if r.Name == "" {
		f.errs["name"] = "укажите название"
	}
	switch f.typ {
	case vault.TypeLogin:
		r.Login = &vault.Login{Username: f.value("username"), Password: f.value("password"), URL: f.value("url")}
	case vault.TypeText:
		r.Text = &vault.Text{Text: f.textValue()}
		if len(r.Text.Text) > maxText {
			f.errs["text"] = "текст больше 60 КиБ"
		}
	case vault.TypeCard:
		r.Card = f.card()
	case vault.TypeOTP:
		r.OTP = f.otp()
	}
	if len(f.errs) > 0 {
		return r, false
	}
	if _, err := vault.Marshal(r); err != nil {
		f.err = err.Error()
		return r, false
	}
	return r, true
}

func (f *form) card() *vault.Card {
	c := &vault.Card{
		Number: vault.NormalizeCardNumber(f.value("number")), Holder: f.value("holder"),
		Expiry: f.value("expiry"), CVV: f.value("cvv"),
	}
	if err := vault.CheckCardNumber(c.Number); err != nil {
		f.errs["number"] = err.Error()
	}
	if err := vault.CheckExpiry(c.Expiry); err != nil {
		f.errs["expiry"] = err.Error()
	}
	if err := vault.CheckCVV(c.CVV); err != nil {
		f.errs["cvv"] = err.Error()
	}
	return c
}

func (f *form) otp() *vault.OTP {
	o := &vault.OTP{Issuer: f.value("issuer"), Account: f.value("account")}
	secret, err := otp.NormalizeSecret(f.value("secret"))
	if err != nil {
		f.errs["secret"] = err.Error()
	}
	o.Secret = secret
	o.Digits, err = strconv.Atoi(f.value("digits"))
	if err != nil {
		f.errs["digits"] = otp.ErrDigits.Error()
	}
	o.Period, err = strconv.Atoi(f.value("period"))
	if err != nil {
		f.errs["period"] = otp.ErrPeriod.Error()
	}
	alg, err := otp.ParseAlgorithm(f.value("algorithm"))
	if err != nil {
		f.errs["algorithm"] = err.Error()
	}
	o.Algorithm = string(alg)
	err = otp.Params{Digits: o.Digits, Period: o.Period, Algorithm: alg}.Validate()
	switch {
	case errors.Is(err, otp.ErrDigits):
		f.errs["digits"] = err.Error()
	case errors.Is(err, otp.ErrPeriod):
		f.errs["period"] = err.Error()
	}
	return o
}

func (m Model) updateForm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	f := m.form
	switch {
	case key.Matches(msg, keyBack):
		m.form, m.screen = nil, screenList
		return m, nil
	case key.Matches(msg, keyNext):
		f.focusAt(f.focus + 1)
		return m, nil
	case key.Matches(msg, keyPrev):
		f.focusAt(f.focus - 1)
		return m, nil
	case key.Matches(msg, keySave):
		record, ok := f.record()
		if !ok {
			return m, nil
		}
		m.busy, m.conflict = true, nil
		if f.id == "" {
			return m, m.create(record)
		}
		return m, m.update(f.id, f.version, record)
	}
	return m, f.update(msg)
}

func (m Model) viewForm(b *strings.Builder) {
	f := m.form
	title := "новая запись " + string(f.typ)
	if f.id != "" {
		title = fmt.Sprintf("правка %s, версия %d", f.id[:idPrefixLen], f.version)
	}
	b.WriteString(titleStyle.Render("GophKeeper: "+title) + "\n\n")
	for i, field := range f.fields {
		line := field.input.View()
		if i == f.focus {
			line = focusStyle.Render(line)
		}
		b.WriteString(line + "\n")
		if field.orig != field.shown {
			b.WriteString("  " + lossyHint + "\n")
		}
		if msg := f.errs[field.key]; msg != "" {
			b.WriteString(errorStyle.Render("  "+msg) + "\n")
		}
	}
	if f.hasText {
		b.WriteString("текст:\n" + f.text.View() + "\n")
		if f.textOrig != f.textShown {
			b.WriteString(lossyHint + "\n")
		}
		if msg := f.errs["text"]; msg != "" {
			b.WriteString(errorStyle.Render(msg) + "\n")
		}
	}
	if f.err != "" {
		b.WriteString(errorStyle.Render(f.err) + "\n")
	}
}
