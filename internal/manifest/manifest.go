// Package manifest разбирает и проверяет gir.yaml, см. docs/spec.md, §2.
package manifest

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Значения по умолчанию, см. docs/spec.md, §2.
const (
	DefaultBranch  = "main"
	DefaultDir     = "repos"
	DefaultCompose = "docker-compose.yml"
	// DefaultEnvFile используется, если env_file не задан и файл существует.
	DefaultEnvFile = ".env"

	// SupportedVersion — единственная поддерживаемая версия формата.
	SupportedVersion = 1
)

// Manifest — разобранный gir.yaml с применёнными значениями по умолчанию.
type Manifest struct {
	Version  int
	Name     string
	URL      string // шаблон адреса, может быть пустым
	Defaults Defaults
	Repos    []Repo // в порядке следования в файле
	Compose  Compose

	file string
}

// Defaults — блок defaults после подстановки значений по умолчанию.
type Defaults struct {
	Branch string
	Dir    string
	Group  string
}

// Repo — репозиторий workspace. Branch и Group уже учитывают defaults.
type Repo struct {
	Name   string
	URL    string // явный адрес из манифеста; пусто — использовать шаблон
	Branch string
	Group  string
	Tags   []string

	line int
}

// Compose — блок compose.
type Compose struct {
	Files   []string
	EnvFile string // пусто — .env, если существует
}

var (
	nameRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	repoRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	groupRe  = regexp.MustCompile(`^[A-Za-z0-9._][A-Za-z0-9._/-]*$`)
	tagRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]*$`)
	placeRe  = regexp.MustCompile(`\{[^{}]*\}`)
	badRefRe = regexp.MustCompile(`[\x00-\x20\x7f~^:?*\[\\]|\.\.|@\{|//`)
)

// Load читает и проверяет манифест из файла.
func Load(path string) (*Manifest, error) {
	data, err := os.ReadFile(path) //nolint:gosec // путь задаёт вызывающий
	if err != nil {
		return nil, err
	}

	return Parse(filepath.Base(path), data)
}

// Repo возвращает репозиторий по имени.
func (m *Manifest) Repo(name string) (Repo, bool) {
	for _, r := range m.Repos {
		if r.Name == name {
			return r, true
		}
	}

	return Repo{}, false
}

// Names возвращает имена репозиториев в порядке манифеста.
func (m *Manifest) Names() []string {
	names := make([]string, len(m.Repos))
	for i, r := range m.Repos {
		names[i] = r.Name
	}

	return names
}

// RelDir возвращает относительный путь клона репозитория внутри workspace.
func (m *Manifest) RelDir(r Repo) string {
	return filepath.Join(m.Defaults.Dir, r.Name)
}

// HasTag сообщает, что у репозитория есть тег.
func (r Repo) HasTag(tag string) bool {
	for _, t := range r.Tags {
		if t == tag {
			return true
		}
	}

	return false
}

// Line — строка репозитория в манифесте (для сообщений об ошибках).
func (r Repo) Line() int { return r.line }

// ValidateBranch проверяет имя ветки по правилам git (упрощённо и с запасом).
func ValidateBranch(b string) error {
	switch {
	case b == "":
		return fmt.Errorf("имя ветки пустое")
	case strings.HasPrefix(b, "-"):
		return fmt.Errorf("имя ветки не может начинаться с «-»: %q", b)
	case strings.HasPrefix(b, "/") || strings.HasSuffix(b, "/") || strings.HasSuffix(b, ".") || strings.HasSuffix(b, ".lock"):
		return fmt.Errorf("недопустимое имя ветки: %q", b)
	case badRefRe.MatchString(b):
		return fmt.Errorf("недопустимые символы в имени ветки: %q", b)
	}

	return nil
}

// ValidateRepoName проверяет имя репозитория по правилам манифеста.
func ValidateRepoName(n string) error {
	if !repoRe.MatchString(n) {
		return fmt.Errorf("недопустимое имя репозитория %q", n)
	}

	return nil
}

// validateRelPath проверяет, что путь относительный и не выходит из workspace.
func validateRelPath(p string) error {
	if p == "" {
		return fmt.Errorf("путь пустой")
	}

	if filepath.IsAbs(p) || strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`) {
		return fmt.Errorf("путь должен быть относительным: %q", p)
	}

	c := filepath.Clean(p)
	if c == ".." || strings.HasPrefix(c, ".."+string(filepath.Separator)) {
		return fmt.Errorf("путь выходит за пределы workspace: %q", p)
	}

	return nil
}
