package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
)

// WriteReference печатает справочник команд в Markdown. Текст берётся из описаний cobra
// (Use, Short, Long, Example, флаги), поэтому справочник не расходится со справкой `gir --help`.
// Файл docs/commands.md создаётся командой `make docs`; тест следит, чтобы он был актуален.
func WriteReference(w io.Writer) error {
	root := newRootCmd("dev")

	var b strings.Builder

	b.WriteString("# Справочник команд gir\n\n")
	b.WriteString("<!-- Файл создаётся командой `make docs` из описаний команд; вручную не редактируйте. -->\n\n")
	b.WriteString("Те же тексты выводит `gir <команда> --help`. Точное поведение, коды возврата и формат вывода — в [spec.md](spec.md).\n\n")
	b.WriteString("Общий флаг для всех команд: `--timeout <длительность>` — лимит на одну git-операцию (по умолчанию `10m`).\n")
	b.WriteString("Коды возврата: `0` — успех (пропуски допустимы), `1` — ошибка хотя бы в одном репозитории, `2` — неверные аргументы или конфигурация.\n\n")

	cmds := referenceCommands(root)

	b.WriteString("## Команды\n\n")

	for _, c := range cmds {
		fmt.Fprintf(&b, "- [`%s`](#%s) — %s\n", c.CommandPath(), anchor(c.CommandPath()), c.Short)
	}

	b.WriteString("\n")

	for _, c := range cmds {
		writeCommand(&b, c)
	}

	_, err := io.WriteString(w, b.String())

	return err
}

// referenceCommands возвращает команды в порядке справки, кроме корня, help и скрытых.
func referenceCommands(root *cobra.Command) []*cobra.Command {
	var out []*cobra.Command

	var visit func(c *cobra.Command)

	visit = func(c *cobra.Command) {
		for _, sub := range c.Commands() {
			if sub.Hidden || sub.Name() == "help" {
				continue
			}

			out = append(out, sub)
			visit(sub)
		}
	}

	visit(root)

	return out
}

func writeCommand(b *strings.Builder, c *cobra.Command) {
	fmt.Fprintf(b, "## %s\n\n%s\n\n", c.CommandPath(), c.Short)

	if long := strings.TrimSpace(c.Long); long != "" && long != c.Short {
		b.WriteString(long + "\n\n")
	}

	fmt.Fprintf(b, "```\n%s\n```\n\n", c.UseLine())

	if c.HasAvailableSubCommands() {
		b.WriteString("Подкоманды: ")

		var names []string

		for _, sub := range c.Commands() {
			if !sub.Hidden && sub.Name() != "help" {
				names = append(names, "`"+sub.CommandPath()+"`")
			}
		}

		b.WriteString(strings.Join(names, ", ") + ".\n\n")
	}

	if c.HasAvailableLocalFlags() {
		fmt.Fprintf(b, "Флаги:\n\n```\n%s\n```\n\n", strings.TrimRight(c.LocalFlags().FlagUsages(), "\n"))
	}

	if ex := strings.TrimRight(c.Example, "\n"); ex != "" {
		fmt.Fprintf(b, "Примеры:\n\n```\n%s\n```\n\n", ex)
	}
}

// anchor строит якорь заголовка по правилам GitHub: нижний регистр, пробелы — дефисы.
func anchor(title string) string {
	return strings.ReplaceAll(strings.ToLower(title), " ", "-")
}
