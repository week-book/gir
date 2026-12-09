package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/week-book/gir/internal/manifest"
	"github.com/week-book/gir/internal/workspace"
)

func newInitCmd() *cobra.Command {
	var (
		name        string
		url         string
		repos       []string
		dryRun      bool
		withCompose bool
	)

	cmd := &cobra.Command{
		Use:   "init",
		Short: "Создать gir.yaml в текущем каталоге",
		Long: `Создаёт gir.yaml в текущем каталоге и дополняет .gitignore (repos/, .gir/, .env).
Репозитории берутся из --repo, а если флаг не задан — из уже клонированных git-репозиториев
в каталоге repos/. Существующий gir.yaml не перезаписывается.

С --compose дополнительно генерируется docker-compose.yml (и шаблон .env.example) для клонированных
репозиториев с Dockerfile в корне; порты берутся из EXPOSE. Если gir.yaml уже есть, он не меняется, а
compose-файл строится по нему. Существующий docker-compose.yml не трогается.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cwd, err := os.Getwd()
			if err != nil {
				return err
			}

			return runInit(cmd.OutOrStdout(), cmd.ErrOrStderr(), initOptions{
				dir: cwd, name: name, url: url, repos: repos, dryRun: dryRun, compose: withCompose,
			})
		},
	}

	cmd.Flags().StringVar(&name, "name", "", "имя workspace (по умолчанию — имя каталога)")
	cmd.Flags().StringVar(&url, "url", "", "шаблон адреса, например git@host:org/{repo}.git")
	cmd.Flags().StringSliceVar(&repos, "repo", nil, "репозитории workspace (через запятую)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "показать gir.yaml, ничего не записывая")
	cmd.Flags().BoolVar(&withCompose, "compose", false, "создать docker-compose.yml для репозиториев с Dockerfile")

	return cmd
}

type initOptions struct {
	dir, name, url string
	repos          []string
	dryRun         bool
	compose        bool
}

var nonNameRe = regexp.MustCompile(`[^a-z0-9_-]+`)

// defaultName делает из имени каталога допустимое имя workspace.
func defaultName(dir string) string {
	n := nonNameRe.ReplaceAllString(strings.ToLower(filepath.Base(dir)), "-")
	n = strings.Trim(n, "-_")

	if n == "" {
		return "workspace"
	}

	return n
}

func runInit(stdout, stderr io.Writer, o initOptions) error {
	manifestPath := filepath.Join(o.dir, workspace.ManifestName)

	if _, err := os.Lstat(manifestPath); err == nil {
		if o.compose {
			// Манифест не трогаем: --compose работает по уже существующему.
			m, loadErr := manifest.Load(manifestPath)
			if loadErr != nil {
				return loadErr
			}

			return initCompose(stdout, stderr, o.dir, m, o.dryRun)
		}

		return fmt.Errorf("%s уже существует, перезапись запрещена", workspace.ManifestName)
	}

	name := o.name
	if name == "" {
		name = defaultName(o.dir)
	}

	repos := o.repos
	if len(repos) == 0 {
		var err error
		if repos, err = discoverRepos(filepath.Join(o.dir, manifest.DefaultDir)); err != nil {
			return err
		}
	}

	content := renderManifest(name, o.url, repos)

	// Проверяем собственный результат тем же разбором, что и при чтении:
	// «создали файл, который сами же не принимаем» недопустимо.
	var parsed *manifest.Manifest

	if len(repos) > 0 {
		m, err := manifest.Parse(workspace.ManifestName, []byte(content))
		if err != nil {
			return fmt.Errorf("по заданным параметрам получается некорректный манифест: %w", err)
		}

		parsed = m

		if !reflect.DeepEqual(m.Names(), repos) {
			return fmt.Errorf("недопустимые имена репозиториев: %s", strings.Join(repos, ", "))
		}
	} else if _, err := manifest.Parse(workspace.ManifestName, []byte(content)); err != nil {
		var me *manifest.Error
		if !errors.As(err, &me) || me.Field != "repos" {
			return fmt.Errorf("по заданным параметрам получается некорректный манифест: %w", err)
		}
	}

	if o.dryRun {
		if _, err := io.WriteString(stdout, content); err != nil {
			return err
		}

		if o.compose && parsed != nil {
			return initCompose(stdout, stderr, o.dir, parsed, true)
		}

		return nil
	}

	if err := writeNew(manifestPath, content); err != nil {
		return err
	}

	_, _ = fmt.Fprintf(stderr, "создан %s (репозиториев: %d)\n", workspace.ManifestName, len(repos))

	added, err := ensureGitignore(filepath.Join(o.dir, ".gitignore"), manifest.DefaultDir+"/", workspace.StateDirName+"/", ".env")
	if err != nil {
		return err
	}

	if len(added) > 0 {
		_, _ = fmt.Fprintf(stderr, ".gitignore: добавлено %s\n", strings.Join(added, ", "))
	}

	if len(repos) == 0 {
		_, _ = fmt.Fprintf(stderr, "репозитории не найдены: впишите их в раздел repos файла %s (или запустите init с --repo)\n", workspace.ManifestName)
	}

	if o.url == "" {
		_, _ = fmt.Fprintf(stderr, "адрес не задан: укажите url в %s или в %s\n", workspace.ManifestName, filepath.Join(workspace.StateDirName, workspace.LocalConfigName))
	}

	if o.compose {
		if parsed == nil {
			_, _ = fmt.Fprintln(stderr, "docker-compose.yml не создан: в манифесте нет репозиториев")
			return nil
		}

		return initCompose(stdout, stderr, o.dir, parsed, false)
	}

	return nil
}

func renderManifest(name, url string, repos []string) string {
	var b strings.Builder

	b.WriteString("version: 1\n")
	b.WriteString("name: " + name + "\n\n")
	b.WriteString("# Шаблон адреса по умолчанию. {repo} — имя репозитория, {group} — его группа.\n")
	b.WriteString("# Адрес конкретного компьютера можно переопределить в .gir/config.yaml.\n")

	if url != "" {
		b.WriteString("url: " + strconv.Quote(url) + "\n")
	} else {
		b.WriteString("# url: \"git@github.com:org/{repo}.git\"\n")
	}

	b.WriteString("\ndefaults:\n  branch: " + manifest.DefaultBranch + "\n  dir: " + manifest.DefaultDir + "\n\nrepos:\n")

	if len(repos) == 0 {
		b.WriteString("  # my-service:\n  #   tags: [backend]\n")
	}

	for _, r := range repos {
		b.WriteString("  " + r + ":\n")
	}

	return b.String()
}

// discoverRepos возвращает имена подкаталогов dir, являющихся git-репозиториями.
func discoverRepos(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	var names []string

	for _, e := range entries {
		if !e.IsDir() {
			continue
		}

		if _, err := os.Lstat(filepath.Join(dir, e.Name(), ".git")); err == nil {
			names = append(names, e.Name())
		}
	}

	sort.Strings(names)

	return names, nil
}

func writeNew(path, content string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) //nolint:gosec // манифест предназначен для git
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%s уже существует, перезапись запрещена", filepath.Base(path))
		}

		return err
	}

	if _, err := f.WriteString(content); err != nil {
		_ = f.Close()
		return err
	}

	return f.Close()
}

// ensureGitignore дописывает недостающие строки и возвращает добавленные.
func ensureGitignore(path string, lines ...string) ([]string, error) {
	existing := map[string]bool{}

	data, err := os.ReadFile(path) //nolint:gosec // путь внутри workspace
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	sc := bufio.NewScanner(strings.NewReader(string(data)))
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		l = strings.TrimPrefix(l, "/")
		existing[strings.TrimSuffix(l, "/")] = true
	}

	var missing []string

	for _, l := range lines {
		if !existing[strings.TrimSuffix(l, "/")] {
			missing = append(missing, l)
		}
	}

	if len(missing) == 0 {
		return nil, nil
	}

	var b strings.Builder

	b.Write(data)

	if len(data) > 0 && !strings.HasSuffix(string(data), "\n") {
		b.WriteString("\n")
	}

	for _, l := range missing {
		b.WriteString(l + "\n")
	}

	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil { //nolint:gosec // .gitignore читается git
		return nil, err
	}

	return missing, nil
}
