package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/week-book/gir/internal/bundle"
	"github.com/week-book/gir/internal/git"
	"github.com/week-book/gir/internal/lock"
	"github.com/week-book/gir/internal/manifest"
	"github.com/week-book/gir/internal/report"
	"github.com/week-book/gir/internal/runner"
	"github.com/week-book/gir/internal/workspace"
)

// bundleRemote — имя области refs/remotes/<имя>/*, куда импортируются ветки из bundle.
const bundleRemote = "bundle"

const flagConfig = "config"

func newBundleApplyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "apply <архив>",
		Short: "Применить архив: в пустой каталог (клонирование) или в существующий workspace (fetch)",
		Long: `Сначала проверяет весь архив: контрольные суммы и git bundle verify для каждого репозитория.
Любая проблема — отказ до каких-либо изменений (код 2).

В пустом каталоге создаёт workspace: gir.yaml из архива и репозитории из bundle'ов (все ветки и теги).
В существующем workspace для каждого репозитория импортирует ветки в refs/remotes/bundle/*, создаёт
недостающие локальные ветки и двигает существующие только fast-forward. Расхождение веток и локальные
изменения, мешающие обновлению текущей ветки, дают ошибку этого репозитория, он не меняется.
Адреса remote берутся из манифеста и .gir/config.yaml этой стороны, а не из архива.`,
		Args: cobra.ExactArgs(1),
		RunE: runBundleApply,
	}

	addRunFlags(cmd)
	addDryRunFlag(cmd)
	cmd.Flags().String(flagConfig, "", "локальный конфиг этой стороны для пустого каталога (копируется в .gir/config.yaml)")

	return cmd
}

// applier — всё, что нужно для применения архива.
type applier struct {
	g      *git.Client
	e      *env // только git для проверок состояния клонов
	root   string
	stage  string // распакованный архив
	meta   *bundle.Meta
	m      *manifest.Manifest
	local  *workspace.LocalConfig
	dry    bool
	clean  bool // создаём workspace в пустом каталоге
	verify string
	// configPath — локальный конфиг, заданный через --config (только пустой каталог).
	configPath string
}

func runBundleApply(cmd *cobra.Command, args []string) error {
	g, err := gitClient(cmd)
	if err != nil {
		return err
	}

	archive, err := filepath.Abs(args[0])
	if err != nil {
		return err
	}

	if fi, serr := os.Stat(archive); serr != nil || !fi.Mode().IsRegular() {
		return fmt.Errorf("архив %s не найден", args[0])
	}

	dry, _ := cmd.Flags().GetBool(flagDryRun)
	asJSON, _ := cmd.Flags().GetBool(flagJSON)

	a := &applier{g: g, e: &env{git: g}, dry: dry}

	if err = a.locate(); err != nil {
		return err
	}

	if a.configPath, _ = cmd.Flags().GetString(flagConfig); a.configPath != "" {
		if !a.clean {
			return errors.New("--config применим только к пустому каталогу: в существующем workspace используется его .gir/config.yaml")
		}

		if a.configPath, err = filepath.Abs(a.configPath); err != nil {
			return err
		}
	}

	cleanup, err := a.unpack(archive)
	if err != nil {
		return err
	}

	defer cleanup()

	if err = a.loadManifests(); err != nil {
		return err
	}

	jobs, err := (&env{local: a.local}).jobs(cmd)
	if err != nil {
		return err
	}

	if err = a.verifyAll(cmd.Context(), jobs); err != nil {
		return err
	}

	names := a.order()

	if !a.dry && a.clean {
		if err = a.prepareClean(cmd); err != nil {
			return err
		}

		if err = a.installConfig(cmd); err != nil {
			return err
		}
	}

	outs := runner.Map(cmd.Context(), jobs, names, func(ctx context.Context, name string) outcome {
		return a.applyEntry(ctx, name)
	})

	return finish(cmd, outs, asJSON)
}

// locate определяет, куда применять: пустой текущий каталог — новый workspace,
// иначе ближайший workspace выше по дереву.
func (a *applier) locate() error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}

	entries, err := os.ReadDir(cwd)
	if err != nil {
		return err
	}

	if len(entries) == 0 {
		a.root, a.clean = cwd, true
		return nil
	}

	ws, err := workspace.Find(cwd)
	if err != nil {
		return errors.New("текущий каталог не пуст и не внутри workspace: для переноса в чистый каталог он должен быть пустым")
	}

	a.root = ws.Root

	return nil
}

