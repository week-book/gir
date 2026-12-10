package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/spf13/cobra"

	"github.com/week-book/gir/internal/bundle"
	"github.com/week-book/gir/internal/git"
	"github.com/week-book/gir/internal/lock"
	"github.com/week-book/gir/internal/manifest"
	"github.com/week-book/gir/internal/report"
	"github.com/week-book/gir/internal/runner"
)

const (
	flagOutput = "output"
	flagSince  = "since"
)

func newBundleCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "bundle",
		Short: "Офлайн-перенос репозиториев через git bundle: create, state, apply",
		Long: `Перенос рабочего набора между компьютерами без сети: create упаковывает все ветки и теги
репозиториев в один архив, state снимает состояние стороны для инкрементального режима,
apply применяет архив. Подробности и сценарии — docs/bundle.md.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}

	cmd.AddCommand(newBundleCreateCmd(), newBundleStateCmd(), newBundleApplyCmd())

	return cmd
}

func newBundleCreateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Упаковать репозитории (все ветки и теги) в архив tar.gz",
		Long: `Для каждого клонированного репозитория делает git bundle со всеми локальными ветками и тегами
и собирает один архив: bundle'ы, gir.yaml и meta.json (SHA, ветки, контрольные суммы). Включается и
репозиторий самого workspace (если он git-репозиторий и нет фильтров --repo/--tag). Адреса remote и
.gir/config.yaml в архив не попадают. Незакоммиченное не переносится — об этом выводится предупреждение.

