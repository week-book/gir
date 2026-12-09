package manifest

import (
	"fmt"
	"strings"

	"github.com/week-book/gir/internal/workspace"
)

// Source говорит, откуда взят адрес репозитория.
type Source string

// Источники адреса в порядке приоритета (docs/spec.md, §3).
const (
	SourceLocalRepo     Source = ".gir/config.yaml: repos.<имя>.url"
	SourceRepo          Source = "gir.yaml: repos.<имя>.url"
	SourceLocalTemplate Source = ".gir/config.yaml: url"
	SourceTemplate      Source = "gir.yaml: url"
)

// ResolvedRepo — репозиторий с итоговым адресом.
type ResolvedRepo struct {
	Repo
	Address string
	Source  Source
}

// ResolveURL выбирает адрес по первому найденному: локальный repos.<имя>.url →
// repos.<имя>.url манифеста → локальный url → url манифеста.
func (m *Manifest) ResolveURL(r Repo, local *workspace.LocalConfig) (string, Source, error) {
	switch {
	case local.RepoURL(r.Name) != "":
		return local.RepoURL(r.Name), SourceLocalRepo, nil
	case r.URL != "":
		return r.URL, SourceRepo, nil
	case local.Template() != "":
		u, err := expand(local.Template(), r)
		return u, SourceLocalTemplate, err
	case m.URL != "":
		u, err := expand(m.URL, r)
		return u, SourceTemplate, err
	}

	return "", "", fmt.Errorf("%s:%d: repos.%s: не удалось определить адрес: нет ни url репозитория, ни шаблона url", m.file, r.line, r.Name)
}

func expand(tmpl string, r Repo) (string, error) {
	if err := ValidateTemplate(tmpl); err != nil {
		return "", err
	}

	if strings.Contains(tmpl, "{group}") && r.Group == "" {
		return "", fmt.Errorf("repos.%s: шаблон %q содержит {group}, а группа не задана (ни у репо, ни в defaults.group)", r.Name, tmpl)
	}

	return strings.NewReplacer("{repo}", r.Name, "{group}", r.Group).Replace(tmpl), nil
}

// Resolve вычисляет адреса всех репозиториев. Ошибка в любом — ошибка
// конфигурации (код 2).
func (m *Manifest) Resolve(local *workspace.LocalConfig) ([]ResolvedRepo, error) {
	out := make([]ResolvedRepo, 0, len(m.Repos))

	for _, r := range m.Repos {
		u, src, err := m.ResolveURL(r, local)
		if err != nil {
			return nil, err
		}

		out = append(out, ResolvedRepo{Repo: r, Address: u, Source: src})
	}

	return out, nil
}
