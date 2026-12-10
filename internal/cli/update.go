package cli

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/week-book/gir/internal/git"
	"github.com/week-book/gir/internal/manifest"
	"github.com/week-book/gir/internal/report"
	"github.com/week-book/gir/internal/runner"
)

// mode — что именно делает команда обновления.
type mode int

const (
	modeFetch mode = iota // только fetch --prune
	modePull              // fetch и fast-forward существующих клонов
	modeSync              // pull, а недостающие репозитории клонируются
)

func newSyncCmd() *cobra.Command {
	cmd := newUpdateCmd(modeSync, "sync", "Клонировать недостающие репозитории и безопасно обновить остальные",
		`Недостающие репозитории клонируются и переключаются на базовую ветку. У остальных выполняется
fetch --prune и fast-forward текущей ветки. Репозитории с локальными изменениями, расхождением,
detached HEAD или без upstream пропускаются с пояснением; остальные обрабатываются как обычно.

С --locked репозитории приводятся к коммитам из .gir/lock.yaml (см. gir lock): ветка получает
fast-forward до зафиксированного SHA, а если ветка впереди или разошлась, HEAD отсоединяется на
этом SHA; ветки назад не двигаются. fetch выполняется только если коммита нет локально.`)

	cmd.Flags().Bool(flagLocked, false, "привести репозитории к коммитам из .gir/lock.yaml")

	return cmd
}

func newPullCmd() *cobra.Command {
	return newUpdateCmd(modePull, "pull", "Получить изменения и сделать fast-forward текущей ветки",
		`Как sync, но не клонирует: репозиторий без клона пропускается.`)
}

func newFetchCmd() *cobra.Command {
	return newUpdateCmd(modeFetch, "fetch", "Получить изменения с remote (fetch --prune), рабочие деревья не меняются",
		`Выполняет git fetch --prune origin в выбранных репозиториях. Репозиторий без клона пропускается.`)
}

func newUpdateCmd(m mode, use, short, long string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Long:  long,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runUpdate(cmd, m)
		},
	}

	addSelectFlags(cmd)
	addRunFlags(cmd)
	addDryRunFlag(cmd)

	return cmd
}

// outcome — результат по одному репозиторию и предупреждения для stderr.
type outcome struct {
	entry    report.Entry
	warnings []string
}

func runUpdate(cmd *cobra.Command, m mode) error {
	e, err := load(cmd)
	if err != nil {
		return err
	}

	if locked, _ := cmd.Flags().GetBool(flagLocked); locked {
		return runSyncLocked(cmd, e)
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
		return updateRepo(ctx, e, r, m, dry)
	})

	return finish(cmd, outs, asJSON)
}

// finish печатает предупреждения (stderr) и отчёт (stdout), возвращает код.
func finish(cmd *cobra.Command, outs []outcome, asJSON bool) error {
	var rep report.Report

	for _, o := range outs {
		for _, w := range o.warnings {
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "gir: предупреждение:", w)
		}

		rep.Entries = append(rep.Entries, o.entry)
	}

	if err := rep.Write(cmd.OutOrStdout(), asJSON); err != nil {
		return err
	}

	if rep.Failed() {
		return ErrRepoFailed
	}

	return nil
}

func result(repo string, res report.Result, details string, a ...any) outcome {
	return outcome{entry: report.Entry{Repo: repo, Result: res, Details: fmt.Sprintf(details, a...)}}
}

func failure(repo string, err error) outcome {
	return result(repo, report.Fail, "%s", report.Line(err.Error()))
}

// cloneState описывает, есть ли у репозитория клон.
type cloneState int

const (
	stateMissing cloneState = iota // каталога нет или он пуст
	stateNotRepo                   // каталог не пуст и не является репозиторием
	stateCloned
)

func (e *env) cloneState(ctx context.Context, dir string) (cloneState, error) {
	entries, err := os.ReadDir(dir)

	switch {
	case errors.Is(err, os.ErrNotExist):
		return stateMissing, nil
	case err != nil:
		return stateMissing, err
	case e.git.IsRepo(ctx, dir):
		return stateCloned, nil
	case len(entries) == 0:
		return stateMissing, nil
	}

	return stateNotRepo, nil
}

