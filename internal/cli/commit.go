package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/week-book/gir/internal/git"
	"github.com/week-book/gir/internal/manifest"
	"github.com/week-book/gir/internal/report"
	"github.com/week-book/gir/internal/runner"
)

const (
	flagMessage = "message"

	// maxListed — сколько файлов одного репозитория показывать в плане.
	maxListed = 20
)

func newCommitCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "commit -m <сообщение>",
		Short: "Закоммитить изменения во всех выбранных репозиториях с одним сообщением",
		Long: `Показывает репозитории с изменениями и их файлы, спрашивает подтверждение и делает
коммит с одним сообщением. По умолчанию коммитятся только изменения отслеживаемых файлов;
неотслеживаемые файлы показываются, но не добавляются: для них нужен -A. Репозитории без
изменений и с detached HEAD пропускаются. Хуки репозиториев выполняются; отклонённый хуком
коммит — ошибка этого репозитория, остальные коммитятся. Без интерактивного ввода нужен --yes.`,
		Args: cobra.NoArgs,
		RunE: runCommit,
	}

	addSelectFlags(cmd)
	addRunFlags(cmd)
	addDryRunFlag(cmd)
	addYesFlag(cmd)
	cmd.Flags().StringP(flagMessage, "m", "", "сообщение коммита (обязательно)")
	cmd.Flags().BoolP(flagAll, "A", false, "добавить и неотслеживаемые файлы")

	return cmd
}

// commitJob — запланированный коммит одного репозитория.
type commitJob struct {
	repo      manifest.ResolvedRepo
	dir       string
	branch    string
	tracked   []string
	untracked []string
}

// files — сколько файлов попадёт в коммит.
func (j *commitJob) files(all bool) int {
	if all {
		return len(j.tracked) + len(j.untracked)
	}

	return len(j.tracked)
}

type plannedCommit struct {
	done *outcome
	job  *commitJob
}

func runCommit(cmd *cobra.Command, _ []string) error {
	msg, _ := cmd.Flags().GetString(flagMessage)
	if strings.TrimSpace(msg) == "" {
		return fmt.Errorf("нужно сообщение коммита: -m <сообщение>")
	}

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
	yes, _ := cmd.Flags().GetBool(flagYes)
	asJSON, _ := cmd.Flags().GetBool(flagJSON)
	all, _ := cmd.Flags().GetBool(flagAll)

	plans := runner.Map(cmd.Context(), jobs, repos, func(ctx context.Context, r manifest.ResolvedRepo) plannedCommit {
		return planCommit(ctx, e, r, all)
	})

	var todo []*commitJob

	for _, p := range plans {
		if p.job != nil {
			todo = append(todo, p.job)
		}
	}

	if dry {
		return finish(cmd, dryRunCommit(plans, all), asJSON)
	}

	if len(todo) > 0 {
		printCommitPlan(cmd, todo, all)

		if ok, cerr := confirm(cmd, yes, fmt.Sprintf("Закоммитить в %d репозиториях?", len(todo))); cerr != nil {
			return cerr
		} else if !ok {
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "Отменено, ничего не закоммичено.")
			return nil
		}
	}

	committed := runner.Map(cmd.Context(), jobs, todo, func(ctx context.Context, j *commitJob) outcome {
		return doCommit(ctx, e, j, msg, all)
	})

	outs := make([]outcome, 0, len(plans))
	next := 0

	for _, p := range plans {
		if p.done != nil {
			outs = append(outs, *p.done)
			continue
		}

		outs = append(outs, committed[next])
		next++
	}

	return finish(cmd, outs, asJSON)
}

func planCommit(ctx context.Context, e *env, r manifest.ResolvedRepo, all bool) plannedCommit {
	done := func(o outcome) plannedCommit { return plannedCommit{done: &o} }

	dir, early := e.openRepo(ctx, r)
	if early != nil {
		return done(*early)
	}

	branch, err := e.git.CurrentBranch(ctx, dir)

	switch {
	case errors.Is(err, git.ErrDetached):
		return done(result(r.Name, report.Skip, "detached HEAD"))
	case err != nil:
		return done(failure(r.Name, err))
	}

	changes, err := e.git.Changes(ctx, dir)
	if err != nil {
		return done(failure(r.Name, err))
	}

	j := &commitJob{repo: r, dir: dir, branch: branch}

	for _, c := range changes {
		if c.Untracked {
			j.untracked = append(j.untracked, c.Path)
		} else {
			j.tracked = append(j.tracked, c.Path)
		}
	}

	switch {
	case j.files(all) > 0:
		return plannedCommit{job: j}
	case len(j.untracked) > 0:
		return done(result(r.Name, report.Skip, "%s: нет изменений отслеживаемых файлов (неотслеживаемых: %d, добавляются с -A)", branch, len(j.untracked)))
	}

	return done(result(r.Name, report.Skip, "%s: нет изменений", branch))
}

func (j *commitJob) describe(all bool) string {
	s := fmt.Sprintf("%s: %d файл(ов)", j.branch, j.files(all))

	if !all && len(j.untracked) > 0 {
		s += fmt.Sprintf(", неотслеживаемых без -A: %d", len(j.untracked))
	}

	return s
}

func dryRunCommit(plans []plannedCommit, all bool) []outcome {
	outs := make([]outcome, 0, len(plans))

	for _, p := range plans {
		if p.done != nil {
			outs = append(outs, *p.done)
			continue
		}

		outs = append(outs, result(p.job.repo.Name, report.OK, "план: коммит, %s", p.job.describe(all)))
	}

	return outs
}

// printCommitPlan выводит в stderr репозитории и файлы, которые попадут в коммит.
func printCommitPlan(cmd *cobra.Command, todo []*commitJob, all bool) {
	w := cmd.ErrOrStderr()

	for _, j := range todo {
		_, _ = fmt.Fprintf(w, "%s (%s)\n", j.repo.Name, j.describe(all))

		listed := 0
		show := func(prefix, path, note string) {
			if listed == maxListed {
				_, _ = fmt.Fprintf(w, "    … и ещё %d\n", len(j.tracked)+len(j.untracked)-maxListed)
			}

			listed++

			if listed > maxListed {
				return
			}

			_, _ = fmt.Fprintf(w, "  %s %s%s\n", prefix, path, note)
		}

		for _, p := range j.tracked {
			show("M", p, "")
		}

		for _, p := range j.untracked {
			if all {
				show("+", p, "")
			} else {
				show("?", p, " (не будет добавлен без -A)")
			}
		}
	}
}

func doCommit(ctx context.Context, e *env, j *commitJob, msg string, all bool) outcome {
	sha, err := e.git.Commit(ctx, j.dir, msg, all)
	if err != nil {
		return failure(j.repo.Name, err)
	}

	return result(j.repo.Name, report.OK, "%s: %s, %d файл(ов)", j.branch, sha, j.files(all))
}
