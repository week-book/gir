package manifest

import (
	"fmt"
	"strings"
)

// Error — ошибка манифеста: файл, строка, поле и причина.
type Error struct {
	File   string
	Line   int    // 0, если строка неизвестна
	Field  string // например "repos.share-api.tags"; может быть пустым
	Reason string
}

func (e *Error) Error() string {
	var b strings.Builder

	b.WriteString(e.File)

	if e.Line > 0 {
		fmt.Fprintf(&b, ":%d", e.Line)
	}

	b.WriteString(": ")

	if e.Field != "" {
		b.WriteString(e.Field)
		b.WriteString(": ")
	}

	b.WriteString(e.Reason)

	return b.String()
}
