package manifest

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

type parser struct {
	file string
}

func (p *parser) errf(n *yaml.Node, field, format string, args ...any) *Error {
	e := &Error{File: p.file, Field: field, Reason: fmt.Sprintf(format, args...)}
	if n != nil {
		e.Line = n.Line
	}

	return e
}

var yamlLineRe = regexp.MustCompile(`line (\d+): (.*)`)

// Parse разбирает манифест; file используется только в сообщениях об ошибках.
func Parse(file string, data []byte) (*Manifest, error) {
	p := &parser{file: file}

	var doc yaml.Node

	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, p.errf(nil, "", "файл пустой")
		}

		return nil, p.syntaxErr(err)
	}

	var extra yaml.Node
	if err := dec.Decode(&extra); err == nil {
		return nil, p.errf(&extra, "", "в файле больше одного YAML-документа")
	}

	root := resolveAlias(doc.Content[0])
	if root.Kind != yaml.MappingNode {
		return nil, p.errf(root, "", "ожидался словарь верхнего уровня")
	}

	return p.manifest(root)
}

func (p *parser) syntaxErr(err error) error {
	msg := strings.TrimPrefix(err.Error(), "yaml: ")
	e := &Error{File: p.file, Reason: msg}

	if m := yamlLineRe.FindStringSubmatch(msg); m != nil {
		e.Line, _ = strconv.Atoi(m[1])
		e.Reason = m[2]
	}

	return e
}

func resolveAlias(n *yaml.Node) *yaml.Node {
	for n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}

	return n
}

// field — пара ключ/значение словаря.
type field struct {
	key string
	kn  *yaml.Node
	val *yaml.Node
}

// fields разбирает словарь, отвергая повторные и неизвестные ключи.
func (p *parser) fields(n *yaml.Node, path string, known ...string) ([]field, error) {
	n = resolveAlias(n)
	if n.Kind != yaml.MappingNode {
		return nil, p.errf(n, path, "ожидался словарь")
	}

	seen := make(map[string]bool, len(n.Content)/2)
	out := make([]field, 0, len(n.Content)/2)

	for i := 0; i+1 < len(n.Content); i += 2 {
		kn, vn := n.Content[i], resolveAlias(n.Content[i+1])

		if kn.Kind != yaml.ScalarNode {
			return nil, p.errf(kn, path, "ключ должен быть строкой")
		}

		key := kn.Value
		full := join(path, key)

		if seen[key] {
			return nil, p.errf(kn, full, "повторный ключ")
		}

		seen[key] = true

		if known != nil && !contains(known, key) {
			return nil, p.errf(kn, full, "неизвестное поле (допустимы: %s)", strings.Join(known, ", "))
		}

		out = append(out, field{key: key, kn: kn, val: vn})
	}

	return out, nil
}

func join(path, key string) string {
	if path == "" {
		return key
	}

	return path + "." + key
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}

	return false
}

// str читает скалярную строку; null считается пустой строкой.
func (p *parser) str(n *yaml.Node, path string) (string, error) {
	if n.Kind == yaml.ScalarNode && n.Tag == "!!null" {
		return "", nil
	}

	if n.Kind != yaml.ScalarNode || n.Tag == "!!seq" || n.Tag == "!!map" {
		return "", p.errf(n, path, "ожидалась строка")
	}

	return n.Value, nil
}

func (p *parser) strList(n *yaml.Node, path string) ([]string, error) {
	if n.Kind == yaml.ScalarNode && n.Tag == "!!null" {
		return nil, nil
	}

	if n.Kind != yaml.SequenceNode {
		return nil, p.errf(n, path, "ожидался список строк")
	}

	out := make([]string, 0, len(n.Content))

	for i, c := range n.Content {
		c = resolveAlias(c)

		s, err := p.str(c, fmt.Sprintf("%s[%d]", path, i))
		if err != nil {
			return nil, err
		}

		if s == "" {
			return nil, p.errf(c, fmt.Sprintf("%s[%d]", path, i), "пустое значение")
		}

		out = append(out, s)
	}

	return out, nil
}

