// Package workspace находит корень workspace и пути к его служебным файлам.
package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Имена служебных файлов и каталогов, см. docs/spec.md, §1.
const (
	ManifestName    = "gir.yaml"
	StateDirName    = ".gir"
	LocalConfigName = "config.yaml"
	LockName        = "lock.yaml"
)

// ErrNotFound — gir.yaml не найден ни в текущем каталоге, ни выше.
var ErrNotFound = errors.New("не найден gir.yaml (ни в текущем каталоге, ни выше)")

// Workspace описывает расположение workspace на диске.
type Workspace struct {
	Root string // абсолютный путь к каталогу с gir.yaml
}

// Find поднимается от start до первого каталога с gir.yaml.
func Find(start string) (*Workspace, error) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return nil, err
	}

	for {
		fi, err := os.Stat(filepath.Join(dir, ManifestName))

		switch {
		case err == nil && fi.Mode().IsRegular():
			return &Workspace{Root: dir}, nil
		case err != nil && !errors.Is(err, os.ErrNotExist):
			return nil, fmt.Errorf("поиск %s: %w", ManifestName, err)
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return nil, ErrNotFound
		}

		dir = parent
	}
}

// ManifestPath — путь к gir.yaml.
func (w *Workspace) ManifestPath() string { return filepath.Join(w.Root, ManifestName) }

// StateDir — каталог локального состояния .gir/.
func (w *Workspace) StateDir() string { return filepath.Join(w.Root, StateDirName) }

// LocalConfigPath — путь к .gir/config.yaml.
func (w *Workspace) LocalConfigPath() string { return filepath.Join(w.StateDir(), LocalConfigName) }

// LockPath — путь к .gir/lock.yaml.
func (w *Workspace) LockPath() string { return filepath.Join(w.StateDir(), LockName) }

// Abs превращает относительный путь манифеста в абсолютный. Путь не должен
// быть абсолютным и не должен выходить за пределы workspace.
func (w *Workspace) Abs(rel string) (string, error) {
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("путь %q должен быть относительным", rel)
	}

	p := filepath.Join(w.Root, rel)

	back, err := filepath.Rel(w.Root, p)
	if err != nil || back == ".." || strings.HasPrefix(back, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("путь %q выходит за пределы workspace", rel)
	}

	return p, nil
}
