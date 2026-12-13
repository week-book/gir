package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/week-book/gir/internal/git"
	"github.com/week-book/gir/internal/manifest"
	"github.com/week-book/gir/internal/ui"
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

			return runStatus(cmd.Context(), cmd, e)
		},
	}

	addSelectFlags(cmd)
	cmd.Flags().Bool(flagJSON, false, "машиночитаемый вывод")

	return cmd
}

// Состояния репозитория в JSON-выводе status.
const (
	statusCloned  = "cloned"     // клон есть, состояние прочитано
	statusMissing = "missing"    // каталога нет
	statusNotRepo = "not-a-repo" // каталог есть, но это не git-репозиторий
	statusError   = "error"      // не удалось прочитать состояние
)

// statusRow — состояние одного репозитория; json-поля описаны в docs/spec.md.
type statusRow struct {
	Repo      string `json:"repo"`
	State     string `json:"state"`
	Branch    string `json:"branch,omitempty"` // пусто при detached HEAD
	SHA       string `json:"sha,omitempty"`    // только при detached HEAD
	Detached  bool   `json:"detached"`
	Upstream  bool   `json:"upstream"`
	Ahead     int    `json:"ahead"`
	Behind    int    `json:"behind"`
	Modified  int    `json:"modified"`
	Untracked int    `json:"untracked"`
	Error     string `json:"error,omitempty"`

	// Представление для таблицы.
	branchText, syncText, changes string
	failed                        bool
}

func runStatus(ctx context.Context, cmd *cobra.Command, e *env) error {
	stdout, stderr := cmd.OutOrStdout(), cmd.ErrOrStderr()
	asJSON, _ := cmd.Flags().GetBool(flagJSON)

	rows := make([]statusRow, 0, len(e.m.Repos))
	failed := false

	for _, r := range e.m.Repos {
		row := repoStatus(ctx, e, r)
		failed = failed || row.failed

		rows = append(rows, row)
	}

	if asJSON {
		if err := writeStatusJSON(stdout, rows); err != nil {
			return err
		}
	} else if err := writeStatusTable(stdout, rows); err != nil {
		return err
	}

	if failed {
		_, _ = fmt.Fprintln(stderr, "gir: не удалось получить состояние части репозиториев")
		return ErrRepoFailed
	}

	return nil
}

func writeStatusJSON(w io.Writer, rows []statusRow) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)

	return enc.Encode(struct {
		Repos []statusRow `json:"repos"`
	}{rows})
}

func writeStatusTable(w io.Writer, rows []statusRow) error {
	table := [][]string{{"REPO", "BRANCH", "SYNC", "CHANGES"}}
	for _, r := range rows {
		table = append(table, []string{r.Repo, r.branchText, r.syncText, r.changes})
	}

	paint := func(row, col int, cell string) (ui.Style, bool) {
		if row == 0 {
			return ui.Bold, true
		}

		r := rows[row-1]

		switch {
		case col == 2 && cell != "-" && cell != "=":
			return ui.Yellow, true
		case col == 3 && r.State == statusError:
			return ui.Red, true
		case col == 3 && r.State != statusCloned:
			return ui.Yellow, true
		case col == 3 && cell == "чисто":
			return ui.Green, true
		case col == 3:
			return ui.Yellow, true
		}

		return "", false
	}

	return ui.Table(w, ui.Enabled(w), table, paint)
}

func repoStatus(ctx context.Context, e *env, r manifest.Repo) statusRow {
	row := statusRow{Repo: r.Name, branchText: "-", syncText: "-"}
	dir := e.dir(r)

	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		row.State = statusMissing
		row.changes = "не клонирован"

		return row
	}

	if !e.git.IsRepo(ctx, dir) {
		row.State = statusNotRepo
		row.changes = "каталог не является git-репозиторием"

		return row
	}

	fail := func(err error) statusRow {
		row.failed = true
		row.State = statusError
		row.Error = firstLine(err.Error())
		row.changes = "ошибка: " + row.Error

		return row
	}

	row.State = statusCloned

	branch, err := e.git.CurrentBranch(ctx, dir)
	row.Detached = errors.Is(err, git.ErrDetached)

	switch {
	case row.Detached:
		sha, shaErr := e.git.HeadSHA(ctx, dir)
		if shaErr != nil {
			return fail(shaErr)
		}

		row.SHA = sha
		row.branchText = shortSHA(sha)
	case err != nil:
		return fail(err)
	default:
		row.Branch = branch
		row.branchText = branch
	}

	if !row.Detached {
		ab, abErr := e.git.AheadBehind(ctx, dir)

		switch {
		case errors.Is(abErr, git.ErrNoUpstream):
		case abErr != nil:
			return fail(abErr)
		case ab == (git.AheadBehind{}):
			row.Upstream = true
			row.syncText = "="
		default:
			row.Upstream = true
			row.Ahead, row.Behind = ab.Ahead, ab.Behind
			row.syncText = fmt.Sprintf("+%d/-%d", ab.Ahead, ab.Behind)
		}
	}

	d, err := e.git.Status(ctx, dir)
	if err != nil {
		return fail(err)
	}

	row.Modified, row.Untracked = d.Modified, d.Untracked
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
