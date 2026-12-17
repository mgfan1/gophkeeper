package tui

import (
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

const (
	idPrefixLen = 8
	listChrome  = 10
)

var filters = []vault.Type{"", vault.TypeLogin, vault.TypeText, vault.TypeFile, vault.TypeCard, vault.TypeOTP}

func (m Model) visible() []client.Item {
	typ := filters[m.filter]
	if typ == "" {
		return m.items
	}
	var items []client.Item
	for _, item := range m.items {
		if item.Type == typ {
			items = append(items, item)
		}
	}
	return items
}

func (m Model) selected() (client.Item, bool) {
	items := m.visible()
	if m.cursor < 0 || m.cursor >= len(items) {
		return client.Item{}, false
	}
	return items[m.cursor], true
}

func (m Model) updateList(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, keyQuit):
		return m, tea.Quit
	case key.Matches(msg, keyUp):
		if m.cursor > 0 {
			m.cursor--
		}
	case key.Matches(msg, keyDown):
		if m.cursor < len(m.visible())-1 {
			m.cursor++
		}
	case key.Matches(msg, keyFilter):
		m.filter = (m.filter + 1) % len(filters)
		m.cursor = 0
	case key.Matches(msg, keyAdd):
		m.screen, m.status = screenChoose, ""
	case key.Matches(msg, keyOpen):
		if item, ok := m.selected(); ok {
			return m.openItem(item)
		}
	case key.Matches(msg, keyEdit):
		if item, ok := m.selected(); ok {
			return m.editItem(item)
		}
	case key.Matches(msg, keyDelete):
		if item, ok := m.selected(); ok {
			return m.askDelete(item)
		}
	}
	return m, nil
}

func (m Model) viewList(b *strings.Builder) {
	name := "все"
	if typ := filters[m.filter]; typ != "" {
		name = string(typ)
	}
	b.WriteString(titleStyle.Render("GophKeeper: записи, фильтр "+name) + "\n\n")
	items := m.visible()
	if len(items) == 0 {
		b.WriteString("записей нет: a добавляет запись, файл добавляет команда gophkeeper add file\n")
		return
	}
	first, last := m.window(len(items))
	w := tabwriter.NewWriter(b, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "  ID\tТИП\tНАЗВАНИЕ\tИЗМЕНЕНА")
	for i := first; i < last; i++ {
		item := items[i]
		marker := "  "
		if i == m.cursor {
			marker = "> "
		}
		name := vault.Line(item.Record.Name)
		if item.Err != nil {
			name = "<не расшифровано>"
		}
		fmt.Fprintf(w, "%s%s\t%s\t%s\t%s\n", marker, item.ID[:idPrefixLen], item.Type, name,
			m.local(item.UpdatedAt).Format("2006-01-02 15:04"))
	}
	_ = w.Flush()
	if first > 0 || last < len(items) {
		fmt.Fprintf(b, "записи %d-%d из %d\n", first+1, last, len(items))
	}
}

func (m Model) window(total int) (int, int) {
	if m.height == 0 {
		return 0, total
	}
	size := max(m.height-listChrome, 1)
	if total <= size {
		return 0, total
	}
	first := max(m.cursor-size+1, 0)
	return first, first + size
}

func (m Model) updateChoose(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	types := map[string]vault.Type{"l": vault.TypeLogin, "t": vault.TypeText, "c": vault.TypeCard, "o": vault.TypeOTP}
	if key.Matches(msg, keyBack) {
		m.screen = screenList
		return m, nil
	}
	if key.Matches(msg, keyQuit) {
		return m, tea.Quit
	}
	if typ, ok := types[msg.String()]; ok {
		m.form = newForm(typ, nil)
		m.screen = screenForm
	}
	return m, nil
}

func (m Model) viewChoose(b *strings.Builder) {
	b.WriteString(titleStyle.Render("GophKeeper: новая запись") + "\n\n")
	b.WriteString("l логин и пароль\nt текст\nc банковская карта\no одноразовые коды OTP\n\n")
	b.WriteString("Файл добавляет команда gophkeeper add file -name <название> -path <файл>\n")
}
