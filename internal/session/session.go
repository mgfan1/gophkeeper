package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// FileName - имя файла сессии в каталоге сессии.
const FileName = "session.json"

// EnvHome - переменная окружения с каталогом сессии.
const EnvHome = "GOPHKEEPER_HOME"

const lockName = "session.lock"

var (
	// ErrNoSession - файла сессии нет.
	ErrNoSession = errors.New("нет сессии, выполните gophkeeper login")
	// ErrCorrupted - файл сессии не разбирается.
	ErrCorrupted = errors.New("файл сессии повреждён, выполните gophkeeper login")
)

// Session - сессия владельца. Мастер-пароля и ключей в ней нет.
type Session struct {
	// Server - адрес сервера host:port, для которого выдан токен.
	Server string `json:"server"`
	// Login - логин владельца в канонической форме.
	Login string `json:"login"`
	// Token - токен сессии.
	Token string `json:"token"`
	// ExpiresAt - время, после которого токен недействителен.
	ExpiresAt time.Time `json:"expires_at"`
	// Verifier - значение для проверки мастер-пароля без сервера.
	Verifier []byte `json:"verifier"`
}

// Store - файл сессии в одном каталоге.
type Store struct {
	dir string
}

// Dir возвращает каталог сессии: непустой GOPHKEEPER_HOME или каталог gophkeeper в os.UserConfigDir.
func Dir(getenv func(string) string) (string, error) {
	if dir := getenv(EnvHome); dir != "" {
		return dir, nil
	}
	config, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("каталог настроек: %w", err)
	}
	return filepath.Join(config, "gophkeeper"), nil
}

// NewStore создаёт хранилище сессии в каталоге dir.
func NewStore(dir string) *Store {
	return &Store{dir: dir}
}

// Path возвращает путь к файлу сессии.
func (s *Store) Path() string {
	return filepath.Join(s.dir, FileName)
}

// Save записывает сессию через временный файл и переименование, прежний файл при сбое остаётся целым.
func (s *Store) Save(sess Session) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return fmt.Errorf("создание каталога %s: %w", s.dir, err)
	}
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	return s.save(sess)
}

func (s *Store) save(sess Session) (err error) {
	data, err := json.Marshal(sess)
	if err != nil {
		return fmt.Errorf("кодирование сессии: %w", err)
	}
	tmp, err := os.CreateTemp(s.dir, "session-*.tmp")
	if err != nil {
		return fmt.Errorf("временный файл сессии: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		return fmt.Errorf("запись сессии: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("запись сессии на диск: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("закрытие файла сессии: %w", err)
	}
	if err := os.Rename(tmp.Name(), s.Path()); err != nil {
		return fmt.Errorf("сохранение сессии: %w", err)
	}
	return nil
}

// Load читает сессию, отсутствие файла даёт ErrNoSession, неразборчивый файл ErrCorrupted.
func (s *Store) Load() (Session, error) {
	unlock, err := s.lock()
	if errors.Is(err, fs.ErrNotExist) {
		return Session{}, ErrNoSession
	}
	if err != nil {
		return Session{}, err
	}
	defer unlock()
	return s.load()
}

func (s *Store) load() (Session, error) {
	data, err := os.ReadFile(s.Path())
	if errors.Is(err, fs.ErrNotExist) {
		return Session{}, ErrNoSession
	}
	if err != nil {
		return Session{}, fmt.Errorf("чтение сессии: %w", err)
	}
	var sess Session
	if err := json.Unmarshal(data, &sess); err != nil {
		return Session{}, fmt.Errorf("%w: %w", ErrCorrupted, err)
	}
	if sess.Server == "" || sess.Login == "" || sess.Token == "" || len(sess.Verifier) == 0 {
		return Session{}, ErrCorrupted
	}
	return sess, nil
}

// Renew заменяет сессию prev на next, только если на диске всё ещё сессия с токеном prev.
func (s *Store) Renew(prev, next Session) error {
	unlock, err := s.lock()
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer unlock()

	current, err := s.load()
	if errors.Is(err, ErrNoSession) || errors.Is(err, ErrCorrupted) {
		return nil
	}
	if err != nil {
		return err
	}
	if current.Token != prev.Token {
		return nil
	}
	return s.save(next)
}

// Delete удаляет файл сессии, отсутствие файла ошибкой не считается.
func (s *Store) Delete() error {
	unlock, err := s.lock()
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer unlock()

	if err := os.Remove(s.Path()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("удаление сессии: %w", err)
	}
	return nil
}

func (s *Store) lock() (unlock func(), err error) {
	f, err := os.OpenFile(filepath.Join(s.dir, lockName), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("файл блокировки сессии: %w", err)
	}
	if err := lockFile(f); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("блокировка файла сессии: %w", err)
	}
	return func() {
		_ = unlockFile(f)
		_ = f.Close()
	}, nil
}