// unpack распаковывает архив во временный каталог и проверяет контрольные суммы.
func (a *applier) unpack(archive string) (func(), error) {
	base := filepath.Join(a.root, workspace.StateDirName)

	if a.dry {
		base = os.TempDir()
	} else if err := os.MkdirAll(base, 0o750); err != nil {
		return nil, err
	}

	stage, err := os.MkdirTemp(base, "apply-")
	if err != nil {
		return nil, err
	}

	cleanup := func() {
		_ = os.RemoveAll(stage)

		if a.clean && !a.dry {
			// Каталог .gir мог быть создан только ради временных файлов.
			_ = os.Remove(base)
		}
	}

	a.stage = stage

	if a.meta, err = bundle.Unpack(archive, stage); err != nil {
		cleanup()

		return nil, fmt.Errorf("%s: %w", filepath.Base(archive), err)
	}

	return cleanup, nil
}

func (a *applier) loadManifests() error {
	if a.clean {
		data, err := os.ReadFile(filepath.Join(a.stage, bundle.ManifestName)) //nolint:gosec // только что распакован
		if err != nil {
			return err
		}

		m, err := manifest.Parse("gir.yaml из архива", data)
		if err != nil {
			return err
		}

		local := &workspace.LocalConfig{}

		if a.configPath != "" {
			if local, err = workspace.LoadLocalConfig(a.configPath); err != nil {
				return err
			}
		}

		a.m, a.local = m, local
	} else {
		ws := &workspace.Workspace{Root: a.root}

		m, err := manifest.Load(ws.ManifestPath())
		if err != nil {
			return err
		}

		local, err := workspace.LoadLocalConfig(ws.LocalConfigPath())
		if err != nil {
			return err
		}

		a.m, a.local = m, local
	}

	if a.meta.Name != a.m.Name {
		return fmt.Errorf("архив от workspace %q, а этот workspace — %q", a.meta.Name, a.m.Name)
	}

	if a.clean {
		for _, n := range a.meta.RepoNames() {
			if _, ok := a.m.Repo(n); n != bundle.WorkspaceRepo && !ok {
				return fmt.Errorf("архив неконсистентен: репозитория %q нет в его gir.yaml", n)
			}
		}
	}

	return nil
}

func (a *applier) dir(name string) string {
	if name == bundle.WorkspaceRepo {
		return a.root
	}

	r, _ := a.m.Repo(name)

	return filepath.Join(a.root, filepath.FromSlash(a.m.RelDir(r)))
}

// order — порядок отчёта: workspace, затем репозитории манифеста, затем лишние из архива.
func (a *applier) order() []string {
	var names []string

	if _, ok := a.meta.Repos[bundle.WorkspaceRepo]; ok {
		names = append(names, bundle.WorkspaceRepo)
	}

	names = append(names, a.m.Names()...)

	var extra []string

	for _, n := range a.meta.RepoNames() {
		if n == bundle.WorkspaceRepo {
			continue
		}

		if _, ok := a.m.Repo(n); !ok {
			extra = append(extra, n)
		}
	}

	sort.Strings(extra)

	return append(names, extra...)
}

// verifyAll проверяет все bundle'ы до изменений. Любая проблема — отказ (код 2).
func (a *applier) verifyAll(ctx context.Context, jobs int) error {
	var todo []string

	for _, n := range a.meta.RepoNames() {
		if a.meta.Repos[n].File == "" {
			continue
		}

		if n != bundle.WorkspaceRepo {
			if _, ok := a.m.Repo(n); !ok {
				continue
			}
		}

		todo = append(todo, n)
	}

	if len(todo) == 0 {
		return nil
	}

	a.verify = filepath.Join(a.stage, "verify")
	if err := a.g.Init(ctx, a.verify, "verify"); err != nil {
		return err
	}

	errs := runner.Map(ctx, jobs, todo, func(ctx context.Context, n string) error {
		dir := a.verify

		if st, err := a.e.cloneState(ctx, a.dir(n)); err == nil && st == stateCloned && !a.clean {
			dir = a.dir(n)
		}

		file := filepath.Join(a.stage, filepath.FromSlash(a.meta.Repos[n].File))

		if err := a.g.VerifyBundle(ctx, dir, file); err != nil {
			hint := ""
			if dir == a.verify && a.meta.Incremental {
				hint = " (архив инкрементальный: его можно применить только там, где есть коммиты, с которыми он сравнивался)"
			} else if a.meta.Incremental {
				hint = " (в репозитории нет коммитов, на которые опирается инкрементальный архив)"
			}

			return fmt.Errorf("%s: %s%s", displayName(n), report.Line(err.Error()), hint)
		}

		return nil
	})

	var bad []string

	for _, err := range errs {
		if err != nil {
			bad = append(bad, "  "+err.Error())
		}
	}

	if len(bad) > 0 {
		return fmt.Errorf("архив не прошёл проверку git bundle verify, ничего не изменено:\n%s", strings.Join(bad, "\n"))
	}

	return nil
}

