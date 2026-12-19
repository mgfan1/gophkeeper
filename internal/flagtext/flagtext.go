package flagtext

import (
	"fmt"
	"regexp"
)

var messages = []struct {
	re     *regexp.Regexp
	format string
}{
	{regexp.MustCompile(`^flag provided but not defined: (-\S+)$`), "неизвестный флаг %[1]s"},
	{regexp.MustCompile(`^flag needs an argument: (-\S+)$`), "флагу %[1]s нужно значение"},
	{regexp.MustCompile(`^invalid (?:boolean )?value (".*") for (?:flag )?(-\S+): `), "неверное значение %[1]s у флага %[2]s"},
	{regexp.MustCompile(`^bad flag syntax: (.*)$`), "неверная запись флага %[1]s"},
}

// Message возвращает ошибку разбора флагов по-русски, незнакомый текст возвращает как есть.
func Message(err error) string {
	msg := err.Error()
	for _, m := range messages {
		if groups := m.re.FindStringSubmatch(msg); groups != nil {
			args := make([]any, 0, len(groups)-1)
			for _, g := range groups[1:] {
				args = append(args, g)
			}
			return fmt.Sprintf(m.format, args...)
		}
	}
	return msg
}
