package tui

import (
	"context"
	"iter"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/help"
	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/crypto"
	"github.com/mgfan1/gophkeeper/internal/session"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

// Client - вызовы сервера, которые нужны экранам интерфейса.
type Client interface {
	// SetToken задаёт токен сессии для следующих вызовов записей.
	SetToken(token string)
	// Login входит по ключу входа и возвращает новый токен.
	Login(ctx context.Context, login string, authKey []byte) (client.Grant, error)
	// CreateRecord шифрует и сохраняет новую запись.
	CreateRecord(ctx context.Context, recordKey []byte, record vault.Record) (string, error)
	// UpdateRecord шифрует и заменяет запись версии expected.
	UpdateRecord(ctx context.Context, recordKey []byte, id string, expected int64, record vault.Record) (int64, error)
	// DeleteRecord удаляет запись версии expected.
	DeleteRecord(ctx context.Context, id string, expected int64) error
	// GetRecord получает и открывает запись по полному id.
	GetRecord(ctx context.Context, recordKey []byte, id string) (client.Item, error)
	// ListRecords отдаёт записи владельца, тип "" значит все.
	ListRecords(ctx context.Context, recordKey []byte, typ vault.Type) iter.Seq2[client.Item, error]
}

// Deps - зависимости модели интерфейса.
type Deps struct {
	// Ctx - контекст вызовов сервера.
	Ctx context.Context
	// Client - клиент сервера.
	Client Client
	// Store - файл сессии.
	Store *session.Store
	// Server - адрес сервера, с которым работает интерфейс.
	Server string
	// Now - часы для срока токена и кодов OTP.
	Now func() time.Time
	// Loc - часовой пояс времени изменения записей, nil значит местный.
	Loc *time.Location
	// Derive выводит ключи из мастер-пароля и логина.
	Derive func(password []byte, login string) (crypto.Keys, error)
}

type screen int

const (
	screenLogin screen = iota
	screenList
	screenView
	screenChoose
	screenForm
	screenConfirm
	screenConflict
)

var (
	titleStyle = lipgloss.NewStyle().Bold(true)
	errorStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
	focusStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("12"))

	keyQuit    = key.NewBinding(key.WithKeys("q"), key.WithHelp("q", "выход"))
	keyUp      = key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑", "выше"))
	keyDown    = key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓", "ниже"))
	keyOpen    = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "открыть"))
	keyFilter  = key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "фильтр"))
	keyAdd     = key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "добавить"))
	keyEdit    = key.NewBinding(key.WithKeys("e"), key.WithHelp("e", "править"))
	keyDelete  = key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "удалить"))
	keyReveal  = key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "показать секреты"))
	keyBack    = key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "назад"))
	keySave    = key.NewBinding(key.WithKeys("ctrl+s"), key.WithHelp("ctrl+s", "сохранить"))
	keyNext    = key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "следующее поле"))
	keyPrev    = key.NewBinding(key.WithKeys("shift+tab"), key.WithHelp("shift+tab", "предыдущее поле"))
	keyEnter   = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "войти"))
	keyYes     = key.NewBinding(key.WithKeys("y"), key.WithHelp("y", "да"))
	keyNo      = key.NewBinding(key.WithKeys("n", "esc"), key.WithHelp("n", "нет"))
	keyReread  = key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "перечитать запись"))
	keyOverlay = key.NewBinding(key.WithKeys("o"), key.WithHelp("o", "перенести свои правки"))
	keyCancel  = key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "отменить"))
	keyCtrlC   = key.NewBinding(key.WithKeys("ctrl+c"), key.WithHelp("ctrl+c", "выход"))
)

// Model - состояние интерфейса bubbletea.
type Model struct {
	deps       Deps
	screen     screen
	sess       session.Session
	hasSession bool
	keys       crypto.Keys
	busy       bool
	status     string
	help       help.Model

	login    loginForm
	items    []client.Item
	filter   int
	cursor   int
	current  client.Item
	reveal   bool
	offset   int
	height   int
	width    int
	tick     int
	code     string
	codeLeft int

	form     *form
	confirm  *confirmation
	conflict *conflict
}

// New создаёт модель. sess - сохранённая сессия или nil, сессия другого сервера ведёт на вход через сервер.
func New(deps Deps, sess *session.Session) Model {
	m := Model{deps: deps, help: help.New()}
	if sess != nil && sess.Server == deps.Server {
		m.sess, m.hasSession = *sess, true
	}
	m.login = newLoginForm(m.hasSession, m.sess.Login)
	return m
}