// prepareClean создаёт workspace в пустом каталоге: репозиторий workspace (если он есть
// в архиве) и gir.yaml из архива.
func (a *applier) prepareClean(cmd *cobra.Command) error {
	ctx := cmd.Context()

	if rm, ok := a.meta.Repos[bundle.WorkspaceRepo]; ok {
		if out := a.createFromBundle(ctx, bundle.WorkspaceRepo, rm, "", ""); out.entry.Result == report.Fail {
			return fmt.Errorf("workspace: %s", out.entry.Details)
		}
	}

	src := filepath.Join(a.stage, bundle.ManifestName)
	dst := filepath.Join(a.root, bundle.ManifestName)

	want, err := os.ReadFile(src) //nolint:gosec // только что распакован
	if err != nil {
		return err
	}

	have, rerr := os.ReadFile(dst) //nolint:gosec // путь внутри workspace
	if rerr == nil && string(have) == string(want) {
		return nil
	}

	if rerr == nil {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "gir: предупреждение: gir.yaml в репозитории workspace отличается от архивного; взят архивный")
	}

	return lock.WriteFileAtomic(dst, want, 0o644) //nolint:gosec // манифест предназначен для git
}

// installConfig кладёт локальный конфиг этой стороны в .gir/config.yaml. Без --config
// предупреждает, что адреса origin взяты из манифеста архива.
func (a *applier) installConfig(cmd *cobra.Command) error {
	if a.configPath == "" {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "gir: предупреждение: origin настроен по адресам из gir.yaml архива; если на этой стороне адреса другие, "+
			"повторите перенос с --config <файл> (локальный конфиг с вашими адресами)")

		return nil
	}

	data, err := os.ReadFile(a.configPath)
	if err != nil {
		return err
	}

	return lock.WriteFileAtomic((&workspace.Workspace{Root: a.root}).LocalConfigPath(), data, 0o644) //nolint:gosec // локальный конфиг не секретный
}

func (a *applier) applyEntry(ctx context.Context, name string) outcome {
	rm, inArchive := a.meta.Repos[name]

	var base, origin string

	if name == bundle.WorkspaceRepo {
		base = rm.Head.Branch
	} else {
		r, inManifest := a.m.Repo(name)

		switch {
		case !inManifest:
			return result(name, report.Skip, "нет в манифесте этого workspace (добавьте репозиторий в gir.yaml)")
		case !inArchive:
			return result(name, report.Skip, "нет в архиве")
		}

		base = r.Branch
		origin, _, _ = a.m.ResolveURL(r, a.local)
	}

	dir := a.dir(name)

	st, err := a.e.cloneState(ctx, dir)
	if err != nil {
		return failure(name, err)
	}

	switch {
	case a.clean && !a.dry && name == bundle.WorkspaceRepo:
		// уже создан в prepareClean
		return result(name, report.OK, "создан из bundle: веток %d, тегов %d", len(rm.Branches), len(rm.Tags))
	case st == stateNotRepo && name == bundle.WorkspaceRepo:
		return result(name, report.Skip, "workspace не является git-репозиторием: bundle workspace пропущен")
	case st == stateNotRepo:
		return result(name, report.Fail, "каталог %s существует, но не является git-репозиторием", a.m.RelDir(mustRepo(a.m, name)))
	case st == stateMissing:
		return a.createFromBundle(ctx, name, rm, base, origin)
	}

	return a.updateFromBundle(ctx, name, dir, rm)
}

func mustRepo(m *manifest.Manifest, name string) manifest.Repo {
	r, _ := m.Repo(name)
	return r
}

func (a *applier) bundleFile(rm bundle.RepoMeta) string {
	return filepath.Join(a.stage, filepath.FromSlash(rm.File))
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	return keys
}

