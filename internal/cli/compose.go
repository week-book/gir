package cli

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/spf13/cobra"

	"github.com/week-book/gir/internal/compose"
)

// ErrComposeFailed возвращают up/down/ps/logs, если docker compose завершился с ошибкой.
var ErrComposeFailed = errors.New("docker compose завершился с ошибкой")

const (
	flagVolumes = "volumes"
	flagFollow  = "follow"
	flagTail    = "tail"
)

const composeArgsNote = `Имена сервисов и всё после -- передаются в docker compose как есть.`

func newUpCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "up [сервис...] [-- аргументы compose]",
		Short: "Собрать образы и запустить систему (docker compose up --build -d)",
		Long: `Запускает docker compose -p <имя из манифеста> -f <файлы> --env-file <файл> up --build -d.
Перед запуском проверяет: есть ли compose-файлы, клонированы ли репозитории и есть ли Dockerfile
у сервисов с build, работает ли docker. Если .env нет, а .env.example есть, .env создаётся из шаблона
(существующий файл не перезаписывается). ` + composeArgsNote,
		Example: `  gir sync && gir up
  gir up share-api
  gir up -- --force-recreate`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCompose(cmd, "up", args)
		},
	}

	addDryRunFlag(cmd)

	return cmd
}

func newDownCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "down [-- аргументы compose]",
		Short: "Остановить и удалить контейнеры системы (docker compose down)",
		Long: `Останавливает систему и удаляет контейнеры и сеть. Тома не удаляются, пока явно не указан
--volumes (или -v после --): это удаляет данные, поэтому требуется подтверждение (--yes).
` + composeArgsNote,
		Example: `  gir down
  gir down --volumes --yes`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if v, _ := cmd.Flags().GetBool(flagVolumes); v {
				args = append([]string{"--volumes"}, args...)
			}

			return runCompose(cmd, "down", args)
		},
	}

	cmd.Flags().Bool(flagVolumes, false, "удалить и тома (данные будут потеряны)")
	addDryRunFlag(cmd)
	addYesFlag(cmd)

	return cmd
}

func newPsCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "ps [-- аргументы compose]",
		Short:   "Показать состояние сервисов (docker compose ps)",
		Long:    "Показывает контейнеры системы. " + composeArgsNote,
		Example: "  gir ps\n  gir ps -- -a",
		Args:    cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCompose(cmd, "ps", args)
		},
	}
}

func newLogsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "logs [сервис...] [-- аргументы compose]",
		Short: "Показать логи сервисов (docker compose logs)",
		Long:  "Показывает логи системы или выбранных сервисов; -f следит за новыми строками (прервать — Ctrl+C). " + composeArgsNote,
		Example: `  gir logs --tail 100 share-api
  gir logs -f`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var pre []string

			if f, _ := cmd.Flags().GetBool(flagFollow); f {
				pre = append(pre, "--follow")
			}

			if t, _ := cmd.Flags().GetString(flagTail); t != "" {
				pre = append(pre, "--tail", t)
			}

			return runCompose(cmd, "logs", append(pre, args...))
		},
	}

	cmd.Flags().BoolP(flagFollow, "f", false, "следить за новыми строками")
	cmd.Flags().String(flagTail, "", "сколько последних строк показать у каждого сервиса (число или all)")

	return cmd
}

// removesVolumes сообщает, что аргументы compose down удаляют тома.
func removesVolumes(extra []string) bool {
	return slices.Contains(extra, "--volumes") || slices.Contains(extra, "-v")
}

func runCompose(cmd *cobra.Command, sub string, extra []string) error {
	e, err := loadManifest(cmd)
	if err != nil {
		return err
	}

	up := sub == "up"

	cfg, envPlan, err := e.composeConfig(up)
	if err != nil {
		return err
	}

	if err := compose.CheckFiles(cfg.Files, e.ws.Root, "создать: gir init --compose"); err != nil {
		return err
	}

	if up {
		problems, perr := compose.CheckBuilds(cfg.Files, e.repoDirs())
		if perr != nil {
			return perr
		}

		if len(problems) > 0 {
			return errors.New(compose.FormatProblems(problems))
		}
	}

	dry, _ := cmd.Flags().GetBool(flagDryRun)
	if dry {
		return composePlan(cmd, cfg, envPlan, sub, extra)
	}

	if sub == "down" && removesVolumes(extra) {
		yes, _ := cmd.Flags().GetBool(flagYes)

		ok, cerr := confirm(cmd, yes, "Удалить тома системы "+e.m.Name+"? Данные в них будут потеряны.")
		if cerr != nil {
			return cerr
		}

		if !ok {
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "отменено, ничего не изменено")
			return nil
		}
	}

	if err := compose.Preflight(cmd.Context(), dockerBin); err != nil {
		return err
	}

	if envPlan.Create {
		if err := envPlan.Apply(); err != nil {
			return fmt.Errorf("не удалось создать %s из шаблона: %w", e.relPath(envPlan.Path), err)
		}

		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "создан %s из %s: проверьте значения\n", e.relPath(envPlan.Path), e.relPath(envPlan.Example))
	}

	if err := cfg.Run(cmd.Context(), compose.IO{Out: cmd.OutOrStdout(), Err: cmd.ErrOrStderr()}, sub, extra...); err != nil {
		var ee *compose.ExitError
		if errors.As(err, &ee) {
			return fmt.Errorf("%w: код возврата %d", ErrComposeFailed, ee.Code)
		}

		return err
	}

	if up {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "готово: состояние — gir ps, логи — gir logs -f, остановка — gir down")
	}

	return nil
}

// composePlan печатает план для --dry-run: команду и создание .env.
func composePlan(cmd *cobra.Command, cfg compose.Config, envPlan compose.EnvPlan, sub string, extra []string) error {
	out := cmd.OutOrStdout()

	if envPlan.Create {
		_, _ = fmt.Fprintf(out, "план: создать %s из %s\n", envPlan.Path, envPlan.Example)
	}

	_, err := fmt.Fprintf(out, "план: %s\n", cfg.Command(sub, extra...))

	return err
}

// composeConfig собирает настройки docker compose из манифеста. Файл окружения
// создаётся из шаблона только для up; остальным командам, если файла нет, он не передаётся.
func (e *env) composeConfig(up bool) (compose.Config, compose.EnvPlan, error) {
	files := make([]string, 0, len(e.m.Compose.Files))

	for _, f := range e.m.Compose.Files {
		abs, err := e.ws.Abs(f)
		if err != nil {
			return compose.Config{}, compose.EnvPlan{}, err
		}

		files = append(files, abs)
	}

	plan, err := compose.PlanEnv(e.ws.Root, e.m.Compose.EnvFile, up)
	if err != nil {
		return compose.Config{}, compose.EnvPlan{}, err
	}

	if !up && plan.Create {
		plan = compose.EnvPlan{}
	}

	return compose.Config{
		Bin:     dockerBin,
		Project: e.m.Name,
		Dir:     e.ws.Root,
		Files:   files,
		EnvFile: plan.Path,
	}, plan, nil
}

// repoDirs возвращает клоны репозиториев манифеста.
func (e *env) repoDirs() []compose.RepoDir {
	dirs := make([]compose.RepoDir, len(e.m.Repos))
	for i, r := range e.m.Repos {
		dirs[i] = compose.RepoDir{Name: r.Name, Dir: e.dir(r)}
	}

	return dirs
}

// relPath показывает путь относительно корня workspace.
func (e *env) relPath(p string) string {
	if rel, err := filepath.Rel(e.ws.Root, p); err == nil {
		return rel
	}

	return p
}
