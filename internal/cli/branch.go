package cli

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/week-book/gir/internal/manifest"
	"github.com/week-book/gir/internal/report"
	"github.com/week-book/gir/internal/runner"
)

const (
	flagAll  = "all"
	flagBase = "base"
)

// openRepo проверяет, что у репозитория есть клон, и возвращает его каталог.
// Если клона нет, возвращает готовый результат (skip или fail), как в spec §4.
func (e *env) openRepo(ctx context.Context, r manifest.ResolvedRepo) (string, *outcome) {
	return e.openClone(ctx, r.Repo)
}

// openClone — как openRepo, но для репозитория без вычисленного адреса.
func (e *env) openClone(ctx context.Context, r manifest.Repo) (string, *outcome) {
	dir := e.dir(r)

	state, err := e.cloneState(ctx, dir)

	switch {
	case err != nil:
		o := failure(r.Name, err)
		return "", &o
	case state == stateNotRepo:
		o := result(r.Name, report.Fail, "каталог %s существует, но не является git-репозиторием", e.m.RelDir(r))
		return "", &o
	case state == stateMissing:
		o := result(r.Name, report.Skip, "не клонирован (его клонирует gir sync)")
		return "", &o
	}

	return dir, nil
}

// startPoint выбирает, от чего считать базовую ветку: локальная ветка, а если
// её нет, то origin/<ветка>. Пустая строка означает, что базовой ветки нет.
func (e *env) startPoint(ctx context.Context, dir, base string) (string, error) {
	local, err := e.git.BranchExists(ctx, dir, base)
	if err != nil {
		return "", err
	}

	if local {
		return base, nil
	}

	remote, err := e.git.RemoteBranchExists(ctx, dir, defaultRemote, base)
	if err != nil {
		return "", err
	}

	if remote {
		return defaultRemote + "/" + base, nil
	}

	return "", nil
}

func newBranchCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "branch <имя>",
		Short: "Создать ветку фичи в выбранных репозиториях и переключиться на неё",
		Long: `Создаёт ветку от локальной базовой ветки каждого репозитория (branch в манифесте)
и переключается на неё. Нужно явно выбрать репозитории: --repo, --tag или --all.
Пропускаются (skip) репозитории с локальными изменениями, с уже существующей веткой
(локальной или на origin: для неё используйте gir checkout) и без клона.
Upstream не настраивается: его создаёт gir push -u.`,
		Args: cobra.ExactArgs(1),
		RunE: runBranch,
	}

	addSelectFlags(cmd)
	addRunFlags(cmd)
	addDryRunFlag(cmd)
	cmd.Flags().Bool(flagAll, false, "во всех репозиториях манифеста")

	return cmd
}

func runBranch(cmd *cobra.Command, args []string) error {
	name := args[0]

	if err := manifest.ValidateBranch(name); err != nil {
		return err
	}

	all, _ := cmd.Flags().GetBool(flagAll)
	if err := requireSelection(cmd, all); err != nil {
		return err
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
	asJSON, _ := cmd.Flags().GetBool(flagJSON)

	outs := runner.Map(cmd.Context(), jobs, repos, func(ctx context.Context, r manifest.ResolvedRepo) outcome {
		return branchRepo(ctx, e, r, name, dry)
	})

	return finish(cmd, outs, asJSON)
}

// requireSelection: команды, меняющие ветки сразу везде, требуют явного выбора.
func requireSelection(cmd *cobra.Command, all bool) error {
	repo, _ := cmd.Flags().GetStringSlice(flagRepo)
	tag, _ := cmd.Flags().GetStringSlice(flagTag)

	switch {
	case all && (len(repo) > 0 || len(tag) > 0):
		return fmt.Errorf("--%s нельзя сочетать с --%s и --%s", flagAll, flagRepo, flagTag)
	case !all && len(repo) == 0 && len(tag) == 0:
		return fmt.Errorf("укажите, где создавать ветку: --%s, --%s или --%s", flagRepo, flagTag, flagAll)
	}

	return nil
}

func branchRepo(ctx context.Context, e *env, r manifest.ResolvedRepo, name string, dry bool) outcome {
	dir, done := e.openRepo(ctx, r)
	if done != nil {
		return *done
	}

	d, err := e.git.Status(ctx, dir)
	if err != nil {
		return failure(r.Name, err)
	}

	if d.Modified > 0 {
		return result(r.Name, report.Skip, "есть локальные изменения (%d)", d.Modified)
	}

	exists, err := e.git.BranchExists(ctx, dir, name)
	if err != nil {
		return failure(r.Name, err)
	}

	if exists {
		return result(r.Name, report.Skip, "ветка %s уже существует", name)
	}

	onRemote, err := e.git.RemoteBranchExists(ctx, dir, defaultRemote, name)
	if err != nil {
		return failure(r.Name, err)
	}

	if onRemote {
		return result(r.Name, report.Skip, "ветка %s уже есть на %s (используйте gir checkout)", name, defaultRemote)
	}

	start, err := e.startPoint(ctx, dir, r.Branch)
	if err != nil {
		return failure(r.Name, err)
	}

	if start == "" {
		return result(r.Name, report.Fail, "базовой ветки %s нет ни локально, ни на %s (выполните gir sync)", r.Branch, defaultRemote)
	}

	if dry {
		return result(r.Name, report.OK, "план: создать %s от %s и переключиться", name, start)
	}

	if err = e.git.CreateBranch(ctx, dir, name, start); err != nil {
		return failure(r.Name, err)
	}

	return result(r.Name, report.OK, "создана %s от %s", name, start)
}

func newCheckoutCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "checkout <имя> | --base",
		Short: "Переключить репозитории на ветку или на их базовые ветки",
		Long: `Переключает выбранные репозитории (по умолчанию все) на ветку <имя>. Ветка только
на origin (по последнему fetch) превращается в локальную с upstream. Репозитории, где такой ветки
нет, пропускаются (skip), как и репозитории с локальными изменениями.

С --base каждый репозиторий переключается на свою базовую ветку (branch в манифесте).`,
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: completeBranches,
		RunE:              runCheckout,
	}

	addSelectFlags(cmd)
	addRunFlags(cmd)
	addDryRunFlag(cmd)
	cmd.Flags().Bool(flagBase, false, "переключить на базовую ветку каждого репозитория")

	return cmd
}

