package cli

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/week-book/gir/internal/manifest"
	"github.com/week-book/gir/internal/runner"
)

const (
	flagRepo   = "repo"
	flagTag    = "tag"
	flagJobs   = "jobs"
	flagDryRun = "dry-run"
	flagYes    = "yes"
	flagJSON   = "json"
)

// addSelectFlags добавляет фильтры --repo и --tag.
func addSelectFlags(cmd *cobra.Command) {
	cmd.Flags().StringSlice(flagRepo, nil, "только эти репозитории (через запятую)")
	cmd.Flags().StringSlice(flagTag, nil, "репозитории с любым из тегов (через запятую)")
}

// addRunFlags добавляет --jobs и --json.
func addRunFlags(cmd *cobra.Command) {
	cmd.Flags().IntP(flagJobs, "j", 0, fmt.Sprintf("число параллельных задач (по умолчанию %d или jobs из .gir/config.yaml)", runner.DefaultJobs))
	cmd.Flags().Bool(flagJSON, false, "машиночитаемый вывод")
}

func addDryRunFlag(cmd *cobra.Command) {
	cmd.Flags().Bool(flagDryRun, false, "показать план, ничего не менять")
}

func addYesFlag(cmd *cobra.Command) {
	cmd.Flags().BoolP(flagYes, "y", false, "не спрашивать подтверждение")
}

// selectRepos оставляет репозитории, подходящие под --repo и --tag.
// Без фильтров возвращает все; вместе фильтры дают пересечение. Неизвестное
// имя в --repo — ошибка конфигурации (код 2). Порядок — как в манифесте.
func selectRepos[R any](cmd *cobra.Command, all []R, repo func(R) manifest.Repo) ([]R, error) {
	names, err := cmd.Flags().GetStringSlice(flagRepo)
	if err != nil {
		return nil, err
	}

	tags, err := cmd.Flags().GetStringSlice(flagTag)
	if err != nil {
		return nil, err
	}

	known := make([]string, len(all))
	for i, r := range all {
		known[i] = repo(r).Name
	}

	want := map[string]bool{}

	for _, n := range names {
		if !slices.Contains(known, n) {
			return nil, fmt.Errorf("--%s: неизвестный репозиторий %q (в манифесте: %s)", flagRepo, n, strings.Join(known, ", "))
		}

		want[n] = true
	}

	out := make([]R, 0, len(all))

	for _, r := range all {
		m := repo(r)

		if len(names) > 0 && !want[m.Name] {
			continue
		}

		if len(tags) > 0 && !hasAnyTag(m, tags) {
			continue
		}

		out = append(out, r)
	}

	return out, nil
}

func hasAnyTag(r manifest.Repo, tags []string) bool {
	for _, t := range tags {
		if r.HasTag(t) {
			return true
		}
	}

	return false
}

func resolvedRepo(r manifest.ResolvedRepo) manifest.Repo { return r.Repo }

func plainRepo(r manifest.Repo) manifest.Repo { return r }

// jobs возвращает параллелизм: флаг, затем jobs из локального конфига, затем 4.
func (e *env) jobs(cmd *cobra.Command) (int, error) {
	n, err := cmd.Flags().GetInt(flagJobs)
	if err != nil {
		return 0, err
	}

	switch {
	case cmd.Flags().Changed(flagJobs):
		if n < 1 {
			return 0, fmt.Errorf("--%s должен быть положительным", flagJobs)
		}

		return n, nil
	case e.local != nil && e.local.Jobs > 0:
		return e.local.Jobs, nil
	}

	return runner.DefaultJobs, nil
}

// isTerminal сообщает, что r — интерактивный терминал. Переменная нужна тестам.
// /dev/null тоже символьное устройство, но не терминал.
var isTerminal = func(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}

	fi, err := f.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return false
	}

	if null, err := os.Stat(os.DevNull); err == nil && os.SameFile(fi, null) {
		return false
	}

	return true
}
