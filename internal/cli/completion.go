package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/week-book/gir/internal/git"
	"github.com/week-book/gir/internal/manifest"
	"github.com/week-book/gir/internal/workspace"
)

func newCompletionCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "completion",
		Short: "Скрипт автодополнения для bash или zsh",
		Long: `Печатает в stdout скрипт автодополнения команд, флагов и значений (--repo, --tag, имена веток).
Дополняются подкоманды и флаги; имена репозиториев и тегов берутся из gir.yaml текущего workspace.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}

	cmd.AddCommand(
		&cobra.Command{
			Use:   "bash",
			Short: "Скрипт для bash (нужен пакет bash-completion)",
			Long: `Скрипт автодополнения для bash. Нужен пакет bash-completion.

Для текущей сессии:   source <(gir completion bash)
Постоянно (Linux):    gir completion bash | sudo tee /etc/bash_completion.d/gir
Без прав root:        gir completion bash > ~/.local/share/bash-completion/completions/gir`,
			Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return cmd.Root().GenBashCompletionV2(cmd.OutOrStdout(), true)
			},
		},
		&cobra.Command{
			Use:   "zsh",
			Short: "Скрипт для zsh",
			Long: `Скрипт автодополнения для zsh.

Для текущей сессии:   source <(gir completion zsh)
Постоянно:            gir completion zsh > "${fpath[1]}/_gir"
Если compinit не включён, добавьте в ~/.zshrc: autoload -U compinit; compinit`,
			Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return cmd.Root().GenZshCompletion(cmd.OutOrStdout())
			},
		},
	)

	return cmd
}

// completeCSV дополняет значение флага со списком через запятую: уже введённые
// элементы не предлагаются повторно, префикс до последней запятой сохраняется.
func completeCSV(candidates []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	prefix := ""
	last := toComplete

	if i := strings.LastIndex(toComplete, ","); i >= 0 {
		prefix, last = toComplete[:i+1], toComplete[i+1:]
	}

	used := strings.Split(strings.TrimSuffix(prefix, ","), ",")

	var out []string

	for _, c := range candidates {
		if strings.HasPrefix(c, last) && !slices.Contains(used, c) {
			out = append(out, prefix+c)
		}
	}

	return out, cobra.ShellCompDirectiveNoFileComp | cobra.ShellCompDirectiveNoSpace
}

// loadManifestQuiet читает манифест для автодополнения; вне workspace или при
// ошибке возвращает nil (дополнение просто пустое).
func loadManifestQuiet() *manifest.Manifest {
	cwd, err := os.Getwd()
	if err != nil {
		return nil
	}

	ws, err := workspace.Find(cwd)
	if err != nil {
		return nil
	}

	m, err := manifest.Load(ws.ManifestPath())
	if err != nil {
		return nil
	}

	return m
}

func completeRepoFlag(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	m := loadManifestQuiet()
	if m == nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	names := make([]string, len(m.Repos))
	for i, r := range m.Repos {
		names[i] = r.Name
	}

	return completeCSV(names, toComplete)
}

func completeTagFlag(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	m := loadManifestQuiet()
	if m == nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	var tags []string

	for _, r := range m.Repos {
		for _, t := range r.Tags {
			if !slices.Contains(tags, t) {
				tags = append(tags, t)
			}
		}
	}

	slices.Sort(tags)

	return completeCSV(tags, toComplete)
}

// completeBranches предлагает имена веток (локальных и origin по последнему fetch) всех
// клонированных репозиториев workspace. Сеть не используется.
func completeBranches(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	const noFile = cobra.ShellCompDirectiveNoFileComp

	if len(args) > 0 {
		return nil, noFile
	}

	if base, _ := cmd.Flags().GetBool(flagBase); base {
		return nil, noFile
	}

	m := loadManifestQuiet()
	if m == nil {
		return nil, noFile
	}

	cwd, err := os.Getwd()
	if err != nil {
		return nil, noFile
	}

	ws, err := workspace.Find(cwd)
	if err != nil {
		return nil, noFile
	}

	g := &git.Client{Timeout: 5 * time.Second}

	var names []string

	for _, r := range m.Repos {
		dir := filepath.Join(ws.Root, m.RelDir(r))
		if !g.IsRepo(cmd.Context(), dir) {
			continue
		}

		local, _ := g.Branches(cmd.Context(), dir)
		remote, _ := g.RemoteBranches(cmd.Context(), dir)

		for _, n := range append(local, remote...) {
			if strings.HasPrefix(n, toComplete) && !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
	}

	slices.Sort(names)

	return names, noFile
}