func (p *parser) manifest(root *yaml.Node) (*Manifest, error) {
	fs, err := p.fields(root, "", "version", "name", "url", "defaults", "repos", "compose")
	if err != nil {
		return nil, err
	}

	m := &Manifest{
		file:     p.file,
		Defaults: Defaults{Branch: DefaultBranch, Dir: DefaultDir},
		Compose:  Compose{Files: []string{DefaultCompose}},
	}

	byKey := map[string]field{}
	for _, f := range fs {
		byKey[f.key] = f
	}

	if err := p.top(m, byKey, root); err != nil {
		return nil, err
	}

	if f, ok := byKey["defaults"]; ok {
		if err := p.defaults(m, f.val); err != nil {
			return nil, err
		}
	}

	if f, ok := byKey["compose"]; ok {
		if err := p.compose(m, f.val); err != nil {
			return nil, err
		}
	}

	rf, ok := byKey["repos"]
	if !ok {
		return nil, p.errf(root, "repos", "обязательное поле не задано")
	}

	if err := p.repos(m, rf.val); err != nil {
		return nil, err
	}

	return m, nil
}

func (p *parser) top(m *Manifest, byKey map[string]field, root *yaml.Node) error {
	vf, ok := byKey["version"]
	if !ok {
		return p.errf(root, "version", "обязательное поле не задано")
	}

	s, err := p.str(vf.val, "version")
	if err != nil {
		return err
	}

	v, convErr := strconv.Atoi(s)
	if convErr != nil || v != SupportedVersion {
		return p.errf(vf.val, "version", "поддерживается только версия %d, указано %q", SupportedVersion, s)
	}

	m.Version = v

	nf, ok := byKey["name"]
	if !ok {
		return p.errf(root, "name", "обязательное поле не задано")
	}

	if m.Name, err = p.str(nf.val, "name"); err != nil {
		return err
	}

	if !nameRe.MatchString(m.Name) {
		return p.errf(nf.val, "name", "недопустимое имя %q: нужно [a-z0-9][a-z0-9_-]*", m.Name)
	}

	if uf, ok := byKey["url"]; ok {
		if m.URL, err = p.str(uf.val, "url"); err != nil {
			return err
		}

		if err := p.template(uf.val, "url", m.URL); err != nil {
			return err
		}
	}

	return nil
}

func (p *parser) template(n *yaml.Node, path, tmpl string) error {
	if err := ValidateTemplate(tmpl); err != nil {
		return p.errf(n, path, "%v", err)
	}

	return nil
}

// ValidateTemplate проверяет шаблон адреса: обязателен {repo}, допустим {group}.
func ValidateTemplate(tmpl string) error {
	if tmpl == "" {
		return errors.New("шаблон адреса пустой")
	}

	if strings.HasPrefix(tmpl, "-") {
		return fmt.Errorf("адрес не может начинаться с «-»: %q", tmpl)
	}

	if strings.ContainsAny(tmpl, " \t\r\n") {
		return fmt.Errorf("адрес содержит пробельные символы: %q", tmpl)
	}

	for _, ph := range placeRe.FindAllString(tmpl, -1) {
		if ph != "{repo}" && ph != "{group}" {
			return fmt.Errorf("неизвестная подстановка %s (допустимы {repo} и {group})", ph)
		}
	}

	if !strings.Contains(tmpl, "{repo}") {
		return errors.New("шаблон адреса должен содержать {repo}")
	}

	return nil
}

func (p *parser) defaults(m *Manifest, n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode && n.Tag == "!!null" {
		return nil
	}

	fs, err := p.fields(n, "defaults", "branch", "dir", "group")
	if err != nil {
		return err
	}

	for _, f := range fs {
		path := "defaults." + f.key

		s, err := p.str(f.val, path)
		if err != nil {
			return err
		}

		if s == "" {
			return p.errf(f.val, path, "значение не может быть пустым")
		}

		switch f.key {
		case "branch":
			if err := ValidateBranch(s); err != nil {
				return p.errf(f.val, path, "%v", err)
			}

			m.Defaults.Branch = s
		case "dir":
			if err := validateRelPath(s); err != nil {
				return p.errf(f.val, path, "%v", err)
			}

			m.Defaults.Dir = s
		case "group":
			if err := validateGroup(s); err != nil {
				return p.errf(f.val, path, "%v", err)
			}

			m.Defaults.Group = s
		}
	}

	return nil
}

