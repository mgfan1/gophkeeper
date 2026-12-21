package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/mgfan1/gophkeeper/internal/account"
	"github.com/mgfan1/gophkeeper/internal/crypto"
	"github.com/mgfan1/gophkeeper/internal/session"
)

type loginForm struct {
	ask      bool
	login    textinput.Model
	password textinput.Model
	err      string
}

func newInput(prompt string, secret bool) textinput.Model {
	in := textinput.New()
	in.Prompt = prompt
	in.Cursor.SetMode(cursor.CursorStatic)
	if secret {
		in.EchoMode = textinput.EchoPassword
		in.EchoCharacter = '*'
	}
	return in
}

func newLoginForm(hasSession bool, login string) loginForm {
	f := loginForm{ask: !hasSession, login: newInput("логин: ", false), password: newInput("мастер-пароль: ", true)}
	f.login.SetValue(login)
	if f.ask {
		f.login.Focus()
	} else {
		f.password.Focus()
	}
	return f
}

type loginDoneMsg struct {
	keys crypto.Keys
	sess session.Session
	err  error
}

func (m Model) updateLogin(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, keyNext) && m.login.ask:
		if m.login.login.Focused() {
			m.login.login.Blur()
			m.login.password.Focus()
		} else {
			m.login.password.Blur()
			m.login.login.Focus()
		}
		return m, nil
	case key.Matches(msg, keyEnter):
		if m.login.login.Focused() {
			m.login.login.Blur()
			m.login.password.Focus()
			return m, nil
		}
		return m.submitLogin()
	}
	var cmd tea.Cmd
	if m.login.login.Focused() {
		m.login.login, cmd = m.login.login.Update(msg)
	} else {
		m.login.password, cmd = m.login.password.Update(msg)
	}
	return m, cmd
}

func (m Model) submitLogin() (tea.Model, tea.Cmd) {
	password := []byte(m.login.password.Value())
	m.login.password.Reset()
	if len(password) == 0 {
		m.login.err = "введите мастер-пароль"
		return m, nil
	}
	login := m.sess.Login
	if m.login.ask {
		canonical, err := account.Canonical(m.login.login.Value())
		if err != nil {
			clear(password)
			m.login.err = err.Error()
			return m, nil
		}
		login = canonical
	}
	m.busy, m.login.err = true, ""
	return m, m.signIn(password, login)
}

func (m Model) signIn(password []byte, login string) tea.Cmd {
	deps, sess, has := m.deps, m.sess, m.hasSession
	return func() tea.Msg {
		keys, err := deps.Derive(password, login)
		clear(password)
		if err != nil {
			return loginDoneMsg{err: err}
		}
		if has {
			if err := keys.CheckVerifier(sess.Verifier); err != nil {
				return loginDoneMsg{err: err}
			}
			if deps.Now().Before(sess.ExpiresAt) {
				deps.Client.SetToken(sess.Token)
				return loginDoneMsg{keys: keys, sess: sess}
			}
		}
		grant, err := deps.Client.Login(deps.Ctx, login, keys.AuthKey)
		if err != nil {
			return loginDoneMsg{err: err}
		}
		next := session.Session{
			Server: deps.Server, Login: login, Token: grant.Token, ExpiresAt: grant.ExpiresAt, Verifier: keys.Verifier,
		}
		if has {
			err = deps.Store.Renew(sess, next)
		} else {
			err = deps.Store.Save(next)
		}
		if err != nil {
			return loginDoneMsg{err: err}
		}
		deps.Client.SetToken(grant.Token)
		return loginDoneMsg{keys: keys, sess: next}
	}
}

func (m Model) loginDone(msg loginDoneMsg) (tea.Model, tea.Cmd) {
	m.busy = false
	if msg.err != nil {
		m.login.err = msg.err.Error()
		return m, nil
	}
	m.keys, m.sess, m.hasSession = msg.keys, msg.sess, true
	m.screen, m.busy = screenList, true
	return m, m.loadList()
}

func (m Model) viewLogin(b *strings.Builder) {
	b.WriteString(titleStyle.Render("GophKeeper: вход") + "\n\n")
	if m.login.ask {
		b.WriteString(m.login.login.View() + "\n")
	} else {
		fmt.Fprintf(b, "логин: %s, сервер %s\n", m.sess.Login, m.deps.Server)
	}
	b.WriteString(m.login.password.View() + "\n")
	if m.login.err != "" {
		b.WriteString(errorStyle.Render(m.login.err) + "\n")
	}
}