// checkoutOutcome — результат и признак «ветки нет в этом репозитории».
type checkoutOutcome struct {
	outcome
	missing bool
}

func runCheckout(cmd *cobra.Command, args []string) error {
	base, _ := cmd.Flags().GetBool(flagBase)

	switch {
	case base && len(args) > 0:
		return fmt.Errorf("--%s нельзя сочетать с именем ветки", flagBase)
	case !base && len(args) == 0:
		return fmt.Errorf("укажите имя ветки или --%s", flagBase)
	}

	var name string

	if !base {
		name = args[0]
		if err := manifest.ValidateBranch(name); err != nil {
			return err
		}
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
	asJSON, _ := cmd.Flags().GetBool(flagJSON)

	res := runner.Map(cmd.Context(), jobs, repos, func(ctx context.Context, r manifest.ResolvedRepo) checkoutOutcome {
		target := name
		if base {
			target = r.Branch
		}

		return checkoutRepo(ctx, e, r, target, dry)
	})

	outs := make([]outcome, len(res))
	missing, touched := 0, 0

	for i, r := range res {
		outs[i] = r.outcome

		switch {
		case r.missing:
			missing++
		case r.entry.Result != report.Skip:
			touched++
		}
	}

	// Опечатка в имени ветки не должна выглядеть как успех: ветки нет нигде, где
	// это удалось проверить, и ни один репозиторий не переключён.
	if !base && missing > 0 && touched == 0 {
		warnf(cmd.ErrOrStderr(), "ветки %s нет ни в одном из проверенных репозиториев", name)
	}

	return finish(cmd, outs, asJSON)
}

func checkoutRepo(ctx context.Context, e *env, r manifest.ResolvedRepo, target string, dry bool) checkoutOutcome {
	out := func(o outcome) checkoutOutcome { return checkoutOutcome{outcome: o} }

	dir, done := e.openRepo(ctx, r)
	if done != nil {
		return out(*done)
	}

	if cur, err := e.git.CurrentBranch(ctx, dir); err == nil && cur == target {
		return out(result(r.Name, report.OK, "уже на %s", target))
	}

	d, err := e.git.Status(ctx, dir)
	if err != nil {
		return out(failure(r.Name, err))
	}

	if d.Modified > 0 {
		return out(result(r.Name, report.Skip, "есть локальные изменения (%d)", d.Modified))
	}

	local, err := e.git.BranchExists(ctx, dir, target)
	if err != nil {
		return out(failure(r.Name, err))
	}

	if local {
		if dry {
			return out(result(r.Name, report.OK, "план: переключиться на %s", target))
		}

		if err = e.git.Switch(ctx, dir, target); err != nil {
			return out(failure(r.Name, err))
		}

		return out(result(r.Name, report.OK, "переключён на %s", target))
	}

	remote, err := e.git.RemoteBranchExists(ctx, dir, defaultRemote, target)
	if err != nil {
		return out(failure(r.Name, err))
	}

	if !remote {
		o := result(r.Name, report.Skip, "ветки %s нет ни локально, ни на %s (список обновляет gir fetch)", target, defaultRemote)

		return checkoutOutcome{outcome: o, missing: true}
	}

	if dry {
		return out(result(r.Name, report.OK, "план: создать %s из %s/%s и переключиться", target, defaultRemote, target))
	}

	if err = e.git.SwitchTrack(ctx, dir, defaultRemote, target); err != nil {
		return out(failure(r.Name, err))
	}

	return out(result(r.Name, report.OK, "создана %s из %s/%s и выбрана", target, defaultRemote, target))
}
