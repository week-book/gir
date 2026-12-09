package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/week-book/gir/internal/compose"
	"github.com/week-book/gir/internal/manifest"
	"github.com/week-book/gir/internal/workspace"
)

// initCompose создаёт docker-compose.yml и шаблон окружения для клонированных
// репозиториев с Dockerfile в корне. Существующие файлы не трогает. С dryRun
// печатает результат в stdout и ничего не записывает.
func initCompose(stdout, stderr io.Writer, dir string, m *manifest.Manifest, dryRun bool) error {
	composePath := filepath.Join(dir, m.Compose.Files[0])
	composeName := m.Compose.Files[0]

	if _, err := os.Lstat(composePath); err == nil {
		_, _ = fmt.Fprintf(stderr, "%s уже существует и не изменён\n", composeName)
		return nil
	}

	var (
		services           []compose.Service
		notCloned, noImage []string
	)

	for _, r := range m.Repos {
		repoDir := filepath.Join(dir, m.RelDir(r))

		if fi, err := os.Stat(repoDir); err != nil || !fi.IsDir() {
			notCloned = append(notCloned, r.Name)
			continue
		}

		svc, ok, err := compose.ServiceFor(r.Name, repoDir, contextPath(filepath.Dir(composePath), repoDir))
		if err != nil {
			return fmt.Errorf("%s: %w", r.Name, err)
		}

		if !ok {
			noImage = append(noImage, r.Name)
			continue
		}

		services = append(services, svc)
	}

	if len(notCloned) > 0 {
		_, _ = fmt.Fprintf(stderr, "не клонированы (Dockerfile не проверялся): %s; выполните gir sync и повторите gir init --compose\n", strings.Join(notCloned, ", "))
	}

	if len(noImage) > 0 {
		_, _ = fmt.Fprintf(stderr, "без Dockerfile в корне (в compose не включены): %s\n", strings.Join(noImage, ", "))
	}

	if len(services) == 0 {
		_, _ = fmt.Fprintf(stderr, "%s не создан: не найдено ни одного репозитория с Dockerfile\n", composeName)
		return nil
	}

	gen := compose.Generate(services)

	envName := m.Compose.EnvFile
	if envName == "" {
		envName = compose.DefaultEnvFile
	}

	examplePath := filepath.Join(dir, compose.ExampleName(envName))

	if dryRun {
		return printCompose(stdout, composeName, gen)
	}

	if err := os.MkdirAll(filepath.Dir(composePath), 0o750); err != nil {
		return err
	}

	if err := writeNew(composePath, gen.Compose); err != nil {
		return err
	}

	_, _ = fmt.Fprintf(stderr, "создан %s (сервисов: %d)\n", composeName, len(services))

	if gen.EnvExample != "" {
		if _, statErr := os.Lstat(examplePath); statErr == nil {
			_, _ = fmt.Fprintf(stderr, "%s уже существует и не изменён\n", compose.ExampleName(envName))
		} else {
			if err := writeNew(examplePath, gen.EnvExample); err != nil {
				return err
			}

			_, _ = fmt.Fprintf(stderr, "создан %s\n", compose.ExampleName(envName))
		}
	}

	ignore := []string{manifest.DefaultDir + "/", workspace.StateDirName + "/", compose.DefaultEnvFile}
	if envName != compose.DefaultEnvFile {
		ignore = append(ignore, envName)
	}

	added, err := ensureGitignore(filepath.Join(dir, ".gitignore"), ignore...)
	if err != nil {
		return err
	}

	if len(added) > 0 {
		_, _ = fmt.Fprintf(stderr, ".gitignore: добавлено %s\n", strings.Join(added, ", "))
	}

	return nil
}

func printCompose(stdout io.Writer, composeName string, gen compose.Generated) error {
	if _, err := fmt.Fprintf(stdout, "# --- %s ---\n%s", composeName, gen.Compose); err != nil {
		return err
	}

	if gen.EnvExample != "" {
		_, err := fmt.Fprintf(stdout, "# --- .env.example ---\n%s", gen.EnvExample)
		return err
	}

	return nil
}

// contextPath — путь каталога repoDir относительно каталога compose-файла, через «/».
func contextPath(composeDir, repoDir string) string {
	rel, err := filepath.Rel(composeDir, repoDir)
	if err != nil {
		return filepath.ToSlash(repoDir)
	}

	rel = filepath.ToSlash(rel)
	if !strings.HasPrefix(rel, "../") && rel != ".." {
		rel = "./" + rel
	}

	return rel
}
