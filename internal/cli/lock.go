package cli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/week-book/gir/internal/git"
	"github.com/week-book/gir/internal/lock"
	"github.com/week-book/gir/internal/manifest"
	"github.com/week-book/gir/internal/report"
	"github.com/week-book/gir/internal/runner"
)

func newLockCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "lock",
		Short: "Зафиксировать ветки и SHA репозиториев в .gir/lock.yaml",
		Long: `Записывает для каждого клонированного репозитория текущую ветку и SHA коммита HEAD в
локальный .gir/lock.yaml (в git он не коммитится). Потом gir sync --locked приводит репозитории
к этим коммитам. Незакоммиченные изменения в lock не попадают. Репозитории без клона и пустые
репозитории пропускаются или дают ошибку, а их прежние записи в lock сохраняются.
С --repo и --tag обновляются только выбранные репозитории. Сеть не используется.`,
		Args: cobra.NoArgs,
		RunE: runLock,
	}

	addSelectFlags(cmd)
	addRunFlags(cmd)
	addDryRunFlag(cmd)

	return cmd
}

// lockResult — результат по одному репозиторию и запись для lock-файла.
type lockResult struct {
	out   outcome
	entry *lock.Entry
}

func runLock(cmd *cobra.Command, _ []string) error {
	e, err := loadManifest(cmd)
	if err != nil {
		return err
	}

	repos, err := selectRepos(cmd, e.m.Repos, plainRepo)
	if err != nil {
		return err
	}

	jobs, err := e.jobs(cmd)
	if err != nil {
		return err
	}

	dry, _ := cmd.Flags().GetBool(flagDryRun)
	asJSON, _ := cmd.Flags().GetBool(flagJSON)

	results := runner.Map(cmd.Context(), jobs, repos, func(ctx context.Context, r manifest.Repo) lockResult {
		return lockRepo(ctx, e, r, dry)
	})

	lk := e.loadLockForUpdate(cmd)

	outs := make([]outcome, 0, len(results))

	for i, res := range results {
		outs = append(outs, res.out)

		if res.entry != nil {
			lk.Repos[repos[i].Name] = *res.entry
		}
	}

	if !dry {
		for name := range lk.Repos {
			if _, ok := e.m.Repo(name); !ok {
				delete(lk.Repos, name)
			}
		}

		if err = lock.Save(e.ws.LockPath(), lk); err != nil {
			return fmt.Errorf("запись %s: %w", e.ws.LockPath(), err)
		}
	}

	return finish(cmd, outs, asJSON)
}

// loadLockForUpdate читает прежний lock, чтобы сохранить записи невыбранных репозиториев.
// Повреждённый файл заменяется новым (с предупреждением): состояние восстановимо.
func (e *env) loadLockForUpdate(cmd *cobra.Command) *lock.Lock {
	old, err := lock.Load(e.ws.LockPath())

	switch {
	case err == nil:
		old.Created = time.Now().UTC().Format(time.RFC3339)
		return old
	case !errors.Is(err, lock.ErrNotFound):
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "gir: предупреждение: прежний lock-файл не прочитан и будет заменён:", err)
	}

	return lock.New(time.Now())
}

func lockRepo(ctx context.Context, e *env, r manifest.Repo, dry bool) lockResult {
	dir, early := e.openClone(ctx, r)
	if early != nil {
		return lockResult{out: *early}
	}

	sha, err := e.git.HeadSHA(ctx, dir)
	if err != nil {
		return lockResult{out: result(r.Name, report.Fail, "нет коммитов: нечего фиксировать")}
	}

	branch, err := e.git.CurrentBranch(ctx, dir)

	switch {
	case errors.Is(err, git.ErrDetached):
		branch = ""
	case err != nil:
		return lockResult{out: failure(r.Name, err)}
	}

	d, err := e.git.Status(ctx, dir)
	if err != nil {
		return lockResult{out: failure(r.Name, err)}
	}

	what := fmt.Sprintf("%s: %s", branch, short(sha))
	if branch == "" {
		what = fmt.Sprintf("detached HEAD: %s", short(sha))
	}

	if d.Modified > 0 {
		what += fmt.Sprintf(" (есть локальные изменения: %d, в lock не попадают)", d.Modified)
	}

	if dry {
		what = "план: записать " + what
	}

	return lockResult{out: result(r.Name, report.OK, "%s", what), entry: &lock.Entry{Branch: branch, SHA: sha}}
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}

	return sha
}
