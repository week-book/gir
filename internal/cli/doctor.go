package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/week-book/gir/internal/compose"
	"github.com/week-book/gir/internal/git"
	"github.com/week-book/gir/internal/manifest"
	"github.com/week-book/gir/internal/runner"
	"github.com/week-book/gir/internal/workspace"
)

// dockerBin — исполняемый файл docker; переменная нужна тестам.
var dockerBin = "docker"

type checkResult string

const (
	resOK   checkResult = "ok"
	resWarn checkResult = "warn"
	resFail checkResult = "fail"
)

type check struct {
	name    string
	result  checkResult
	details string
}

func newDoctorCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Проверить git, docker compose и доступ к remote",
		Long: `Проверяет версию git, наличие docker compose (отсутствие — предупреждение), доступ к
remote каждого репозитория (git ls-remote), откуда взят адрес и совпадает ли с ним origin.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			g, err := gitClient(cmd)
			if err != nil {
				return err
			}

			e := &env{git: g}

			cwd, err := os.Getwd()
			if err != nil {
				return err
			}

			if _, findErr := workspace.Find(cwd); findErr == nil {
				if e, err = load(cmd); err != nil {
					return err
				}
			} else if !errors.Is(findErr, workspace.ErrNotFound) {
				return findErr
			}

			if e.ws != nil {
				if e.repos, err = selectRepos(cmd, e.repos, resolvedRepo); err != nil {
					return err
				}

				if e.jobsN, err = e.jobs(cmd); err != nil {
					return err
				}
			}

			return runDoctor(cmd.Context(), cmd.OutOrStdout(), e)
		},
	}

	addSelectFlags(cmd)
	cmd.Flags().IntP(flagJobs, "j", 0, "число параллельных проверок remote")

	return cmd
}

func runDoctor(ctx context.Context, stdout io.Writer, e *env) error {
	dc := checkDocker(ctx)
	checks := []check{checkGit(ctx, e.git), dc}

	if dc.result == resOK {
		checks = append(checks, checkDockerDaemon(ctx))
	}

	if e.ws == nil {
		checks = append(checks, check{"workspace", resWarn, "gir.yaml не найден: проверка репозиториев пропущена"})
	} else {
		checks = append(checks, checkCompose(e))
		checks = append(checks, checkRepos(ctx, e)...)
	}

	counts := map[checkResult]int{}

	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "CHECK\tRESULT\tDETAILS")

	for _, c := range checks {
		counts[c.result]++

		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\n", c.name, c.result, c.details)
	}

	if err := tw.Flush(); err != nil {
		return err
	}

	_, _ = fmt.Fprintf(stdout, "\nok: %d, warn: %d, fail: %d\n", counts[resOK], counts[resWarn], counts[resFail])

	if counts[resFail] > 0 {
		return ErrRepoFailed
	}

	return nil
}

func checkGit(ctx context.Context, g *git.Client) check {
	v, err := g.Version(ctx)

	switch {
	case err != nil:
		return check{"git", resFail, "не удалось определить версию: " + firstLine(err.Error())}
	case !v.AtLeast(git.MinVersion):
		return check{"git", resFail, fmt.Sprintf("версия %s старше минимальной %s", v, git.MinVersion)}
	}

	return check{"git", resOK, v.String()}
}

func checkDocker(ctx context.Context) check {
	const name = "docker compose"

	if _, err := exec.LookPath(dockerBin); err != nil {
		return check{name, resWarn, "docker не найден (нужен только для up/down)"}
	}

	out, err := exec.CommandContext(ctx, dockerBin, "compose", "version", "--short").Output() //nolint:gosec // dockerBin — константа или тестовая подмена
	if err != nil {
		return check{name, resWarn, "docker compose недоступен (нужен только для up/down)"}
	}

	v := strings.TrimPrefix(strings.TrimSpace(string(out)), "v")

	major, _, _ := strings.Cut(v, ".")
	if n, convErr := strconv.Atoi(major); convErr != nil || n < 2 {
		return check{name, resWarn, fmt.Sprintf("версия %q: нужен compose v2 или новее", v)}
	}

	return check{name, resOK, v}
}

func checkDockerDaemon(ctx context.Context) check {
	const name = "docker daemon"

	v, err := compose.ServerVersion(ctx, dockerBin)
	if err != nil {
		return check{name, resWarn, firstLine(err.Error()) + " (нужен для up/down/ps/logs)"}
	}

	return check{name, resOK, "работает, сервер " + v}
}

// checkCompose проверяет, что up сможет стартовать: есть compose-файлы, у сервисов
// с build клонированы репозитории и есть Dockerfile, виден файл окружения.
func checkCompose(e *env) check {
	const name = "compose"

	cfg, plan, err := e.composeConfig(false)
	if err != nil {
		return check{name, resWarn, firstLine(err.Error())}
	}

	if err := compose.CheckFiles(cfg.Files, e.ws.Root, "создать: gir init --compose"); err != nil {
		return check{name, resWarn, firstLine(err.Error())}
	}

	problems, err := compose.CheckBuilds(cfg.Files, e.repoDirs())
	if err != nil {
		return check{name, resWarn, firstLine(err.Error())}
	}

	if len(problems) > 0 {
		parts := make([]string, len(problems))
		for i, p := range problems {
			parts[i] = p.String()
		}

		return check{name, resWarn, strings.Join(parts, "; ")}
	}

	details := strings.Join(e.m.Compose.Files, ", ")

	switch {
	case plan.Path != "":
		details += "; " + e.relPath(plan.Path)
	default:
		if full, planErr := compose.PlanEnv(e.ws.Root, e.m.Compose.EnvFile, false); planErr == nil && full.Create {
			details += "; нет " + e.relPath(full.Path) + ": gir up создаст его из " + e.relPath(full.Example)
		}
	}

	return check{name, resOK, details}
}

func checkRepos(ctx context.Context, e *env) []check {
	return runner.Map(ctx, e.jobsN, e.repos, func(ctx context.Context, r manifest.ResolvedRepo) check {
		return checkRepo(ctx, e, r)
	})
}

func checkRepo(ctx context.Context, e *env, r manifest.ResolvedRepo) check {
	c := check{name: r.Name, result: resOK, details: "доступен; адрес: " + string(r.Source)}

	if err := e.git.LsRemote(ctx, r.Address); err != nil {
		c.result = resFail
		c.details = firstLine(err.Error()) + "; адрес: " + string(r.Source)

		return c
	}

	dir := e.dir(r.Repo)
	if !e.git.IsRepo(ctx, dir) {
		return c
	}

	origin, err := e.git.RemoteURL(ctx, dir, "origin")

	switch {
	case err != nil:
		c.result = resWarn
		c.details += "; у клона нет origin"
	case origin != r.Address:
		c.result = resWarn
		c.details += fmt.Sprintf("; origin (%s) не совпадает с ожидаемым (%s)", origin, r.Address)
	}

	return c
}
