package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/week-book/gir/internal/git"
	"github.com/week-book/gir/internal/manifest"
	"github.com/week-book/gir/internal/workspace"
)

const flagTimeout = "timeout"

// env — загруженный workspace: манифест, локальный конфиг, итоговые адреса.
type env struct {
	ws    *workspace.Workspace
	m     *manifest.Manifest
	local *workspace.LocalConfig
	repos []manifest.ResolvedRepo
	git   *git.Client
	// jobsN — параллелизм, уже вычисленный командой (см. jobs).
	jobsN int
}

func gitClient(cmd *cobra.Command) (*git.Client, error) {
	d, err := cmd.Flags().GetDuration(flagTimeout)
	if err != nil {
		return nil, err
	}

	if d <= 0 {
		return nil, fmt.Errorf("--%s должен быть положительным", flagTimeout)
	}

	return &git.Client{Timeout: d}, nil
}

// loadManifest находит workspace от текущего каталога и читает манифест с
// локальным конфигом. Любая ошибка здесь — ошибка конфигурации (код 2).
// Адреса не вычисляются: это нужно не всем командам (status работает без них).
func loadManifest(cmd *cobra.Command) (*env, error) {
	g, err := gitClient(cmd)
	if err != nil {
		return nil, err
	}

	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}

	ws, err := workspace.Find(cwd)
	if err != nil {
		return nil, err
	}

	m, err := manifest.Load(ws.ManifestPath())
	if err != nil {
		return nil, err
	}

	local, err := workspace.LoadLocalConfig(ws.LocalConfigPath())
	if err != nil {
		return nil, err
	}

	return &env{ws: ws, m: m, local: local, git: g}, nil
}

// load — как loadManifest, плюс проверка, что у каждого репо получается адрес.
func load(cmd *cobra.Command) (*env, error) {
	e, err := loadManifest(cmd)
	if err != nil {
		return nil, err
	}

	if e.repos, err = e.m.Resolve(e.local); err != nil {
		return nil, err
	}

	return e, nil
}

func (e *env) dir(r manifest.Repo) string {
	return e.ws.Root + string(os.PathSeparator) + e.m.RelDir(r)
}
