package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/spf13/cobra"

	"github.com/week-book/gir/internal/manifest"
	"github.com/week-book/gir/internal/report"
	"github.com/week-book/gir/internal/runner"
)

func newExecCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "exec [флаги] -- <команда> [аргументы...]",
		Short: "Выполнить команду в каждом выбранном репозитории",
		Long: `Запускает команду без shell в каталоге каждого выбранного клона (по умолчанию всех),
параллельно (--jobs). В окружение добавляются GIR_REPO (имя репозитория) и GIR_ROOT
(корень workspace). Вывод (stdout и stderr вместе) собирается и печатается по репозиториям
после завершения; в --json он лежит в поле output. Ненулевой код возврата — ошибка этого
репозитория, остальные выполняются. Команда должна идти после --; для shell-конструкций
используйте sh -c '...'. Лимит --timeout на exec не действует.`,
		Example: `  gir exec -- git log -1 --oneline
  gir exec --tag frontend -- npm test
  gir exec -- sh -c 'echo "$GIR_REPO: $(git rev-parse --short HEAD)"'`,
		Args: func(cmd *cobra.Command, args []string) error {
			if cmd.ArgsLenAtDash() != 0 || len(args) == 0 {
				return errors.New("укажите команду после --: gir exec -- <команда> [аргументы...]")
			}

			return nil
		},
		RunE: runExec,
	}

	addSelectFlags(cmd)
	addRunFlags(cmd)
	addDryRunFlag(cmd)

	return cmd
}

func runExec(cmd *cobra.Command, args []string) error {
	e, err := load(cmd)
	if err != nil {
		return err
	}

	repos, err := selectRepos(cmd, e.repos, resolvedRepo)
	if err != nil {
		return err
	}

	jobs, err := e.jobs(cmd)
	if err != nil {
		return err
	}

	dry, _ := cmd.Flags().GetBool(flagDryRun)
	asJSON, _ := cmd.Flags().GetBool(flagJSON)

	outs := runner.Map(cmd.Context(), jobs, repos, func(ctx context.Context, r manifest.ResolvedRepo) outcome {
		return execRepo(ctx, e, r, args, dry)
	})

	return finish(cmd, outs, asJSON)
}

func execRepo(ctx context.Context, e *env, r manifest.ResolvedRepo, args []string, dry bool) outcome {
	dir, done := e.openRepo(ctx, r)
	if done != nil {
		return *done
	}

	if dry {
		return result(r.Name, report.OK, "план: %s", strings.Join(args, " "))
	}

	c := exec.CommandContext(ctx, args[0], args[1:]...) //nolint:gosec // запуск команды пользователя — назначение exec
	c.Dir = dir
	c.Env = append(os.Environ(), "GIR_REPO="+r.Name, "GIR_ROOT="+e.ws.Root)

	// Один буфер для обоих потоков сохраняет порядок вывода.
	var buf bytes.Buffer

	c.Stdout = &buf
	c.Stderr = &buf

	err := c.Run()
	o := outcome{entry: report.Entry{Repo: r.Name, Output: buf.String()}}

	var exitErr *exec.ExitError

	switch {
	case err == nil:
		o.entry.Result, o.entry.Details = report.OK, "выполнено"
	case errors.As(err, &exitErr):
		o.entry.Result, o.entry.Details = report.Fail, fmt.Sprintf("код возврата %d", exitErr.ExitCode())
	default:
		o.entry.Result, o.entry.Details = report.Fail, report.Line(err.Error())
	}

	return o
}