С --since <файл состояния> архив инкрементальный: в него не входят коммиты, которые уже есть у другой
стороны (файл получают командой gir bundle state на той стороне).`,
		Args: cobra.NoArgs,
		RunE: runBundleCreate,
	}

	addSelectFlags(cmd)
	addRunFlags(cmd)
	addDryRunFlag(cmd)
	cmd.Flags().StringP(flagOutput, "o", "", "файл архива (по умолчанию <имя>-<дата>.tar.gz в текущем каталоге)")
	cmd.Flags().String(flagSince, "", "файл состояния другой стороны: сделать инкрементальный архив")

	return cmd
}

// packResult — результат упаковки одного репозитория.
type packResult struct {
	out  outcome
	meta *bundle.RepoMeta
	file string // путь bundle во временном каталоге
}

func runBundleCreate(cmd *cobra.Command, _ []string) error {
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
	filtered := cmd.Flags().Changed(flagRepo) || cmd.Flags().Changed(flagTag)

	var since *bundle.State

	if p, _ := cmd.Flags().GetString(flagSince); p != "" {
		if since, err = loadState(p, e.m.Name); err != nil {
			return err
		}
	}

	outPath, err := outputPath(cmd, e.m.Name)
	if err != nil {
		return err
	}

	stage := ""

	if !dry {
		if err = os.MkdirAll(e.ws.StateDir(), 0o750); err != nil {
			return err
		}

		if stage, err = os.MkdirTemp(e.ws.StateDir(), "bundle-"); err != nil {
			return err
		}

		defer func() { _ = os.RemoveAll(stage) }()
	}

	type item struct {
		name, dir string
		repo      *manifest.Repo
	}

	var items []item

	if !filtered && e.git.IsRepo(cmd.Context(), e.ws.Root) {
		items = append(items, item{name: bundle.WorkspaceRepo, dir: e.ws.Root})
	}

	for i := range repos {
		items = append(items, item{name: repos[i].Name, dir: e.dir(repos[i]), repo: &repos[i]})
	}

	results := runner.Map(cmd.Context(), jobs, items, func(ctx context.Context, it item) packResult {
		if it.repo != nil {
			dir, early := e.openClone(ctx, *it.repo)
			if early != nil {
				return packResult{out: *early}
			}

			return packRepo(ctx, e.git, it.name, dir, stage, since)
		}

		return packRepo(ctx, e.git, it.name, it.dir, stage, since)
	})

	outs := make([]outcome, 0, len(results))
	meta := &bundle.Meta{
		Format: bundle.FormatVersion, Name: e.m.Name, Created: time.Now().UTC().Format(time.RFC3339),
		GirVersion: cmd.Root().Version, Files: map[string]string{}, Repos: map[string]bundle.RepoMeta{},
	}

	var files []bundle.File

	for i, r := range results {
		if dry && r.out.entry.Result == report.OK {
			r.out.entry.Details = "план: " + r.out.entry.Details
		}

		outs = append(outs, r.out)

		if r.meta == nil {
			continue
		}

		if r.file != "" {
			sum, serr := bundle.Sum(r.file)
			if serr != nil {
				return serr
			}

			meta.Files[r.meta.File] = sum
			files = append(files, bundle.File{Name: r.meta.File, Path: r.file})
		}

		meta.Repos[items[i].name] = *r.meta
	}

	rep := report.Report{}
	for _, o := range outs {
		rep.Entries = append(rep.Entries, o.entry)
	}

	if len(meta.Repos) == 0 && !rep.Failed() {
		return errors.New("нет клонированных репозиториев для переноса (сначала gir sync)")
	}

	if since != nil {
		meta.Incremental = true
		meta.Since = since.Created
	}

	if !dry && len(meta.Repos) > 0 {
		if err = writeArchive(cmd, e, outPath, meta, files); err != nil {
			return err
		}

		if rep.Failed() {
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "gir: предупреждение: архив неполный: часть репозиториев не упакована")
		}
	}

	return finish(cmd, outs, asJSON)
}

func writeArchive(cmd *cobra.Command, e *env, outPath string, meta *bundle.Meta, files []bundle.File) error {
	mpath := e.ws.ManifestPath()

	sum, err := bundle.Sum(mpath)
	if err != nil {
		return err
	}

	meta.Files[bundle.ManifestName] = sum
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	files = append([]bundle.File{{Name: bundle.ManifestName, Path: mpath}}, files...)

	if err = bundle.Pack(outPath, meta, files); err != nil {
		return err
	}

	size := ""
	if fi, serr := os.Stat(outPath); serr == nil {
		size = " (" + humanSize(fi.Size()) + ")"
	}

	_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "архив: %s%s\n", outPath, size)

	return nil
}

func outputPath(cmd *cobra.Command, name string) (string, error) {
	p, _ := cmd.Flags().GetString(flagOutput)
	if p == "" {
		p = fmt.Sprintf("%s-%s.tar.gz", name, time.Now().Format("20060102-150405"))
	}

	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}

	if _, err = os.Lstat(abs); err == nil {
		return "", fmt.Errorf("%s уже существует, перезапись запрещена", abs)
	}

	if fi, err := os.Stat(filepath.Dir(abs)); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("каталог %s не существует", filepath.Dir(abs))
	}

	return abs, nil
}

func loadState(path, name string) (*bundle.State, error) {
	data, err := os.ReadFile(path) //nolint:gosec // путь от пользователя
	if err != nil {
		return nil, err
	}

	s, err := bundle.ParseState(path, data)
	if err != nil {
		return nil, err
	}

	if s.Name != name {
		return nil, fmt.Errorf("%s: состояние workspace %q, а текущий workspace — %q", path, s.Name, name)
	}

	return s, nil
}

// packRepo упаковывает один репозиторий. Пустой stage — режим --dry-run: bundle не создаётся.
func packRepo(ctx context.Context, g *git.Client, name, dir, stage string, since *bundle.State) packResult {
	refs, err := g.ListRefs(ctx, dir)
	if err != nil {
		return packResult{out: failure(name, err)}
	}

	if len(refs.Branches) == 0 {
		return packResult{out: result(name, report.Fail, "нет веток (репозиторий без коммитов)")}
	}

	head, err := g.HeadSHA(ctx, dir)
	if err != nil {
		return packResult{out: failure(name, err)}
	}

	headBranch, err := g.CurrentBranch(ctx, dir)

	switch {
	case errors.Is(err, git.ErrDetached):
		headBranch = ""
	case err != nil:
		return packResult{out: failure(name, err)}
	}

	d, err := g.Status(ctx, dir)
	if err != nil {
		return packResult{out: failure(name, err)}
	}

	rm := &bundle.RepoMeta{Head: bundle.Head{Branch: headBranch, SHA: head}, Branches: refs.Branches, Tags: refs.Tags}

	var warnings []string

	if !d.Clean() {
		warnings = append(warnings, fmt.Sprintf("%s: есть незакоммиченные изменения (изменённых: %d, неотслеживаемых: %d): в архив не попадут", displayName(name), d.Modified, d.Untracked))
	}

	if headBranch == "" {
		warnings = append(warnings, fmt.Sprintf("%s: detached HEAD: переносятся ветки и теги, а не текущий коммит", displayName(name)))
	}

	exclude, err := knownCommits(ctx, g, dir, since, name)
	if err != nil {
		return packResult{out: failure(name, err)}
	}

	desc := fmt.Sprintf("веток: %d, тегов: %d", len(refs.Branches), len(refs.Tags))
	if since != nil {
		desc += fmt.Sprintf(", исключено известных другой стороне коммитов: %d", len(exclude))
	}

	if stage == "" {
		return packResult{out: outcome{entry: report.Entry{Repo: name, Result: report.OK, Details: desc}, warnings: warnings}, meta: rm}
	}

	file := filepath.Join(stage, filepath.FromSlash(bundle.RepoFile(name)))
	if err = os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		return packResult{out: failure(name, err)}
	}

	switch err = g.CreateBundle(ctx, dir, file, exclude); {
	case errors.Is(err, git.ErrEmptyBundle) && len(exclude) > 0:
		return packResult{
			out:  outcome{entry: report.Entry{Repo: name, Result: report.OK, Details: "нет новых коммитов относительно состояния другой стороны"}, warnings: warnings},
			meta: rm,
		}
	case err != nil:
		return packResult{out: failure(name, err)}
	}

	rm.File = bundle.RepoFile(name)

	if fi, serr := os.Stat(file); serr == nil {
		desc += ", " + humanSize(fi.Size())
	}

	return packResult{out: outcome{entry: report.Entry{Repo: name, Result: report.OK, Details: desc}, warnings: warnings}, meta: rm, file: file}
}

func displayName(name string) string {
	if name == bundle.WorkspaceRepo {
		return "workspace"
	}

	return name
}

// knownCommits возвращает SHA из состояния другой стороны, которые есть в этом репозитории.
func knownCommits(ctx context.Context, g *git.Client, dir string, since *bundle.State, name string) ([]string, error) {
	if since == nil {
		return nil, nil
	}

	var known []string

	for _, sha := range since.SHAs(name) {
		ok, err := g.HasCommit(ctx, dir, sha)
		if err != nil {
			return nil, err
		}

		if ok {
			known = append(known, sha)
		}
	}

	return known, nil
}

func humanSize(n int64) string {
	const unit = 1024

	if n < unit {
		return fmt.Sprintf("%d Б", n)
	}

	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}

	return fmt.Sprintf("%.1f %cБ", float64(n)/float64(div), "КМГТ"[exp])
}

func newBundleStateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "state",
		Short: "Сохранить состояние этой стороны (ветки и теги) для инкрементального архива",
		Long: `Записывает SHA веток и тегов всех клонированных репозиториев в файл. Файл переносится на другую