func validateGroup(g string) error {
	if !groupRe.MatchString(g) {
		return fmt.Errorf("недопустимая группа %q", g)
	}

	return nil
}

func (p *parser) compose(m *Manifest, n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode && n.Tag == "!!null" {
		return nil
	}

	fs, err := p.fields(n, "compose", "files", "env_file")
	if err != nil {
		return err
	}

	for _, f := range fs {
		path := "compose." + f.key

		switch f.key {
		case "files":
			list, err := p.strList(f.val, path)
			if err != nil {
				return err
			}

			if len(list) == 0 {
				return p.errf(f.val, path, "список не может быть пустым")
			}

			for i, s := range list {
				if err := validateRelPath(s); err != nil {
					return p.errf(f.val, fmt.Sprintf("%s[%d]", path, i), "%v", err)
				}
			}

			m.Compose.Files = list
		case "env_file":
			s, err := p.str(f.val, path)
			if err != nil {
				return err
			}

			if err := validateRelPath(s); err != nil {
				return p.errf(f.val, path, "%v", err)
			}

			m.Compose.EnvFile = s
		}
	}

	return nil
}

func (p *parser) repos(m *Manifest, n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		if n.Kind == yaml.ScalarNode && n.Tag == "!!null" {
			return p.errf(n, "repos", "нужен хотя бы один репозиторий")
		}

		return p.errf(n, "repos", "ожидался словарь «имя: настройки»")
	}

	fs, err := p.fields(n, "repos")
	if err != nil {
		return err
	}

	if len(fs) == 0 {
		return p.errf(n, "repos", "нужен хотя бы один репозиторий")
	}

	for _, f := range fs {
		path := "repos." + f.key

		if !repoRe.MatchString(f.key) {
			return p.errf(f.kn, path, "недопустимое имя репозитория %q: нужно [A-Za-z0-9][A-Za-z0-9._-]*", f.key)
		}

		r, err := p.repo(m, f, path)
		if err != nil {
			return err
		}

		m.Repos = append(m.Repos, r)
	}

	return nil
}

func (p *parser) repo(m *Manifest, f field, path string) (Repo, error) {
	r := Repo{Name: f.key, Branch: m.Defaults.Branch, Group: m.Defaults.Group, line: f.kn.Line}

	if f.val.Kind == yaml.ScalarNode && f.val.Tag == "!!null" {
		return r, nil
	}

	fs, err := p.fields(f.val, path, "url", "branch", "group", "tags")
	if err != nil {
		return r, err
	}

	for _, kv := range fs {
		fp := path + "." + kv.key

		if kv.key == "tags" {
			tags, err := p.strList(kv.val, fp)
			if err != nil {
				return r, err
			}

			for i, t := range tags {
				if !tagRe.MatchString(t) {
					return r, p.errf(kv.val, fmt.Sprintf("%s[%d]", fp, i), "недопустимый тег %q", t)
				}
			}

			r.Tags = tags

			continue
		}

		s, err := p.str(kv.val, fp)
		if err != nil {
			return r, err
		}

		if s == "" {
			return r, p.errf(kv.val, fp, "значение не может быть пустым")
		}

		switch kv.key {
		case "url":
			if strings.HasPrefix(s, "-") || strings.ContainsAny(s, " \t\r\n") {
				return r, p.errf(kv.val, fp, "недопустимый адрес %q", s)
			}

			r.URL = s
		case "branch":
			if err := ValidateBranch(s); err != nil {
				return r, p.errf(kv.val, fp, "%v", err)
			}

			r.Branch = s
		case "group":
			if err := validateGroup(s); err != nil {
				return r, p.errf(kv.val, fp, "%v", err)
			}

			r.Group = s
		}
	}

	return r, nil
}
