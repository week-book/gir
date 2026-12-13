// Package cli разбирает аргументы и вызывает команды gir.
package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/week-book/gir/internal/git"
)

// Коды возврата, см. docs/spec.md.
const (
	ExitOK     = 0 // ошибок нет, пропуски допустимы
	ExitFailed = 1 // операция не удалась хотя бы в одном репозитории
	ExitUsage  = 2 // неверные аргументы или конфигурация
)

// ErrRepoFailed возвращают команды, если упал хотя бы один репозиторий. Причины
// уже выведены в отчёте, поэтому сама ошибка ничего не печатает: нужен только код 1.
var ErrRepoFailed = errors.New("операция завершилась ошибкой в части репозиториев")

// usageError — неверные аргументы или флаги: код 2 и подсказка про --help.
type usageError struct {
	cmd  string // путь команды, например «gir sync»
	msg  string
	hint string // необязательная дополнительная строка
}

func (e *usageError) Error() string { return e.msg }

// Run выполняет команду и возвращает код возврата процесса.
func Run(version string, args []string, stdout, stderr io.Writer) int {
	return RunIn(version, args, os.Stdin, stdout, stderr)
}

// RunIn — как Run, но со своим стандартным вводом (для подтверждений).
func RunIn(version string, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	cmd := newRootCmd(version)
	cmd.SetArgs(args)
	cmd.SetIn(stdin)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)

	err := cmd.Execute()
	reportError(stderr, err)

	return exitCode(err)
}

// reportError выводит ошибку верхнего уровня в едином виде: «gir: сообщение»,
// для ошибок использования — ещё подсказка.
func reportError(stderr io.Writer, err error) {
	if err == nil || errors.Is(err, ErrRepoFailed) {
		return
	}

	printError(stderr, err)

	var ue *usageError
	if errors.As(err, &ue) {
		if ue.hint != "" {
			_, _ = fmt.Fprintln(stderr, ue.hint)
		}

		_, _ = fmt.Fprintf(stderr, "Справка: %s --help\n", ue.cmd)
	}
}

func exitCode(err error) int {
	switch {
	case err == nil:
		return ExitOK
	case errors.Is(err, ErrRepoFailed), errors.Is(err, ErrComposeFailed):
		return ExitFailed
	default:
		return ExitUsage
	}
}

func newRootCmd(version string) *cobra.Command {
	root := &cobra.Command{
		Use:           "gir",
		Short:         "Работа с набором git-репозиториев как с единой системой",
		Version:       version,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}

	root.PersistentFlags().Duration(flagTimeout, git.DefaultTimeout, "лимит на одну git-операцию")
	root.AddCommand(newInitCmd(), newStatusCmd(), newDoctorCmd(), newSyncCmd(), newPullCmd(), newFetchCmd(), newPushCmd(),
		newBranchCmd(), newCheckoutCmd(), newCommitCmd(), newExecCmd(),
		newUpCmd(), newDownCmd(), newPsCmd(), newLogsCmd(),
		newLockCmd(), newBundleCmd(), newCompletionCmd())

	localize(root)

	return root
}

// localize приводит сообщения cobra к единому виду: русские тексты справки и ошибки
// использования с кодом 2, подсказкой и «Справка: gir <команда> --help».
func localize(root *cobra.Command) {
	root.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		return &usageError{cmd: c.CommandPath(), msg: translateFlagError(err.Error())}
	})

	root.SetHelpCommand(&cobra.Command{
		Use:   "help [команда]",
		Short: "Справка по команде",
		Long:  "Справка по любой команде: gir help sync.",
		RunE: func(c *cobra.Command, args []string) error {
			target, _, err := c.Root().Find(args)
			if target == nil || err != nil || (target == c.Root() && len(args) > 0) {
				return &usageError{cmd: "gir", msg: fmt.Sprintf("неизвестная команда %q", strings.Join(args, " "))}
			}

			return target.Help()
		},
	})

	root.SuggestionsMinimumDistance = 2
	root.SetUsageTemplate(usageTemplate)
	root.InitDefaultHelpFlag()
	root.InitDefaultVersionFlag()

	walk(root, func(c *cobra.Command) {
		c.InitDefaultHelpFlag()

		if f := c.Flags().Lookup("help"); f != nil {
			f.Usage = "справка по команде " + c.Name()
		}

		if f := c.Flags().Lookup("version"); f != nil {
			f.Usage = "показать версию"
		}

		c.Args = wrapArgs(c.Args)
	})
}

func walk(c *cobra.Command, fn func(*cobra.Command)) {
	fn(c)

	for _, sub := range c.Commands() {
		walk(sub, fn)
	}
}

// wrapArgs оборачивает проверку позиционных аргументов: русский текст и код 2.
// nil (по умолчанию в cobra) для команды без подкоманд означает «аргументов нет».
func wrapArgs(orig cobra.PositionalArgs) cobra.PositionalArgs {
	if orig == nil {
		orig = cobra.NoArgs
	}

	return func(cmd *cobra.Command, args []string) error {
		err := orig(cmd, args)
		if err == nil {
			return nil
		}

		ue := &usageError{cmd: cmd.CommandPath()}

		switch {
		case strings.HasPrefix(err.Error(), "unknown command"):
			bad := ""
			if len(args) > 0 {
				bad = args[0]
			}

			if cmd.HasSubCommands() {
				ue.msg = fmt.Sprintf("неизвестная команда %q", bad)
				if s := cmd.SuggestionsFor(bad); len(s) > 0 {
					ue.hint = "Возможно, вы имели в виду: " + strings.Join(s, ", ")
				}
			} else {
				ue.msg = fmt.Sprintf("лишний аргумент %q: команда не принимает аргументов", bad)
			}
		default:
			ue.msg = translateArgsError(err.Error())
		}

		return ue
	}
}

// usageTemplate — русский вариант стандартного шаблона cobra.
const usageTemplate = `{{if .Runnable}}Использование:
  {{.UseLine}}
{{end}}{{if .HasAvailableSubCommands}}{{if not .Runnable}}Использование:
  {{.CommandPath}} [команда]
{{end}}
Команды:
{{range .Commands}}{{if (or .IsAvailableCommand (eq .Name "help"))}}  {{rpad .Name .NamePadding}} {{.Short}}
{{end}}{{end}}{{end}}{{if .HasExample}}
Примеры:
{{.Example}}
{{end}}{{if .HasAvailableLocalFlags}}
Флаги:
{{.LocalFlags.FlagUsages | trimTrailingWhitespaces}}
{{end}}{{if .HasAvailableInheritedFlags}}
Общие флаги:
{{.InheritedFlags.FlagUsages | trimTrailingWhitespaces}}
{{end}}{{if .HasAvailableSubCommands}}
Подробнее о команде: {{.CommandPath}} [команда] --help
{{end}}`
