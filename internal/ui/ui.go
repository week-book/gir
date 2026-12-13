// Package ui — оформление вывода: цвет с автоотключением и таблицы без зависимостей.
//
// Цвет включается только для терминала. Его отключают переменные NO_COLOR
// (любое непустое значение, см. https://no-color.org) и TERM=dumb; принудительно
// включает CLICOLOR_FORCE=1 (NO_COLOR сильнее). Машиночитаемый вывод не красится.
package ui

import (
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"
)

// Style — цвет или начертание.
type Style string

// Доступные стили.
const (
	Green  Style = "32"
	Yellow Style = "33"
	Red    Style = "31"
	Dim    Style = "2"
	Bold   Style = "1"
)

// Getenv — источник переменных окружения; в тестах подменяется.
var Getenv = os.Getenv

// IsTerminal сообщает, что v — интерактивный терминал. /dev/null тоже
// символьное устройство, но терминалом не считается.
func IsTerminal(v any) bool {
	f, ok := v.(*os.File)
	if !ok {
		return false
	}

	fi, err := f.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return false
	}

	if null, err := os.Stat(os.DevNull); err == nil && os.SameFile(fi, null) {
		return false
	}

	return true
}

// Enabled сообщает, нужно ли красить вывод в w.
func Enabled(w io.Writer) bool {
	switch {
	case Getenv("NO_COLOR") != "":
		return false
	case Getenv("CLICOLOR_FORCE") == "1":
		return true
	case Getenv("TERM") == "dumb":
		return false
	}

	return IsTerminal(w)
}

// Paint оборачивает text в escape-последовательность, если on.
func Paint(on bool, s Style, text string) string {
	if !on || text == "" {
		return text
	}

	return "\x1b[" + string(s) + "m" + text + "\x1b[0m"
}

// Table печатает таблицу: колонки выравниваются по ширине в символах (двумя
// пробелами между ними, без пробелов в конце строки). paint, если не nil,
// задаёт стиль ячейки; раскраска не влияет на выравнивание.
func Table(w io.Writer, color bool, rows [][]string, paint func(row, col int, cell string) (Style, bool)) error {
	var widths []int

	for _, r := range rows {
		for i, c := range r {
			if i >= len(widths) {
				widths = append(widths, 0)
			}

			widths[i] = max(widths[i], utf8.RuneCountInString(c))
		}
	}

	var b strings.Builder

	for ri, r := range rows {
		for ci, c := range r {
			text := c

			if paint != nil {
				if st, ok := paint(ri, ci, c); ok {
					text = Paint(color, st, c)
				}
			}

			b.WriteString(text)

			if ci < len(r)-1 {
				b.WriteString(strings.Repeat(" ", widths[ci]-utf8.RuneCountInString(c)+2))
			}
		}

		b.WriteByte('\n')
	}

	_, err := fmt.Fprint(w, b.String())

	return err
}
