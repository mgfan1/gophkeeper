package account

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// ErrInvalidLogin - логин после приведения не подходит под шаблон ^[a-z0-9._-]{3,64}$.
var ErrInvalidLogin = errors.New("логин должен содержать от 3 до 64 символов: a-z, 0-9, точку, подчёркивание или дефис")

var loginPattern = regexp.MustCompile(`^[a-z0-9._-]{3,64}$`)

// Canonical убирает пробелы по краям логина, приводит его к нижнему регистру и проверяет шаблон.
func Canonical(login string) (string, error) {
	canonical := strings.ToLower(strings.TrimSpace(login))
	if !loginPattern.MatchString(canonical) {
		return "", fmt.Errorf("%w: %q", ErrInvalidLogin, login)
	}
	return canonical, nil
}