func updateRepo(ctx context.Context, e *env, r manifest.ResolvedRepo, m mode, dry bool) outcome {
	dir := e.dir(r.Repo)

	state, err := e.cloneState(ctx, dir)
	if err != nil {
		return failure(r.Name, err)
	}

	switch state {
	case stateNotRepo:
		return result(r.Name, report.Fail, "каталог %s существует, но не является git-репозиторием", e.m.RelDir(r.Repo))
	case stateMissing:
		if m != modeSync {
			return result(r.Name, report.Skip, "не клонирован (его клонирует gir sync)")
		}

		return cloneRepo(ctx, e, r, dir, dry)
	}

	origin, err := e.git.RemoteURL(ctx, dir, defaultRemote)
	if err != nil {
		return result(r.Name, report.Fail, "у клона нет remote %s", defaultRemote)
	}

	out := updateClone(ctx, e, r, dir, m, dry)

	if origin != r.Address {
		out.warnings = append(out.warnings, fmt.Sprintf("%s: origin (%s) не совпадает с ожидаемым адресом (%s); origin не меняется", r.Name, origin, r.Address))
	}

	return out
}

func cloneRepo(ctx context.Context, e *env, r manifest.ResolvedRepo, dir string, dry bool) outcome {
	if dry {
		return result(r.Name, report.OK, "план: клонировать в %s, ветка %s", e.m.RelDir(r.Repo), r.Branch)
	}

	if err := e.git.Clone(ctx, r.Address, dir, r.Branch); err != nil {
		return failure(r.Name, err)
	}

	return result(r.Name, report.OK, "клонирован, ветка %s", r.Branch)
}

func updateClone(ctx context.Context, e *env, r manifest.ResolvedRepo, dir string, m mode, dry bool) outcome {
	if m == modeFetch {
		if dry {
			return result(r.Name, report.OK, "план: fetch --prune")
		}

		if err := e.git.Fetch(ctx, dir); err != nil {
			return failure(r.Name, err)
		}

		return result(r.Name, report.OK, "fetch выполнен")
	}

	// Проверки без сети: так пропущенные репозитории не трогают remote.
	branch, err := e.git.CurrentBranch(ctx, dir)

	switch {
	case errors.Is(err, git.ErrDetached):
		return result(r.Name, report.Skip, "detached HEAD")
	case err != nil:
		return failure(r.Name, err)
	}

	if _, err = e.git.AheadBehind(ctx, dir); errors.Is(err, git.ErrNoUpstream) {
		return result(r.Name, report.Skip, "%s: у ветки нет upstream", branch)
	} else if err != nil {
		return failure(r.Name, err)
	}

	d, err := e.git.Status(ctx, dir)
	if err != nil {
		return failure(r.Name, err)
	}

	if d.Modified > 0 {
		return result(r.Name, report.Skip, "есть локальные изменения (%d)", d.Modified)
	}

	if dry {
		return result(r.Name, report.OK, "план: fetch --prune и fast-forward ветки %s", branch)
	}

	if err = e.git.Fetch(ctx, dir); err != nil {
		return failure(r.Name, err)
	}

	return fastForward(ctx, e, r.Name, dir, branch)
}

func fastForward(ctx context.Context, e *env, name, dir, branch string) outcome {
	ab, err := e.git.AheadBehind(ctx, dir)

	switch {
	case errors.Is(err, git.ErrNoUpstream):
		return result(name, report.Skip, "%s: ветка удалена на remote, upstream недоступен", branch)
	case err != nil:
		return failure(name, err)
	case ab.Ahead > 0 && ab.Behind > 0:
		return result(name, report.Skip, "%s: расхождение с upstream (+%d/-%d), нужен ручной merge или rebase", branch, ab.Ahead, ab.Behind)
	case ab.Behind == 0 && ab.Ahead > 0:
		return result(name, report.OK, "%s: нет новых коммитов (локально впереди на %d)", branch, ab.Ahead)
	case ab.Behind == 0:
		return result(name, report.OK, "%s: актуален", branch)
	}

	if err = e.git.MergeFFOnly(ctx, dir); err != nil {
		return failure(name, err)
	}

	return result(name, report.OK, "%s: +%s", branch, plural(ab.Behind))
}

func plural(n int) string {
	if n == 1 {
		return "1 commit"
	}

	return fmt.Sprintf("%d commits", n)
}
