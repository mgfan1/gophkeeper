package vault

import (
	"fmt"
	"strings"
	"unicode"
)

// Line готовит значение поля к выводу в одну строку: переводы строк, табуляция и управляющие символы видны как \n, \t и \x1b.
func Line(s string) string {
	return escape(s, false)
}

// Block готовит многострочный текст к выводу: переводы строк и табуляция остаются, прочие управляющие символы видны как \x1b.
func Block(s string) string {
	return escape(s, true)
}

func escape(s string, multiline bool) string {
	if !strings.ContainsFunc(s, unicode.IsControl) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case multiline && (r == '\n' || r == '\t'):
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\r':
			b.WriteString(`\r`)
		case unicode.IsControl(r):
			fmt.Fprintf(&b, `\x%02x`, r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
