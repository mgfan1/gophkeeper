package tui

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

const conflictText = "запись изменили на другом устройстве"

type confirmKind int

const (
	confirmDelete confirmKind = iota
	confirmOverlayDelete
)

type confirmation struct {
	kind confirmKind
	item client.Item
	back screen
}

type opKind int

const (
	opSave opKind = iota
	opDelete
)

type conflict struct {
	op    opKind
	id    string
	fresh client.Item
}

func (m Model) askDelete(item client.Item) (tea.Model, tea.Cmd) {
	m.confirm = &confirmation{kind: confirmDelete, item: item, back: m.screen}
	m.screen, m.status = screenConfirm, ""
	return m, nil
}

func (m Model) updateConfirm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	c := m.confirm
	switch {
	case key.Matches(msg, keyYes):
		m.busy = true
		switch c.kind {
		case confirmDelete:
			return m, m.remove(c.item.ID, c.item.Version)
		default:
			return m, m.remove(m.conflict.id, m.conflict.fresh.Version)
		}
	case key.Matches(msg, keyNo):
		m.confirm = nil
		switch {
		case c.kind != confirmDelete:
			m.screen = screenConflict
		case c.back == screenView:
			return m.openItem(m.current)
		default:
			m.screen = c.back
		}
	case key.Matches(msg, keyQuit):
		return m, tea.Quit
	}
	return m, nil
}

func (m Model) viewConfirm(b *strings.Builder) {
	c := m.confirm
	switch c.kind {
	case confirmDelete:
		name := c.item.Record.Name
		if c.item.Err != nil {
			name = c.item.ID[:idPrefixLen]
		}
		fmt.Fprintf(b, "Удалить запись %s? y/n\n", vault.Line(name))
	default:
		fmt.Fprintf(b, "удалить версию %d? y/n\n", m.conflict.fresh.Version)
	}
}

func (m Model) saved(msg savedMsg) (tea.Model, tea.Cmd) {
	m.busy = false
	m.renew(msg.sess)
	switch {
	case msg.err == nil:
		m.form, m.confirm, m.conflict = nil, nil, nil
		m.screen, m.cursor, m.status, m.busy = screenList, 0, "запись сохранена", true
		return m, m.loadList()
	case msg.created != "" && client.MaybeApplied(msg.err):
		m.form, m.confirm, m.conflict = nil, nil, nil
		m.screen, m.cursor, m.busy = screenList, 0, true
		m.status = errorStyle.Render(fmt.Sprintf("%v, запись %s могла сохраниться: проверьте список перед повтором",
			msg.err, msg.created[:idPrefixLen]))
		return m, m.loadList()
	case errors.Is(msg.err, client.ErrConflict):
		m.conflict = &conflict{op: opSave, id: m.form.id}
		m.confirm, m.screen = nil, screenConflict
	case m.conflict != nil:
		m.confirm, m.screen = nil, screenConflict
		m.status = errorStyle.Render(msg.err.Error())
	default:
		m.confirm, m.screen = nil, screenForm
		m.form.err = msg.err.Error()
	}
	return m, nil
}

func (m Model) deleted(msg deletedMsg) (tea.Model, tea.Cmd) {
	m.busy = false
	m.renew(msg.sess)
	switch {
	case msg.err == nil:
		m.dropItem(msg.id)
		m.status = "запись удалена"
	case errors.Is(msg.err, client.ErrNotFound):
		m.dropItem(msg.id)
		m.status = "запись уже удалена"
	case errors.Is(msg.err, client.ErrConflict):
		m.conflict = &conflict{op: opDelete, id: msg.id}
		m.confirm, m.screen = nil, screenConflict
		return m, nil
	default:
		m.status = errorStyle.Render(msg.err.Error())
	}
	m.confirm, m.conflict, m.screen = nil, nil, screenList
	return m, nil
}

func (m *Model) replaceItem(fresh client.Item) {
	for i := range m.items {
		if m.items[i].ID == fresh.ID {
			m.items[i] = fresh
		}
	}
}

func (m *Model) dropItem(id string) {
	m.items = slices.DeleteFunc(m.items, func(item client.Item) bool { return item.ID == id })
	m.cursor = min(m.cursor, max(len(m.visible())-1, 0))
}

func (m Model) updateConflict(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, keyReread):
		m.busy = true
		return m, m.fetch(m.conflict.id, fetchReread)
	case key.Matches(msg, keyOverlay):
		m.busy = true
		return m, m.fetch(m.conflict.id, fetchOverlay)
	case key.Matches(msg, keyCancel):
		m.conflict, m.form, m.screen, m.busy = nil, nil, screenList, true
		return m, m.loadList()
	case key.Matches(msg, keyQuit):
		return m, tea.Quit
	}
	return m, nil
}

func (m Model) fetched(msg fetchedMsg) (tea.Model, tea.Cmd) {
	m.busy = false
	m.renew(msg.sess)
	if msg.err != nil {
		m.status = errorStyle.Render(msg.err.Error())
		return m, nil
	}
	m.status = ""
	m.replaceItem(msg.item)
	switch {
	case msg.purpose == fetchOverlay && m.conflict.op == opDelete:
		m.conflict.fresh = msg.item
		m.confirm = &confirmation{kind: confirmOverlayDelete, item: msg.item}
		m.screen = screenConfirm
		return m, nil
	case msg.purpose == fetchOverlay:
		next := newForm(msg.item.Type, &msg.item)
		next.carry(m.form)
		m.form, m.conflict, m.screen = next, nil, screenForm
		m.status = fmt.Sprintf("ваши правки перенесены на версию %d: проверьте поля и сохраните", msg.item.Version)
		return m, nil
	}
	op := m.conflict.op
	m.conflict = nil
	if op == opDelete {
		return m.openItem(msg.item)
	}
	m.form = newForm(msg.item.Type, &msg.item)
	m.screen = screenForm
	return m, nil
}

func (m Model) viewConflict(b *strings.Builder) {
	b.WriteString(errorStyle.Render(conflictText) + "\n\n")
	if m.conflict.op == opSave {
		b.WriteString("r перечитать запись и отбросить свои правки\no перенести свои правки на новую версию\n")
	} else {
		b.WriteString("r показать новую версию без удаления\no удалить новую версию\n")
	}
	b.WriteString("esc отменить\n")
}