// Init ничего не запускает: первым идёт экран входа.
func (m Model) Init() tea.Cmd {
	return nil
}

// Update обрабатывает клавиши и результаты вызовов сервера.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok && key.Matches(k, keyCtrlC) {
		return m, tea.Quit
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case loginDoneMsg:
		return m.loginDone(msg)
	case listMsg:
		return m.listLoaded(msg)
	case savedMsg:
		return m.saved(msg)
	case deletedMsg:
		return m.deleted(msg)
	case fetchedMsg:
		return m.fetched(msg)
	case tickMsg:
		return m.ticked(msg)
	case tea.KeyMsg:
		if m.busy {
			return m, nil
		}
		switch m.screen {
		case screenLogin:
			return m.updateLogin(msg)
		case screenList:
			return m.updateList(msg)
		case screenView:
			return m.updateView(msg)
		case screenChoose:
			return m.updateChoose(msg)
		case screenForm:
			return m.updateForm(msg)
		case screenConfirm:
			return m.updateConfirm(msg)
		case screenConflict:
			return m.updateConflict(msg)
		}
	}
	return m, nil
}

// View рисует текущий экран, не выше окна терминала: иначе bubbletea срежет его верх.
func (m Model) View() string {
	var b strings.Builder
	switch m.screen {
	case screenLogin:
		m.viewLogin(&b)
	case screenList:
		m.viewList(&b)
	case screenView:
		m.viewItem(&b)
	case screenChoose:
		m.viewChoose(&b)
	case screenForm:
		m.viewForm(&b)
	case screenConfirm:
		m.viewConfirm(&b)
	case screenConflict:
		m.viewConflict(&b)
	}
	var foot strings.Builder
	if m.busy {
		foot.WriteString("\nподождите...\n")
	}
	if m.status != "" {
		foot.WriteString("\n" + m.status + "\n")
	}
	foot.WriteString("\n" + m.help.ShortHelpView(m.bindings()) + "\n")
	return m.fit(b.String(), m.height-m.rows(foot.String())) + foot.String()
}

func (m Model) rows(s string) int {
	n := 0
	for line := range strings.Lines(s) {
		w := lipgloss.Width(strings.TrimSuffix(line, "\n"))
		if m.width > 0 && w > m.width {
			n += (w + m.width - 1) / m.width
		} else {
			n++
		}
	}
	return n
}

func (m Model) fit(body string, limit int) string {
	if m.height == 0 || m.rows(body) <= limit {
		return body
	}
	var b strings.Builder
	used := 0
	for line := range strings.Lines(body) {
		n := m.rows(line)
		if used+n >= limit {
			break
		}
		b.WriteString(line)
		used += n
	}
	b.WriteString("...\n")
	return b.String()
}

func (m Model) bindings() []key.Binding {
	switch m.screen {
	case screenLogin:
		return []key.Binding{keyEnter, keyNext, keyCtrlC}
	case screenList:
		return []key.Binding{keyUp, keyDown, keyOpen, keyFilter, keyAdd, keyEdit, keyDelete, keyQuit}
	case screenView:
		if m.current.Type == vault.TypeText {
			return []key.Binding{keyUp, keyDown, keyReveal, keyEdit, keyDelete, keyBack, keyQuit}
		}
		return []key.Binding{keyReveal, keyEdit, keyDelete, keyBack, keyQuit}
	case screenChoose:
		return []key.Binding{keyBack, keyQuit}
	case screenForm:
		return []key.Binding{keyNext, keyPrev, keySave, keyBack, keyCtrlC}
	case screenConfirm:
		return []key.Binding{keyYes, keyNo, keyQuit}
	default:
		return []key.Binding{keyReread, keyOverlay, keyCancel, keyQuit}
	}
}

func (m Model) caller() caller {
	return caller{client: m.deps.Client, keys: m.keys, sess: m.sess, store: m.deps.Store, now: m.deps.Now}
}

func (m Model) local(t time.Time) time.Time {
	if m.deps.Loc == nil {
		return t.Local()
	}
	return t.In(m.deps.Loc)
}

func (m *Model) renew(sess *session.Session) {
	if sess != nil {
		m.sess = *sess
	}
}