// createFromBundle создаёт репозиторий из bundle: пустой git init, импорт refs/remotes/bundle/*,
// локальные ветки на тех же SHA, переключение на ту ветку, что была выбрана при упаковке.
func (a *applier) createFromBundle(ctx context.Context, name string, rm bundle.RepoMeta, base, origin string) outcome {
	desc := fmt.Sprintf("веток: %d, тегов: %d", len(rm.Branches), len(rm.Tags))

	if a.dry {
		return result(name, report.OK, "план: создать из bundle (%s)", desc)
	}

	if rm.File == "" {
		return result(name, report.Fail, "в архиве нет коммитов этого репозитория (архив инкрементальный): нужен полный архив")
	}

	dir := a.dir(name)

	if err := a.populate(ctx, dir, rm, base, origin); err != nil {
		// Удаляем только то, что создали сами: .git в корне workspace или весь новый каталог репозитория.
		if name == bundle.WorkspaceRepo {
			_ = os.RemoveAll(filepath.Join(dir, ".git"))
		} else {
			_ = os.RemoveAll(dir)
		}

		return failure(name, err)
	}

	out := result(name, report.OK, "создан из bundle (%s)", desc)

	if name != bundle.WorkspaceRepo && origin == "" {
		out.warnings = append(out.warnings, fmt.Sprintf("%s: адрес не определён, origin не настроен (задайте url в gir.yaml или .gir/config.yaml и добавьте origin вручную)", name))
	}

	return out
}

func (a *applier) populate(ctx context.Context, dir string, rm bundle.RepoMeta, base, origin string) error {
	if err := a.g.Init(ctx, dir, "gir-unborn"); err != nil {
		return err
	}

	file := a.bundleFile(rm)

	if err := a.g.FetchBundle(ctx, dir, file, "+refs/heads/*:refs/remotes/"+bundleRemote+"/*", "+refs/tags/*:refs/tags/*"); err != nil {
		return err
	}

	for _, b := range sortedKeys(rm.Branches) {
		sha := rm.Branches[b]

		if ok, err := a.g.HasCommit(ctx, dir, sha); err != nil {
			return err
		} else if !ok {
			return fmt.Errorf("в bundle нет коммита %s (ветка %s)", short(sha), b)
		}

		if err := a.g.UpdateRef(ctx, dir, "refs/remotes/"+bundleRemote+"/"+b, sha, ""); err != nil {
			return err
		}

		if err := a.g.CreateBranchAt(ctx, dir, b, sha); err != nil {
			return err
		}
	}

	if err := a.checkoutHead(ctx, dir, rm, base); err != nil {
		return err
	}

	if origin == "" {
		return nil
	}

	if err := a.g.AddRemote(ctx, dir, "origin", origin); err != nil {
		return err
	}

	// Upstream — только у базовой ветки: она точно есть на origin. У остальных его нет,
	// пока не выполнен gir push -u (иначе обычный push отправил бы незавершённую ветку).
	if _, ok := rm.Branches[base]; ok && base != "" {
		if err := a.g.SetConfig(ctx, dir, "branch."+base+".remote", "origin"); err != nil {
			return err
		}

		return a.g.SetConfig(ctx, dir, "branch."+base+".merge", "refs/heads/"+base)
	}

	return nil
}

func (a *applier) checkoutHead(ctx context.Context, dir string, rm bundle.RepoMeta, base string) error {
	switch {
	case rm.Head.Branch != "" && rm.Branches[rm.Head.Branch] != "":
		return a.g.Switch(ctx, dir, rm.Head.Branch)
	case rm.Head.Branch == "":
		if ok, err := a.g.HasCommit(ctx, dir, rm.Head.SHA); err == nil && ok {
			return a.g.SwitchDetach(ctx, dir, rm.Head.SHA)
		}
	}

	if _, ok := rm.Branches[base]; ok {
		return a.g.Switch(ctx, dir, base)
	}

	return a.g.Switch(ctx, dir, sortedKeys(rm.Branches)[0])
}

// updateFromBundle импортирует bundle в существующий клон. Ничего не меняет, если есть расхождение
// веток или локальные изменения мешают сдвинуть текущую ветку.
func (a *applier) updateFromBundle(ctx context.Context, name, dir string, rm bundle.RepoMeta) outcome {
	if a.dry {
		return result(name, report.OK, "план: импортировать веток: %d, тегов: %d", len(rm.Branches), len(rm.Tags))
	}

	var warnings []string

	if rm.File != "" {
		file := a.bundleFile(rm)

		if err := a.g.FetchBundle(ctx, dir, file, "+refs/heads/*:refs/remotes/"+bundleRemote+"/*"); err != nil {
			return failure(name, err)
		}

		// Теги без перезаписи существующих: конфликт тега — предупреждение, не ошибка.
		if err := a.g.FetchBundle(ctx, dir, file, "refs/tags/*:refs/tags/*"); err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: теги не обновлены полностью: %s", displayName(name), report.Line(err.Error())))
		}
	}

	for _, b := range sortedKeys(rm.Branches) {
		sha := rm.Branches[b]

		if ok, err := a.g.HasCommit(ctx, dir, sha); err != nil {
			return failure(name, err)
		} else if !ok {
			return result(name, report.Fail, "нет коммита %s (ветка %s): архив не подходит этому репозиторию", short(sha), b)
		}

		if err := a.g.UpdateRef(ctx, dir, "refs/remotes/"+bundleRemote+"/"+b, sha, ""); err != nil {
			return failure(name, err)
		}
	}

	out := a.moveBranches(ctx, name, dir, rm)
	out.warnings = append(out.warnings, warnings...)

	return out
}

