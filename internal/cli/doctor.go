package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/week-book/gir/internal/compose"
	"github.com/week-book/gir/internal/git"
	"github.com/week-book/gir/internal/manifest"
	"github.com/week-book/gir/internal/runner"
	"github.com/week-book/gir/internal/ui"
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
	Name    string      `json:"name"`
	Result  checkResult `json:"result"`
	Details string      `json:"details"`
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

			asJSON, _ := cmd.Flags().GetBool(flagJSON)

			return runDoctor(cmd.Context(), cmd.OutOrStdout(), e, asJSON)
		},
	}

	addSelectFlags(cmd)
	cmd.Flags().IntP(flagJobs, "j", 0, "число параллельных проверок remote")
	cmd.Flags().Bool(flagJSON, false, "машиночитаемый вывод")

	return cmd
}

func runDoctor(ctx context.Context, stdout io.Writer, e *env, asJSON bool) error {
	dc := checkDocker(ctx)
	checks := []check{checkGit(ctx, e.git), dc}

	if dc.Result == resOK {
		checks = append(checks, checkDockerDaemon(ctx))
	}

	if e.ws == nil {
		checks = append(checks, check{"workspace", resWarn, "gir.yaml не найден: проверка репозиториев пропущена"})
	} else {
		checks = append(checks, checkCompose(e))
		checks = append(checks, checkRepos(ctx, e)...)
	}

	counts := map[checkResult]int{}
	for _, c := range checks {
		counts[c.Result]++
	}

	var err error
	if asJSON {
		err = writeDoctorJSON(stdout, checks, counts)
	} else {
		err = writeDoctorTable(stdout, checks, counts)
	}

	if err != nil {
		return err
	}

	if counts[resFail] > 0 {
		return ErrRepoFailed
	}

	return nil
}

func writeDoctorJSON(w io.Writer, checks []check, counts map[checkResult]int) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)

	type summary struct {
		OK   int `json:"ok"`
		Warn int `json:"warn"`
		Fail int `json:"fail"`
	}

	return enc.Encode(struct {
		Checks  []check `json:"checks"`
		Summary summary `json:"summary"`
	}{checks, summary{counts[resOK], counts[resWarn], counts[resFail]}})
}

func writeDoctorTable(w io.Writer, checks []check, counts map[checkResult]int) error {
	color := ui.Enabled(w)
	table := [][]string{{"CHECK", "RESULT", "DETAILS"}}

	for _, c := range checks {
		table = append(table, []string{c.Name, string(c.Result), c.Details})
	}

	err := ui.Table(w, color, table, func(row, col int, cell string) (ui.Style, bool) {
		switch {
		case row == 0:
			return ui.Bold, true
		case col != 1:
			return "", false
		}

		switch checkResult(cell) {
		case resOK:
			return ui.Green, true
		case resWarn:
			return ui.Yellow, true
		case resFail:
			return ui.Red, true
		}

		return "", false
	})
	if err != nil {
		return err
	}

	fail := fmt.Sprintf("fail: %d", counts[resFail])
	if counts[resFail] > 0 {
		fail = ui.Paint(color, ui.Red, fail)
	}

	_, err = fmt.Fprintf(w, "\nok: %d, warn: %d, %s\n", counts[resOK], counts[resWarn], fail)

	return err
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
	c := check{Name: r.Name, Result: resOK, Details: "доступен; адрес: " + string(r.Source)}

	if err := e.git.LsRemote(ctx, r.Address); err != nil {
		c.Result = resFail
		c.Details = firstLine(err.Error()) + "; адрес: " + string(r.Source)

		return c
	}

	dir := e.dir(r.Repo)
	if !e.git.IsRepo(ctx, dir) {
		return c
	}

	origin, err := e.git.RemoteURL(ctx, dir, "origin")

	switch {
	case err != nil:
		c.Result = resWarn
		c.Details += "; у клона нет origin"
	case origin != r.Address:
		c.Result = resWarn
		c.Details += fmt.Sprintf("; origin (%s) не совпадает с ожидаемым (%s)", origin, r.Address)
	}

	return c
}
