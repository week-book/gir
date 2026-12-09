package workspace

import (
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// LocalConfig — .gir/config.yaml: настройки конкретного компьютера,
// в git и в bundle не попадают (docs/spec.md, §3).
type LocalConfig struct {
	URL   string               `yaml:"url"`
	Repos map[string]LocalRepo `yaml:"repos"`
	Jobs  int                  `yaml:"jobs"`
}

// LocalRepo — локальные настройки одного репозитория.
type LocalRepo struct {
	URL string `yaml:"url"`
}

// RepoURL возвращает локальный адрес репо или "".
func (c *LocalConfig) RepoURL(name string) string {
	if c == nil {
		return ""
	}

	return c.Repos[name].URL
}

// Template возвращает локальный шаблон адреса или "".
func (c *LocalConfig) Template() string {
	if c == nil {
		return ""
	}

	return c.URL
}

var yamlLineRe = regexp.MustCompile(`line (\d+): (.*)`)

// LoadLocalConfig читает локальный конфиг. Отсутствующий или пустой файл — не
// ошибка: возвращается пустой конфиг.
func LoadLocalConfig(path string) (*LocalConfig, error) {
	f, err := os.Open(path) //nolint:gosec // путь внутри workspace
	if errors.Is(err, os.ErrNotExist) {
		return &LocalConfig{}, nil
	}

	if err != nil {
		return nil, err
	}

	defer func() { _ = f.Close() }()

	return parseLocalConfig(path, f)
}

func parseLocalConfig(path string, r io.Reader) (*LocalConfig, error) {
	var c LocalConfig

	dec := yaml.NewDecoder(r)
	dec.KnownFields(true)

	if err := dec.Decode(&c); err != nil && !errors.Is(err, io.EOF) {
		msg := strings.TrimPrefix(err.Error(), "yaml: ")
		if m := yamlLineRe.FindStringSubmatch(msg); m != nil {
			n, _ := strconv.Atoi(m[1])
			return nil, fmt.Errorf("%s:%d: %s", path, n, m[2])
		}

		return nil, fmt.Errorf("%s: %s", path, msg)
	}

	if c.Jobs < 0 {
		return nil, fmt.Errorf("%s: jobs: значение не может быть отрицательным", path)
	}

	for name, r := range c.Repos {
		if strings.HasPrefix(r.URL, "-") || strings.ContainsAny(r.URL, " \t\r\n") {
			return nil, fmt.Errorf("%s: repos.%s.url: недопустимый адрес %q", path, name, r.URL)
		}
	}

	return &c, nil
}
