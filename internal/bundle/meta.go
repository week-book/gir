// Package bundle описывает формат архива переноса (gir bundle): метаданные, файл
// состояния для инкрементального режима, упаковку и безопасную распаковку tar.gz.
// Работа с git здесь не выполняется (см. internal/git и internal/cli).
package bundle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/week-book/gir/internal/manifest"
)

// Версии форматов.
const (
	FormatVersion = 1 // meta.json
	StateVersion  = 1 // файл состояния
)

// Имена файлов в архиве.
const (
	MetaName      = "meta.json"
	ManifestName  = "gir.yaml"
	WorkspaceFile = "workspace.bundle"
	// WorkspaceRepo — имя записи репозитория самого workspace (не бывает именем из манифеста).
	WorkspaceRepo = "."
)

var shaRe = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// RepoFile — путь bundle репозитория внутри архива.
func RepoFile(name string) string {
	if name == WorkspaceRepo {
		return WorkspaceFile
	}

	return "repos/" + name + ".bundle"
}

// Head — что было выбрано в репозитории при упаковке.
type Head struct {
	Branch string `json:"branch,omitempty"` // пусто при detached HEAD
	SHA    string `json:"sha"`
}

// RepoMeta — состояние одного репозитория на момент упаковки.
type RepoMeta struct {
	// File — путь bundle в архиве; пусто, если в инкрементальном режиме новых коммитов нет.
	File     string            `json:"file,omitempty"`
	Head     Head              `json:"head"`
	Branches map[string]string `json:"branches"`
	Tags     map[string]string `json:"tags"`
}

// Meta — содержимое meta.json.
type Meta struct {
	Format      int    `json:"format"`
	Name        string `json:"name"`
	Created     string `json:"created"`
	GirVersion  string `json:"gir_version,omitempty"`
	Incremental bool   `json:"incremental,omitempty"`
	// Since — время создания состояния, относительно которого сделан инкрементальный архив.
	Since string `json:"since,omitempty"`
	// Files — контрольные суммы SHA-256 всех файлов архива, кроме meta.json.
	Files map[string]string `json:"files"`
	// Repos — по имени репозитория; запись WorkspaceRepo — репозиторий самого workspace.
	Repos map[string]RepoMeta `json:"repos"`
}

// RepoNames возвращает имена репозиториев архива в алфавитном порядке (WorkspaceRepo первым).
func (m *Meta) RepoNames() []string {
	names := make([]string, 0, len(m.Repos))
	for n := range m.Repos {
		names = append(names, n)
	}

	sort.Slice(names, func(i, j int) bool {
		if (names[i] == WorkspaceRepo) != (names[j] == WorkspaceRepo) {
			return names[i] == WorkspaceRepo
		}

		return names[i] < names[j]
	})

	return names
}

// Encode сериализует метаданные.
func (m *Meta) Encode() ([]byte, error) {
	return json.MarshalIndent(m, "", "  ")
}

// ParseMeta разбирает и проверяет meta.json. Метаданные из архива недоверенные:
// имена используются для путей и аргументов git, поэтому проверяются строго.
func ParseMeta(data []byte) (*Meta, error) {
	var m Meta

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()

	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("%s: %w", MetaName, err)
	}

	if err := dec.Decode(new(struct{})); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: лишние данные после JSON", MetaName)
	}

	if err := m.validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", MetaName, err)
	}

	return &m, nil
}

func (m *Meta) validate() error {
	if m.Format != FormatVersion {
		return fmt.Errorf("формат архива %d не поддерживается (нужен %d): обновите gir", m.Format, FormatVersion)
	}

	if m.Name == "" {
		return errors.New("не задано имя workspace")
	}

	if len(m.Repos) == 0 {
		return errors.New("в архиве нет репозиториев")
	}

	for path, sum := range m.Files {
		if !validFile(path) {
			return fmt.Errorf("недопустимый файл в files: %q", path)
		}

		if len(sum) != 64 || strings.Trim(sum, "0123456789abcdef") != "" {
			return fmt.Errorf("files.%s: неверная контрольная сумма", path)
		}
	}

	if _, ok := m.Files[ManifestName]; !ok {
		return fmt.Errorf("в files нет %s", ManifestName)
	}

	for name, r := range m.Repos {
		if err := r.validate(name); err != nil {
			return fmt.Errorf("repos.%s: %w", name, err)
		}

		if r.File != "" {
			if _, ok := m.Files[r.File]; !ok {
				return fmt.Errorf("repos.%s: файл %s не указан в files", name, r.File)
			}
		}
	}

	return nil
}

