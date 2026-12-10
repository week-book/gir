// Package lock читает и пишет .gir/lock.yaml: ветки и SHA репозиториев на момент `gir lock`.
// Файл локальный, в git не попадает (docs/spec.md, §5).
package lock

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Version — версия формата lock-файла.
const Version = 1

// ErrNotFound — lock-файла нет.
var ErrNotFound = errors.New("lock-файл не найден")

var shaRe = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// Entry — зафиксированное состояние одного репозитория.
type Entry struct {
	// Branch — ветка на момент фиксации; пусто при detached HEAD.
	Branch string `yaml:"branch,omitempty"`
	SHA    string `yaml:"sha"`
}

// Lock — содержимое .gir/lock.yaml.
type Lock struct {
	Version int              `yaml:"version"`
	Created string           `yaml:"created"`
	Repos   map[string]Entry `yaml:"repos"`
}

// New возвращает пустой lock с текущим временем.
func New(now time.Time) *Lock {
	return &Lock{Version: Version, Created: now.UTC().Format(time.RFC3339), Repos: map[string]Entry{}}
}

// Load читает lock-файл. Нет файла — ErrNotFound.
func Load(path string) (*Lock, error) {
	data, err := os.ReadFile(path) //nolint:gosec // путь внутри workspace
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}

	if err != nil {
		return nil, err
	}

	return Parse(path, data)
}

// Parse разбирает и проверяет lock-файл.
func Parse(file string, data []byte) (*Lock, error) {
	var l Lock

	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	if err := dec.Decode(&l); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: %s", file, strings.TrimPrefix(err.Error(), "yaml: "))
	}

	if l.Version != Version {
		return nil, fmt.Errorf("%s: version: поддерживается только %d, в файле %d", file, Version, l.Version)
	}

	for name, e := range l.Repos {
		if !shaRe.MatchString(e.SHA) {
			return nil, fmt.Errorf("%s: repos.%s.sha: %q не похоже на SHA коммита", file, name, e.SHA)
		}

		if strings.HasPrefix(e.Branch, "-") {
			return nil, fmt.Errorf("%s: repos.%s.branch: недопустимое имя ветки %q", file, name, e.Branch)
		}
	}

	if l.Repos == nil {
		l.Repos = map[string]Entry{}
	}

	return &l, nil
}

// Save атомарно записывает lock-файл (создаёт каталог .gir при необходимости).
func Save(path string, l *Lock) error {
	data, err := yaml.Marshal(l)
	if err != nil {
		return err
	}

	header := "# gir lock: создан командой `gir lock`, в git не коммитится.\n"

	return WriteFileAtomic(path, append([]byte(header), data...), 0o644) //nolint:gosec // файл не секретный
}

// WriteFileAtomic пишет файл через временный и переименование.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}

	name := tmp.Name()

	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)

		return err
	}

	if err = tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}

	if err = os.Chmod(name, perm); err != nil {
		_ = os.Remove(name)
		return err
	}

	if err = os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}

	return nil
}