сторону и передаётся в gir bundle create --since: в архив попадают только коммиты, которых здесь нет.
По умолчанию пишет .gir/state/state.yaml; -o - печатает в stdout.`,
		Args: cobra.NoArgs,
		RunE: runBundleState,
	}

	addSelectFlags(cmd)
	addRunFlags(cmd)
	cmd.Flags().StringP(flagOutput, "o", "", "файл состояния (по умолчанию .gir/state/state.yaml, «-» — stdout)")

	return cmd
}

func runBundleState(cmd *cobra.Command, _ []string) error {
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

	filtered := cmd.Flags().Changed(flagRepo) || cmd.Flags().Changed(flagTag)

	type item struct {
		name, dir string
		repo      *manifest.Repo
	}

	var items []item

	if !filtered && e.git.IsRepo(cmd.Context(), e.ws.Root) {
		items = append(items, item{name: bundle.WorkspaceRepo, dir: e.ws.Root})
	}

	for i := range repos {
		items = append(items, item{name: repos[i].Name, dir: e.dir(repos[i]), repo: &repos[i]})
	}

	type refsResult struct {
		refs git.Refs
		out  *outcome
		err  error
	}

	results := runner.Map(cmd.Context(), jobs, items, func(ctx context.Context, it item) refsResult {
		dir := it.dir

		if it.repo != nil {
			d, early := e.openClone(ctx, *it.repo)
			if early != nil {
				return refsResult{out: early}
			}

			dir = d
		}

		r, err := e.git.ListRefs(ctx, dir)

		return refsResult{refs: r, err: err}
	})

	st := &bundle.State{Version: bundle.StateVersion, Name: e.m.Name, Created: time.Now().UTC().Format(time.RFC3339), Repos: map[string]bundle.RefState{}}

	var failed bool

	for i, r := range results {
		switch {
		case r.err != nil:
			failed = true

			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "gir: %s: %v\n", items[i].name, r.err)
		case r.out != nil:
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "gir: %s: пропущен: %s\n", items[i].name, r.out.entry.Details)

			if r.out.entry.Result == report.Fail {
				failed = true
			}
		default:
			st.Repos[items[i].name] = bundle.RefState{Branches: r.refs.Branches, Tags: r.refs.Tags}
		}
	}

	if failed {
		return ErrRepoFailed
	}

	if len(st.Repos) == 0 {
		return errors.New("нет клонированных репозиториев (сначала gir sync)")
	}

	data, err := st.Encode()
	if err != nil {
		return err
	}

	return writeState(cmd, e, data, len(st.Repos))
}

func writeState(cmd *cobra.Command, e *env, data []byte, n int) error {
	p, _ := cmd.Flags().GetString(flagOutput)

	if p == "-" {
		_, err := cmd.OutOrStdout().Write(data)
		return err
	}

	if p == "" {
		p = filepath.Join(e.ws.StateDir(), "state", "state.yaml")
	}

	if err := lock.WriteFileAtomic(p, data, 0o644); err != nil { //nolint:gosec // файл состояния предназначен для переноса
		return err
	}

	_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "состояние (репозиториев: %d): %s\n", n, p)

	return nil
}
