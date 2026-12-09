package compose

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// DefaultEnvFile — файл окружения по умолчанию; шаблон лежит рядом с суффиксом .example.
const DefaultEnvFile = ".env"

// ExampleName возвращает имя шаблона для файла окружения (.env → .env.example).
func ExampleName(envFile string) string { return envFile + ".example" }

// EnvPlan — что делать с файлом окружения.
type EnvPlan struct {
	// Path — абсолютный путь для --env-file; пусто — флаг не передаётся.
	Path string
	// Create — файла нет, но есть шаблон: его нужно скопировать в Path.
	Create bool
	// Example — абсолютный путь шаблона (если он есть).
	Example string
}

// PlanEnv решает, какой файл окружения использовать. configured — compose.env_file
// из манифеста (пусто — .env, если он существует). Файл окружения не обязателен:
// если его нет, нет шаблона и он не задан явно, --env-file не передаётся.
// Явно заданный, но отсутствующий файл без шаблона — ошибка, если strict
// (для up); остальным командам он не нужен.
func PlanEnv(root, configured string, strict bool) (EnvPlan, error) {
	name := configured
	if name == "" {
		name = DefaultEnvFile
	}

	path := filepath.Join(root, name)
	example := filepath.Join(root, ExampleName(name))

	if exists(path) {
		return EnvPlan{Path: path, Example: pathIf(exists(example), example)}, nil
	}

	if exists(example) {
		return EnvPlan{Path: path, Create: true, Example: example}, nil
	}

	if configured != "" && strict {
		return EnvPlan{}, fmt.Errorf("файл окружения %s не найден и нет шаблона %s: создайте его или уберите compose.env_file из gir.yaml", name, ExampleName(name))
	}

	return EnvPlan{}, nil
}

// Apply создаёт файл окружения из шаблона, если нужно. Существующий файл
// никогда не перезаписывается.
func (p EnvPlan) Apply() error {
	if !p.Create {
		return nil
	}

	data, err := os.ReadFile(p.Example)
	if err != nil {
		return err
	}

	f, err := os.OpenFile(p.Path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil
		}

		return err
	}

	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}

	return f.Close()
}

func exists(p string) bool {
	fi, err := os.Stat(p)

	return err == nil && fi.Mode().IsRegular()
}

func pathIf(ok bool, p string) string {
	if ok {
		return p
	}

	return ""
}