func (r RepoMeta) validate(name string) error {
	if name != WorkspaceRepo {
		if err := manifest.ValidateRepoName(name); err != nil {
			return err
		}
	}

	if r.File != "" && r.File != RepoFile(name) {
		return fmt.Errorf("файл %q, ожидался %q", r.File, RepoFile(name))
	}

	if len(r.Branches) == 0 {
		return errors.New("нет веток")
	}

	if !shaRe.MatchString(r.Head.SHA) {
		return fmt.Errorf("head.sha: %q не похоже на SHA", r.Head.SHA)
	}

	if r.Head.Branch != "" {
		if err := manifest.ValidateBranch(r.Head.Branch); err != nil {
			return fmt.Errorf("head.branch: %w", err)
		}
	}

	return validateRefs(r.Branches, r.Tags)
}

func validateRefs(branches, tags map[string]string) error {
	for kind, refs := range map[string]map[string]string{"branches": branches, "tags": tags} {
		for n, sha := range refs {
			if err := manifest.ValidateBranch(n); err != nil {
				return fmt.Errorf("%s: %w", kind, err)
			}

			if !shaRe.MatchString(sha) {
				return fmt.Errorf("%s.%s: %q не похоже на SHA", kind, n, sha)
			}
		}
	}

	return nil
}

// validFile сообщает, допустимо ли имя файла внутри архива.
func validFile(p string) bool {
	switch p {
	case ManifestName, WorkspaceFile:
		return true
	}

	name, ok := strings.CutPrefix(p, "repos/")
	if !ok {
		return false
	}

	name, ok = strings.CutSuffix(name, ".bundle")

	return ok && manifest.ValidateRepoName(name) == nil
}

// RefState — ветки и теги одного репозитория в файле состояния.
type RefState struct {
	Branches map[string]string `yaml:"branches"`
	Tags     map[string]string `yaml:"tags"`
}

// State — файл состояния одной стороны для инкрементального переноса (gir bundle state).
type State struct {
	Version int                 `yaml:"version"`
	Name    string              `yaml:"name"`
	Created string              `yaml:"created"`
	Repos   map[string]RefState `yaml:"repos"`
}

// SHAs возвращает все SHA репозитория из состояния.
func (s *State) SHAs(repo string) []string {
	r, ok := s.Repos[repo]
	if !ok {
		return nil
	}

	seen := map[string]bool{}

	var out []string

	for _, refs := range []map[string]string{r.Branches, r.Tags} {
		for _, sha := range refs {
			if !seen[sha] {
				seen[sha] = true
				out = append(out, sha)
			}
		}
	}

	sort.Strings(out)

	return out
}

// Encode сериализует состояние.
func (s *State) Encode() ([]byte, error) {
	data, err := yaml.Marshal(s)
	if err != nil {
		return nil, err
	}

	return append([]byte("# gir bundle state: перенесите на другую сторону и передайте в gir bundle create --since\n"), data...), nil
}

// ParseState разбирает и проверяет файл состояния.
func ParseState(file string, data []byte) (*State, error) {
	var s State

	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("%s: %s", file, strings.TrimPrefix(err.Error(), "yaml: "))
	}

	if s.Version != StateVersion {
		return nil, fmt.Errorf("%s: version: поддерживается только %d, в файле %d", file, StateVersion, s.Version)
	}

	for name, r := range s.Repos {
		if name != WorkspaceRepo {
			if err := manifest.ValidateRepoName(name); err != nil {
				return nil, fmt.Errorf("%s: repos: %w", file, err)
			}
		}

		if err := validateRefs(r.Branches, r.Tags); err != nil {
			return nil, fmt.Errorf("%s: repos.%s: %w", file, name, err)
		}
	}

	return &s, nil
}
