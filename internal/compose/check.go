package compose

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// RepoDir — клон репозитория workspace.
type RepoDir struct {
	Name string
	Dir  string // абсолютный путь
}

// Problem — причина, по которой сервис не соберётся.
type Problem struct {
	Service string
	Msg     string
}

func (p Problem) String() string { return p.Service + ": " + p.Msg }

type composeFile struct {
	Services map[string]struct {
		Build any `yaml:"build"`
	} `yaml:"services"`
}

// CheckBuilds читает compose-файлы и для каждого сервиса с `build` и локальным
// контекстом проверяет: каталог контекста существует (иначе — репозиторий не
// клонирован) и в нём есть Dockerfile. Контексты с переменными ($), удалённые
// контексты (URL, git) и `dockerfile_inline` не проверяются. Относительные пути
// отсчитываются от каталога первого compose-файла, как в docker compose.
func CheckBuilds(files []string, repos []RepoDir) ([]Problem, error) {
	if len(files) == 0 {
		return nil, nil
	}

	projectDir := filepath.Dir(files[0])

	type spec struct {
		ctx, dockerfile string
		inline          bool
	}

	// Позднее определение build заменяет раннее целиком (упрощение: compose
	// сливает словари, но для проверки существования достаточно последнего).
	specs := map[string]spec{}

	for _, f := range files {
		data, err := os.ReadFile(f) //nolint:gosec // путь из манифеста
		if err != nil {
			return nil, err
		}

		var cf composeFile
		if err := yaml.Unmarshal(data, &cf); err != nil {
			return nil, fmt.Errorf("%s: не удалось разобрать compose-файл: %w", filepath.Base(f), err)
		}

		for n, svc := range cf.Services {
			if ctx, dockerfile, inline, ok := buildSpec(svc.Build); ok {
				specs[n] = spec{ctx, dockerfile, inline}
			}
		}
	}

	names := make([]string, 0, len(specs))
	for n := range specs {
		names = append(names, n)
	}

	sort.Strings(names)

	var problems []Problem

	for _, n := range names {
		sp := specs[n]
		if sp.inline {
			continue
		}

		if p := checkBuild(n, projectDir, sp.ctx, sp.dockerfile, repos); p != nil {
			problems = append(problems, *p)
		}
	}

	return problems, nil
}

// buildSpec достаёт context и dockerfile из `build:` (строка или словарь).
func buildSpec(b any) (ctx, dockerfile string, inline, ok bool) {
	switch v := b.(type) {
	case string:
		return v, "", false, v != ""
	case map[string]any:
		c, _ := v["context"].(string)
		d, _ := v["dockerfile"].(string)
		_, in := v["dockerfile_inline"]

		if c == "" {
			c = "."
		}

		return c, d, in, true
	}

	return "", "", false, false
}

func isRemoteContext(ctx string) bool {
	return strings.Contains(ctx, "://") || strings.HasPrefix(ctx, "git@") ||
		strings.HasPrefix(ctx, "github.com/") || strings.HasPrefix(ctx, "docker-image://")
}

func checkBuild(service, projectDir, ctx, dockerfile string, repos []RepoDir) *Problem {
	if strings.Contains(ctx, "$") || strings.Contains(dockerfile, "$") || isRemoteContext(ctx) {
		return nil
	}

	dir := ctx
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(projectDir, dir)
	}

	dir = filepath.Clean(dir)

	owner := ownerRepo(dir, repos)

	fi, err := os.Stat(dir)

	switch {
	case err != nil || !fi.IsDir():
		if owner != nil {
			return &Problem{service, notCloned(owner.Name)}
		}

		return &Problem{service, fmt.Sprintf("каталог контекста сборки %s не найден", ctx)}
	case owner != nil && dirEmpty(owner.Dir):
		return &Problem{service, notCloned(owner.Name)}
	}

	df := dockerfile
	if df == "" {
		df = "Dockerfile"
	}

	if !filepath.IsAbs(df) {
		df = filepath.Join(dir, df)
	}

	if isFile(df) || (dockerfile == "" && isFile(filepath.Join(dir, "dockerfile"))) {
		return nil
	}

	where := "в " + ctx
	if owner != nil {
		where = "в репозитории " + owner.Name
	}

	name := "Dockerfile"
	if dockerfile != "" {
		name = dockerfile
	}

	return &Problem{service, fmt.Sprintf("%s нет %s: добавьте его или поправьте build в compose-файле", where, name)}
}

func notCloned(repo string) string {
	return fmt.Sprintf("репозиторий %s не клонирован: выполните `gir sync --repo %s`", repo, repo)
}

// ownerRepo возвращает репозиторий, внутри клона которого лежит каталог dir.
func ownerRepo(dir string, repos []RepoDir) *RepoDir {
	for i := range repos {
		rel, err := filepath.Rel(repos[i].Dir, dir)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return &repos[i]
		}
	}

	return nil
}

func dirEmpty(dir string) bool {
	entries, err := os.ReadDir(dir)

	return err == nil && len(entries) == 0
}

func isFile(p string) bool {
	fi, err := os.Stat(p)

	return err == nil && fi.Mode().IsRegular()
}

// FormatProblems собирает проблемы в одно сообщение об ошибке.
func FormatProblems(problems []Problem) string {
	var b strings.Builder

	b.WriteString("сборка невозможна:")

	for _, p := range problems {
		b.WriteString("\n  - " + p.String())
	}

	return b.String()
}
