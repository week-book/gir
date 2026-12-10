// Package cli разбирает аргументы и вызывает команды gir.
package cli

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/week-book/gir/internal/git"
)

// Коды возврата, см. docs/spec.md.
const (
	ExitOK     = 0 // ошибок нет, пропуски допустимы
	ExitFailed = 1 // операция не удалась хотя бы в одном репозитории
	ExitUsage  = 2 // неверные аргументы или конфигурация
)

// ErrRepoFailed возвращают команды, если упал хотя бы один репозиторий.
var ErrRepoFailed = errors.New("операция завершилась ошибкой в части репозиториев")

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
	if err != nil {
		// Если не удалось записать даже в stderr, сообщить об этом некуда.
		_, _ = fmt.Fprintln(stderr, "gir:", err)
	}

	return exitCode(err)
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
		Args:          cobra.NoArgs,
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
		newLockCmd(), newBundleCmd())

	return root
}
