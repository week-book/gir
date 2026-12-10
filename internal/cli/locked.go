package cli

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/week-book/gir/internal/git"
	"github.com/week-book/gir/internal/lock"
	"github.com/week-book/gir/internal/manifest"
	"github.com/week-book/gir/internal/report"
	"github.com/week-book/gir/internal/runner"
)

const flagLocked = "locked"

// runSyncLocked выполняет gir sync --locked: приводит репозитории к коммитам из lock-файла.
func runSyncLocked(cmd *cobra.Command, e *env) error {
	lk, err := lock.Load(e.ws.LockPath())

	switch {
	case errors.Is(err, lock.ErrNotFound):
		return fmt.Errorf("нет %s: сначала выполните gir lock", e.ws.LockPath())
	case err != nil:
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

	var stale []string

	for name := range lk.Repos {
		if _, ok := e.m.Repo(name); !ok {
			stale = append(stale, name)
		}
	}

	if len(stale) > 0 {
		sort.Strings(stale)
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "gir: предупреждение: в lock-файле есть репозитории, которых нет в манифесте: %s\n", strings.Join(stale, ", "))
	}

	outs := runner.Map(cmd.Context(), jobs, repos, func(ctx context.Context, r manifest.ResolvedRepo) outcome {
		ent, ok := lk.Repos[r.Name]
		if !ok {
			return result(r.Name, report.Skip, "нет в lock-файле (gir lock --repo %s)", r.Name)
		}

		return lockedRepo(ctx, e, r, ent, dry)
	})

	return finish(cmd, outs, asJSON)
}

func lockedRepo(ctx context.Context, e *env, r manifest.ResolvedRepo, ent lock.Entry, dry bool) outcome {
	dir := e.dir(r.Repo)

	state, err := e.cloneState(ctx, dir)
	if err != nil {
		return failure(r.Name, err)
	}

	target := short(ent.SHA)
	if ent.Branch != "" {
		target = ent.Branch + " " + target
	}

	cloned := ""

	switch state {
	case stateNotRepo:
		return result(r.Name, report.Fail, "каталог %s существует, но не является git-репозиторием", e.m.RelDir(r.Repo))
	case stateMissing:
		if dry {
			return result(r.Name, report.OK, "план: клонировать и привести к %s", target)
		}

		if err = e.git.Clone(ctx, r.Address, dir, r.Branch); err != nil {
			return failure(r.Name, err)
		}

		cloned = "клонирован; "
	}

	// Проверки без сети раньше сети.
	d, err := e.git.Status(ctx, dir)
	if err != nil {
		return failure(r.Name, err)
	}

	if d.Modified > 0 {
		return result(r.Name, report.Skip, "есть локальные изменения (%d)", d.Modified)
	}

	has, err := e.git.HasCommit(ctx, dir, ent.SHA)
	if err != nil {
		return failure(r.Name, err)
	}

	if dry {
		if has {
			return result(r.Name, report.OK, "план: привести к %s", target)
		}

		return result(r.Name, report.OK, "план: fetch и привести к %s", target)
	}

	if !has {
		has, err = fetchFor(ctx, e, dir, ent.SHA)
		if err != nil {
			return failure(r.Name, err)
		}

		if !has {
			return result(r.Name, report.Fail, "коммита %s нет ни в клоне, ни на remote (перенесите его через gir bundle apply)", short(ent.SHA))
		}
	}

	out := moveToLocked(ctx, e, r.Name, dir, ent)
	out.entry.Details = cloned + out.entry.Details

	return out
}

// fetchFor выполняет fetch и сообщает, появился ли коммит sha.
func fetchFor(ctx context.Context, e *env, dir, sha string) (bool, error) {
	if _, err := e.git.RemoteURL(ctx, dir, defaultRemote); err != nil {
		return false, fmt.Errorf("коммита %s нет локально, а у клона нет remote %s", short(sha), defaultRemote)
	}

	if err := e.git.Fetch(ctx, dir); err != nil {
		return false, err
	}

	return e.git.HasCommit(ctx, dir, sha)
}

// moveToLocked ставит репозиторий на коммит из lock. Ветки назад не двигаются:
// если ветка впереди зафиксированного коммита или разошлась с ним, HEAD отсоединяется.
func moveToLocked(ctx context.Context, e *env, name, dir string, ent lock.Entry) outcome {
	cur, curErr := e.git.CurrentBranch(ctx, dir)
	detached := errors.Is(curErr, git.ErrDetached)

	if curErr != nil && !detached {
		return failure(name, curErr)
	}

	head, err := e.git.HeadSHA(ctx, dir)
	if err != nil {
		return failure(name, err)
	}

	sha7 := short(ent.SHA)

	if ent.Branch == "" {
		if detached && head == ent.SHA {
			return result(name, report.OK, "detached HEAD: уже на %s", sha7)
		}

		if err = e.git.SwitchDetach(ctx, dir, ent.SHA); err != nil {
			return failure(name, err)
		}

		return result(name, report.OK, "detached HEAD на %s", sha7)
	}

	b := ent.Branch

	exists, err := e.git.BranchExists(ctx, dir, b)
	if err != nil {
		return failure(name, err)
	}

	if !exists {
		if err = e.git.CreateBranchAt(ctx, dir, b, ent.SHA); err != nil {
			return failure(name, err)
		}

		// Upstream — только если ветка есть на origin: иначе push без -u ушёл бы в несуществующую ветку.
		if onRemote, rerr := e.git.RemoteBranchExists(ctx, dir, defaultRemote, b); rerr == nil && onRemote {
			_ = e.git.SetUpstream(ctx, dir, b, defaultRemote+"/"+b)
		}

		if err = e.git.Switch(ctx, dir, b); err != nil {
			return failure(name, err)
		}

		return result(name, report.OK, "%s: ветка создана на %s", b, sha7)
	}

	tip, err := e.git.RevParse(ctx, dir, "refs/heads/"+b)
	if err != nil {
		return failure(name, err)
	}

	if tip == ent.SHA {
		if cur == b {
			return result(name, report.OK, "%s: уже на %s", b, sha7)
		}

		if err = e.git.Switch(ctx, dir, b); err != nil {
			return failure(name, err)
		}

		return result(name, report.OK, "%s: переключён, на %s", b, sha7)
	}

	behind, err := e.git.IsAncestor(ctx, dir, tip, ent.SHA)
	if err != nil {
		return failure(name, err)
	}

	if !behind {
		if err = e.git.SwitchDetach(ctx, dir, ent.SHA); err != nil {
			return failure(name, err)
		}

		return result(name, report.OK, "%s впереди lock или разошлась с ним: ветка не тронута, detached HEAD на %s", b, sha7)
	}

	n, err := e.git.CountBetween(ctx, dir, tip, ent.SHA)
	if err != nil {
		return failure(name, err)
	}

	if cur != b {
		if err = e.git.Switch(ctx, dir, b); err != nil {
			return failure(name, err)
		}
	}

	if err = e.git.MergeFF(ctx, dir, ent.SHA); err != nil {
		return failure(name, err)
	}

	return result(name, report.OK, "%s: +%s, на %s", b, plural(n), sha7)
}
