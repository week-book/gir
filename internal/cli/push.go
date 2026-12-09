package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/week-book/gir/internal/git"
	"github.com/week-book/gir/internal/manifest"
	"github.com/week-book/gir/internal/report"
	"github.com/week-book/gir/internal/runner"
)

const (
	flagSetUpstream = "set-upstream"
	defaultRemote   = "origin"
)

func newPushCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "push",
		Short: "Отправить коммиты текущих веток: план, подтверждение, затем push",
		Long: `Показывает план (репозиторий, ветка, remote, число коммитов) и спрашивает подтверждение.
Ветки без upstream пропускаются; с -u они отправляются в origin и получают upstream.
Без интерактивного ввода нужен --yes. Force push не используется: отклонённый сервером
push — ошибка этого репозитория, остальные отправляются.`,
		Args: cobra.NoArgs,
		RunE: runPush,
	}

	addSelectFlags(cmd)
	addRunFlags(cmd)
	addDryRunFlag(cmd)
	addYesFlag(cmd)
	cmd.Flags().BoolP(flagSetUpstream, "u", false, "отправлять ветки без upstream в origin и настраивать upstream")

	return cmd
}

// pushJob — запланированная отправка одного репозитория.
type pushJob struct {
	repo         manifest.ResolvedRepo
	dir          string
	branch       string
	remote       string
	remoteBranch string
	commits      int
	setUpstream  bool
}

// planned — итог этапа планирования: либо готовый результат, либо отправка.
type planned struct {
	done *outcome
	job  *pushJob
}

func runPush(cmd *cobra.Command, _ []string) error {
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
	setUp, _ := cmd.Flags().GetBool(flagSetUpstream)

	plans := runner.Map(cmd.Context(), jobs, repos, func(ctx context.Context, r manifest.ResolvedRepo) planned {
		return planPush(ctx, e, r, setUp)
	})

	var todo []*pushJob

	for _, p := range plans {
		if p.job != nil {
			todo = append(todo, p.job)
		}
	}

	if dry {
		return finish(cmd, dryRunPush(plans), asJSON)
	}

	if len(todo) > 0 {
		if err = printPlan(cmd, todo); err != nil {
			return err
		}

		if ok, cerr := confirm(cmd, yes, fmt.Sprintf("Отправить %d репозиториев?", len(todo))); cerr != nil {
			return cerr
		} else if !ok {
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "Отменено, ничего не отправлено.")
			return nil
		}
	}

	pushed := runner.Map(cmd.Context(), jobs, todo, func(ctx context.Context, j *pushJob) outcome {
		return doPush(ctx, e, j)
	})

	outs := make([]outcome, 0, len(plans))
	next := 0

	for _, p := range plans {
		if p.done != nil {
			outs = append(outs, *p.done)
			continue
		}

		outs = append(outs, pushed[next])
		next++
	}

	return finish(cmd, outs, asJSON)
}

func planPush(ctx context.Context, e *env, r manifest.ResolvedRepo, setUpstream bool) planned {
	done := func(o outcome) planned { return planned{done: &o} }

	dir := e.dir(r.Repo)

	state, err := e.cloneState(ctx, dir)

	switch {
	case err != nil:
		return done(failure(r.Name, err))
	case state == stateNotRepo:
		return done(result(r.Name, report.Fail, "каталог %s существует, но не является git-репозиторием", e.m.RelDir(r.Repo)))
	case state == stateMissing:
		return done(result(r.Name, report.Skip, "не клонирован (его клонирует gir sync)"))
	}

	if _, err = e.git.RemoteURL(ctx, dir, defaultRemote); err != nil {
		return done(result(r.Name, report.Fail, "у клона нет remote %s", defaultRemote))
	}

	branch, err := e.git.CurrentBranch(ctx, dir)

	switch {
	case errors.Is(err, git.ErrDetached):
		return done(result(r.Name, report.Skip, "detached HEAD"))
	case err != nil:
		return done(failure(r.Name, err))
	}

	j := &pushJob{repo: r, dir: dir, branch: branch}

	remote, remoteBranch, err := e.git.Upstream(ctx, dir, branch)

	switch {
	case errors.Is(err, git.ErrNoUpstream):
		if !setUpstream {
			return done(result(r.Name, report.Skip, "%s: у ветки нет upstream (для отправки нужен -u)", branch))
		}

		j.remote, j.remoteBranch, j.setUpstream = defaultRemote, branch, true
	case err != nil:
		return done(failure(r.Name, err))
	default:
		j.remote, j.remoteBranch = remote, remoteBranch
	}

	if j.commits, err = countCommits(ctx, e, j); err != nil {
		return done(failure(r.Name, err))
	}

	if j.commits == 0 && !j.setUpstream {
		return done(result(r.Name, report.Skip, "%s: нечего отправлять", branch))
	}

	return planned{job: j}
}

// countCommits считает, сколько коммитов уйдёт. Если upstream настроен, но
// ветки на remote нет (например, её удалили), считаем относительно всего remote.
func countCommits(ctx context.Context, e *env, j *pushJob) (int, error) {
	if !j.setUpstream {
		ab, err := e.git.AheadBehind(ctx, j.dir)
		if err == nil {
			return ab.Ahead, nil
		}

		if !errors.Is(err, git.ErrNoUpstream) {
			return 0, err
		}
	}

	return e.git.CountUnpushed(ctx, j.dir, j.remote)
}

func (j *pushJob) target() string { return j.remote + "/" + j.remoteBranch }

func (j *pushJob) describe() string {
	s := plural(j.commits)
	if j.setUpstream {
		s += ", новый upstream"
	}

	return s
}

func dryRunPush(plans []planned) []outcome {
	outs := make([]outcome, 0, len(plans))

	for _, p := range plans {
		if p.done != nil {
			outs = append(outs, *p.done)
			continue
		}

		j := p.job
		outs = append(outs, result(j.repo.Name, report.OK, "план: %s → %s (%s)", j.branch, j.target(), j.describe()))
	}

	return outs
}

func printPlan(cmd *cobra.Command, todo []*pushJob) error {
	tw := tabwriter.NewWriter(cmd.ErrOrStderr(), 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "PLAN\tBRANCH\tTARGET\tCOMMITS")

	for _, j := range todo {
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", j.repo.Name, j.branch, j.target(), j.describe())
	}

	return tw.Flush()
}

func doPush(ctx context.Context, e *env, j *pushJob) outcome {
	if err := e.git.Push(ctx, j.dir, j.remote, j.remoteBranch, j.setUpstream); err != nil {
		return failure(j.repo.Name, err)
	}

	return result(j.repo.Name, report.OK, "%s → %s: отправлено (%s)", j.branch, j.target(), j.describe())
}

// confirm спрашивает подтверждение. С yes вопрос не задаётся. Без терминала и
// без yes — ошибка конфигурации (код 2): ничего не выполнялось.
func confirm(cmd *cobra.Command, yes bool, question string) (bool, error) {
	if yes {
		return true, nil
	}

	in := cmd.InOrStdin()
	if !isTerminal(in) {
		return false, errors.New("нужно подтверждение, а ввод не интерактивный: укажите --yes или --dry-run")
	}

	_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "%s [y/N] ", question)

	line, _ := bufio.NewReader(in).ReadString('\n')

	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes", "д", "да":
		return true, nil
	}

	return false, nil
}
