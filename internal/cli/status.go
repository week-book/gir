package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/week-book/gir/internal/git"
	"github.com/week-book/gir/internal/manifest"
)

func newStatusCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Показать ветку, ahead/behind и изменения по всем репозиториям",
		Long: `Показывает по каждому репозиторию workspace текущую ветку (или SHA при detached HEAD),
расхождение с upstream и число изменённых и неотслеживаемых файлов. Сеть не используется.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			e, err := loadManifest(cmd)
			if err != nil {
				return err
			}

			if e.m.Repos, err = selectRepos(cmd, e.m.Repos, plainRepo); err != nil {
				return err
			}

			return runStatus(cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr(), e)
		},
	}

	addSelectFlags(cmd)

	return cmd
}

type statusRow struct {
	repo, branch, sync, changes string
	failed                      bool
}

func runStatus(ctx context.Context, stdout, stderr io.Writer, e *env) error {
	rows := make([]statusRow, 0, len(e.m.Repos))
	failed := false

	for _, r := range e.m.Repos {
		row := repoStatus(ctx, e, r)
		if row.failed {
			failed = true
		}

		rows = append(rows, row)
	}

	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "REPO\tBRANCH\tSYNC\tCHANGES")

	for _, row := range rows {
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", row.repo, row.branch, row.sync, row.changes)
	}

	if err := tw.Flush(); err != nil {
		return err
	}

	if failed {
		_, _ = fmt.Fprintln(stderr, "gir: не удалось получить состояние части репозиториев")
		return ErrRepoFailed
	}

	return nil
}

func repoStatus(ctx context.Context, e *env, r manifest.Repo) statusRow {
	row := statusRow{repo: r.Name, branch: "-", sync: "-"}
	dir := e.dir(r)

	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		row.changes = "не клонирован"
		return row
	}

	if !e.git.IsRepo(ctx, dir) {
		row.changes = "каталог не является git-репозиторием"
		return row
	}

	fail := func(err error) statusRow {
		row.failed = true
		row.changes = "ошибка: " + firstLine(err.Error())

		return row
	}

	branch, err := e.git.CurrentBranch(ctx, dir)
	detached := errors.Is(err, git.ErrDetached)

	switch {
	case detached:
		sha, shaErr := e.git.HeadSHA(ctx, dir)
		if shaErr != nil {
			return fail(shaErr)
		}

		row.branch = shortSHA(sha)
	case err != nil:
		return fail(err)
	default:
		row.branch = branch
	}

	if !detached {
		ab, abErr := e.git.AheadBehind(ctx, dir)

		switch {
		case errors.Is(abErr, git.ErrNoUpstream):
		case abErr != nil:
			return fail(abErr)
		case ab == (git.AheadBehind{}):
			row.sync = "="
		default:
			row.sync = fmt.Sprintf("+%d/-%d", ab.Ahead, ab.Behind)
		}
	}

	d, err := e.git.Status(ctx, dir)
	if err != nil {
		return fail(err)
	}

	row.changes = describeDirty(d)

	return row
}

func describeDirty(d git.Dirty) string {
	switch {
	case d.Clean():
		return "чисто"
	case d.Untracked == 0:
		return fmt.Sprintf("изменено: %d", d.Modified)
	case d.Modified == 0:
		return fmt.Sprintf("новых: %d", d.Untracked)
	default:
		return fmt.Sprintf("изменено: %d, новых: %d", d.Modified, d.Untracked)
	}
}

func shortSHA(s string) string {
	if len(s) > 7 {
		return s[:7]
	}

	return s
}

func firstLine(s string) string {
	for i, c := range s {
		if c == '\n' {
			return s[:i]
		}
	}

	return s
}