type branchPlan struct {
	name, sha, tip string
}

func (a *applier) moveBranches(ctx context.Context, name, dir string, rm bundle.RepoMeta) outcome {
	cur, err := a.g.CurrentBranch(ctx, dir)
	if err != nil && !errors.Is(err, git.ErrDetached) {
		return failure(name, err)
	}

	var (
		create, forward []branchPlan
		diverged        []string
		same, ahead     int
	)

	for _, b := range sortedKeys(rm.Branches) {
		sha := rm.Branches[b]

		exists, err := a.g.BranchExists(ctx, dir, b)
		if err != nil {
			return failure(name, err)
		}

		if !exists {
			create = append(create, branchPlan{name: b, sha: sha})
			continue
		}

		tip, err := a.g.RevParse(ctx, dir, "refs/heads/"+b)
		if err != nil {
			return failure(name, err)
		}

		kind, err := a.relation(ctx, dir, tip, sha)
		if err != nil {
			return failure(name, err)
		}

		switch kind {
		case relSame:
			same++
		case relLocalAhead:
			ahead++
		case relBehind:
			forward = append(forward, branchPlan{name: b, sha: sha, tip: tip})
		case relDiverged:
			l, _ := a.g.CountBetween(ctx, dir, sha, tip)
			r, _ := a.g.CountBetween(ctx, dir, tip, sha)
			diverged = append(diverged, fmt.Sprintf("%s (+%d/-%d)", b, l, r))
		}
	}

	if len(diverged) > 0 {
		return result(name, report.Fail, "расхождение с bundle: %s; репозиторий не изменён, коммиты из bundle доступны как %s/<ветка>, объедините вручную",
			strings.Join(diverged, ", "), bundleRemote)
	}

	for _, f := range forward {
		if f.name != cur {
			continue
		}

		d, err := a.g.Status(ctx, dir)
		if err != nil {
			return failure(name, err)
		}

		if d.Modified > 0 {
			return result(name, report.Fail, "локальные изменения (%d) мешают обновить текущую ветку %s; репозиторий не изменён", d.Modified, cur)
		}
	}

	var parts []string

	for _, c := range create {
		if err := a.g.CreateBranchAt(ctx, dir, c.name, c.sha); err != nil {
			return failure(name, err)
		}
	}

	if len(create) > 0 {
		parts = append(parts, fmt.Sprintf("новых веток: %d", len(create)))
	}

	for _, f := range forward {
		n, _ := a.g.CountBetween(ctx, dir, f.tip, f.sha)

		var err error
		if f.name == cur {
			err = a.g.MergeFF(ctx, dir, f.sha)
		} else {
			err = a.g.UpdateRef(ctx, dir, "refs/heads/"+f.name, f.sha, f.tip)
		}

		if err != nil {
			return failure(name, err)
		}

		parts = append(parts, fmt.Sprintf("%s: +%s", f.name, plural(n)))
	}

	if ahead > 0 {
		parts = append(parts, fmt.Sprintf("локально впереди bundle: %d", ahead))
	}

	if len(parts) == 0 || (len(create) == 0 && len(forward) == 0) {
		parts = append([]string{"без изменений"}, parts...)
	}

	return result(name, report.OK, "%s", strings.Join(parts, ", "))
}

type relation int

const (
	relSame relation = iota
	relLocalAhead
	relBehind
	relDiverged
)

// relation сравнивает локальную ветку (tip) с коммитом из bundle (sha).
func (a *applier) relation(ctx context.Context, dir, tip, sha string) (relation, error) {
	if tip == sha {
		return relSame, nil
	}

	behind, err := a.g.IsAncestor(ctx, dir, tip, sha)
	if err != nil {
		return 0, err
	}

	if behind {
		return relBehind, nil
	}

	ahead, err := a.g.IsAncestor(ctx, dir, sha, tip)
	if err != nil {
		return 0, err
	}

	if ahead {
		return relLocalAhead, nil
	}

	return relDiverged, nil
}
