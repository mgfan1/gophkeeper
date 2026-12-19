package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/otp"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

const mask = "********"

type tickMsg struct {
	id int
}

func tickAfterSecond(id int) tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return tickMsg{id: id} })
}

func (m Model) openItem(item client.Item) (tea.Model, tea.Cmd) {
	if item.Err != nil {
		m.status = errorStyle.Render(fmt.Sprintf("запись %s не расшифровалась: %v", item.ID[:idPrefixLen], item.Err))
		return m, nil
	}
	m.current, m.reveal, m.offset, m.screen, m.status = item, false, 0, screenView, ""
	m.tick++
	if item.Type != vault.TypeOTP {
		return m, nil
	}
	m.refreshCode()
	return m, tickAfterSecond(m.tick)
}

func (m Model) ticked(msg tickMsg) (tea.Model, tea.Cmd) {
	if msg.id != m.tick || m.screen != screenView || m.current.Type != vault.TypeOTP {
		return m, nil
	}
	m.refreshCode()
	return m, tickAfterSecond(m.tick)
}

func (m *Model) refreshCode() {
	o := m.current.Record.OTP
	secret, err := otp.DecodeSecret(o.Secret)
	if err != nil {
		m.code, m.codeLeft = err.Error(), 0
		return
	}
	code, err := otp.TOTP(secret, m.deps.Now(), o.Params())
	if err != nil {
		m.code, m.codeLeft = err.Error(), 0
		return
	}
	m.code, m.codeLeft = code.Value, code.Remaining
}

func (m Model) updateView(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, keyQuit):
		return m, tea.Quit
	case key.Matches(msg, keyBack):
		m.screen, m.reveal, m.status = screenList, false, ""
		m.tick++
	case key.Matches(msg, keyReveal):
		m.reveal = !m.reveal
	case key.Matches(msg, keyUp):
		m.offset = max(m.offset-1, 0)
	case key.Matches(msg, keyDown):
		if m.current.Record.Text != nil {
			m.offset = min(m.offset+1, max(strings.Count(m.current.Record.Text.Text, "\n"), 0))
		}
	case key.Matches(msg, keyEdit):
		return m.editItem(m.current)
	case key.Matches(msg, keyDelete):
		return m.askDelete(m.current)
	}
	return m, nil
}

func (m Model) editItem(item client.Item) (tea.Model, tea.Cmd) {
	if item.Err != nil {
		m.status = errorStyle.Render(fmt.Sprintf("запись %s не расшифровалась, её можно только удалить", item.ID[:idPrefixLen]))
		return m, nil
	}
	if item.Type == vault.TypeFile {
		m.status = fmt.Sprintf("файл меняется командой gophkeeper edit %s -path <файл>, скачивается командой "+
			"gophkeeper download %s -out <файл>", item.ID, item.ID)
		return m, nil
	}
	m.form = newForm(item.Type, &item)
	m.screen, m.status = screenForm, ""
	return m, nil
}

func (m Model) secret(s string) string {
	if m.reveal || s == "" {
		return vault.Line(s)
	}
	return mask
}

func (m Model) viewItem(b *strings.Builder) {
	item, r := m.current, m.current.Record
	b.WriteString(titleStyle.Render("GophKeeper: "+vault.Line(r.Name)) + "\n\n")
	fmt.Fprintf(b, "id: %s\nтип: %s\nверсия: %d\nизменена: %s\n", item.ID, item.Type, item.Version,
		m.local(item.UpdatedAt).Format("2006-01-02 15:04"))
	switch {
	case r.Login != nil:
		fmt.Fprintf(b, "логин: %s\nпароль: %s\nадрес: %s\n", vault.Line(r.Login.Username), m.secret(r.Login.Password),
			vault.Line(r.Login.URL))
	case r.Card != nil:
		number := r.Card.Number
		if !m.reveal && len(number) > 4 {
			number = "**** " + number[len(number)-4:]
		}
		fmt.Fprintf(b, "номер: %s\nдержатель: %s\nсрок: %s\nCVV: %s\n", vault.Line(number), vault.Line(r.Card.Holder),
			vault.Line(r.Card.Expiry), m.secret(r.Card.CVV))
	case r.OTP != nil:
		p := r.OTP.Params()
		fmt.Fprintf(b, "издатель: %s\nаккаунт: %s\nсекрет: %s\nцифр: %d, период %d сек, %s\n",
			vault.Line(r.OTP.Issuer), vault.Line(r.OTP.Account), m.secret(r.OTP.Secret), p.Digits, p.Period, p.Algorithm)
		fmt.Fprintf(b, "\nкод: %s, осталось %d сек\n", m.code, m.codeLeft)
	case r.File != nil:
		fmt.Fprintf(b, "имя файла: %s\nразмер: %d байт\n", vault.Line(r.File.FileName), r.File.Size)
	}
	if r.Note != "" {
		fmt.Fprintf(b, "\nзаметка: %s\n", vault.Line(r.Note))
	}
	if r.Text != nil {
		lines := strings.Split(vault.Block(r.Text.Text), "\n")
		if m.offset > 0 {
			fmt.Fprintf(b, "\n... выше ещё %d строк\n", m.offset)
		}
		b.WriteString("\n" + strings.Join(lines[min(m.offset, len(lines)-1):], "\n") + "\n")
	}
}
