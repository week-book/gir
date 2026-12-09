package manifest_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/week-book/gir/internal/manifest"
	"github.com/week-book/gir/internal/workspace"
)

const example = `version: 1
name: share
url: "git@github.com:week-book/{repo}.git"
defaults:
  branch: main
  dir: repos
  group: portal
repos:
  share-api:
    tags: [backend, service]
  share-wrapper:
    group: module
    branch: develop
    tags: [backend, lib]
  them:
compose:
  files: [docker-compose.yml, extra.yml]
  env_file: .env
`

func TestParseExample(t *testing.T) {
	m, err := manifest.Parse("gir.yaml", []byte(example))
	if err != nil {
		t.Fatal(err)
	}

	if m.Name != "share" || m.Version != 1 || m.URL != "git@github.com:week-book/{repo}.git" {
		t.Errorf("верхний уровень: %+v", m)
	}

	if got := m.Names(); !reflect.DeepEqual(got, []string{"share-api", "share-wrapper", "them"}) {
		t.Errorf("порядок репо: %v", got)
	}

	w, _ := m.Repo("share-wrapper")
	if w.Group != "module" || w.Branch != "develop" || !w.HasTag("lib") || w.HasTag("x") {
		t.Errorf("share-wrapper: %+v", w)
	}

	a, _ := m.Repo("share-api")
	if a.Group != "portal" || a.Branch != "main" {
		t.Errorf("defaults не применились: %+v", a)
	}

	th, ok := m.Repo("them")
	if !ok || th.Group != "portal" || th.Tags != nil {
		t.Errorf("пустой репо: %+v", th)
	}

	if _, ok := m.Repo("nope"); ok {
		t.Error("Repo(nope) нашёл несуществующий")
	}

	if want := []string{"docker-compose.yml", "extra.yml"}; !reflect.DeepEqual(m.Compose.Files, want) {
		t.Errorf("compose.files = %v", m.Compose.Files)
	}

	if m.RelDir(a) != filepath.Join("repos", "share-api") {
		t.Errorf("RelDir = %q", m.RelDir(a))
	}

	if a.Line() != 9 {
		t.Errorf("Line = %d", a.Line())
	}
}

func TestDefaults(t *testing.T) {
	m, err := manifest.Parse("gir.yaml", []byte("version: 1\nname: a\nrepos:\n  x:\n"))
	if err != nil {
		t.Fatal(err)
	}

	if m.Defaults != (manifest.Defaults{Branch: "main", Dir: "repos"}) {
		t.Errorf("defaults: %+v", m.Defaults)
	}

	if !reflect.DeepEqual(m.Compose.Files, []string{"docker-compose.yml"}) || m.Compose.EnvFile != "" {
		t.Errorf("compose: %+v", m.Compose)
	}

	// пустые блоки defaults и compose допустимы
	if _, err := manifest.Parse("gir.yaml", []byte("version: 1\nname: a\ndefaults:\ncompose:\nrepos:\n  x:\n")); err != nil {
		t.Errorf("пустые блоки: %v", err)
	}
}

func TestParseErrors(t *testing.T) {
	const head = "version: 1\nname: a\n"

	tests := []struct {
		name string
		src  string
		line int
		want string // подстрока: поле и причина
	}{
		{"пустой файл", "", 0, "пустой"},
		{"синтаксис", "version: [1\n", 1, ""},
		{"не словарь", "- a\n", 1, "словарь"},
		{"два документа", head + "repos:\n  x:\n---\nversion: 1\n", 5, "больше одного"},
		{"нет version", "name: a\nrepos:\n  x:\n", 1, "version: обязательное"},
		{"версия 2", "version: 2\nname: a\nrepos:\n  x:\n", 1, "только версия 1"},
		{"версия-строка", "version: one\nname: a\nrepos:\n  x:\n", 1, "version"},
		{"нет name", "version: 1\nrepos:\n  x:\n", 1, "name: обязательное"},
		{"плохое имя", "version: 1\nname: Bad_Name\nrepos:\n  x:\n", 2, "name: недопустимое"},
		{"нет repos", head, 1, "repos: обязательное"},
		{"repos пустой", head + "repos:\n", 3, "хотя бы один"},
		{"repos {}", head + "repos: {}\n", 3, "хотя бы один"},
		{"repos список", head + "repos: [a]\n", 3, "словарь"},
		{"неизвестное поле", head + "oops: 1\nrepos:\n  x:\n", 3, "oops: неизвестное поле"},
		{"неизвестное поле репо", head + "repos:\n  x:\n    color: red\n", 5, "repos.x.color: неизвестное поле"},
		{"повторный репо", head + "repos:\n  x:\n  x:\n", 5, "repos.x: повторный ключ"},
		{"повторный ключ", head + "name: b\nrepos:\n  x:\n", 3, "name: повторный"},
		{"плохое имя репо", head + "repos:\n  -x:\n", 4, "недопустимое имя репозитория"},
		{"url без repo", head + "url: git@h:x.git\nrepos:\n  x:\n", 3, "{repo}"},
		{"url неизвестная подстановка", head + "url: \"git@h:{org}/{repo}.git\"\nrepos:\n  x:\n", 3, "{org}"},
		{"url с дефиса", head + "url: \"-oProxy={repo}\"\nrepos:\n  x:\n", 3, "«-»"},
		{"url пробел", head + "url: \"a b/{repo}\"\nrepos:\n  x:\n", 3, "пробельные"},
		{"url репо с дефиса", head + "repos:\n  x:\n    url: --upload-pack=x\n", 5, "repos.x.url"},
		{"ветка с дефиса", head + "defaults:\n  branch: -x\nrepos:\n  x:\n", 4, "defaults.branch"},
		{"ветка с ..", head + "repos:\n  x:\n    branch: a..b\n", 5, "repos.x.branch"},
		{"ветка пустая", head + "repos:\n  x:\n    branch: \"\"\n", 5, "не может быть пустым"},
		{"dir абсолютный", head + "defaults:\n  dir: /abs\nrepos:\n  x:\n", 4, "defaults.dir: путь должен быть относительным"},
		{"dir выходит", head + "defaults:\n  dir: ../x\nrepos:\n  x:\n", 4, "выходит за пределы"},
		{"group плохая", head + "defaults:\n  group: \"a b\"\nrepos:\n  x:\n", 4, "defaults.group"},
		{"теги не список", head + "repos:\n  x:\n    tags: a\n", 5, "список"},
		{"тег пустой", head + "repos:\n  x:\n    tags: [\"\"]\n", 5, "repos.x.tags[0]"},
		{"тег с запятой", head + "repos:\n  x:\n    tags: [a, \"b,c\"]\n", 5, "repos.x.tags[1]"},
		{"тег-словарь", head + "repos:\n  x:\n    tags: [{a: b}]\n", 5, "ожидалась строка"},
		{"compose.files пуст", head + "compose:\n  files: []\nrepos:\n  x:\n", 4, "не может быть пустым"},
		{"compose.files выходит", head + "compose:\n  files: [../x.yml]\nrepos:\n  x:\n", 4, "compose.files[0]"},
		{"env_file абсолютный", head + "compose:\n  env_file: /e\nrepos:\n  x:\n", 4, "compose.env_file"},
		{"compose неизвестное", head + "compose:\n  up: 1\nrepos:\n  x:\n", 4, "compose.up: неизвестное"},
		{"defaults не словарь", head + "defaults: x\nrepos:\n  x:\n", 3, "defaults: ожидался словарь"},
		{"строка-словарь", head + "name: {a: b}\nrepos:\n  x:\n", 0, ""},
		{"ключ-не-строка", head + "? [a]\n: b\nrepos:\n  x:\n", 3, "ключ"},
		{"репо не словарь", head + "repos:\n  x: 5\n", 4, "repos.x: ожидался словарь"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := manifest.Parse("gir.yaml", []byte(tt.src))
			if err == nil {
				t.Fatal("ожидалась ошибка")
			}

			var me *manifest.Error
			if !errors.As(err, &me) {
				t.Fatalf("ожидалась *manifest.Error, получено %T: %v", err, err)
			}

			if me.File != "gir.yaml" {
				t.Errorf("File = %q", me.File)
			}

			if tt.line != 0 && me.Line != tt.line {
				t.Errorf("Line = %d, ожидалось %d (%v)", me.Line, tt.line, err)
			}

			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("ошибка %q не содержит %q", err, tt.want)
			}
		})
	}
}

func TestErrorFormat(t *testing.T) {
	cases := map[string]*manifest.Error{
		"gir.yaml: boom":              {File: "gir.yaml", Reason: "boom"},
		"gir.yaml:3: boom":            {File: "gir.yaml", Line: 3, Reason: "boom"},
		"gir.yaml:3: repos.x: boom":   {File: "gir.yaml", Line: 3, Field: "repos.x", Reason: "boom"},
		"a/gir.yaml: version: reason": {File: "a/gir.yaml", Field: "version", Reason: "reason"},
	}

	for want, e := range cases {
		if e.Error() != want {
			t.Errorf("получено %q, ожидалось %q", e.Error(), want)
		}
	}
}

func TestAliases(t *testing.T) {
	src := "version: 1\nname: a\nrepos:\n  x: &base\n    tags: [t]\n  y: *base\n"

	m, err := manifest.Parse("gir.yaml", []byte(src))
	if err != nil {
		t.Fatal(err)
	}

	if y, _ := m.Repo("y"); !y.HasTag("t") {
		t.Errorf("алиас не разворачивается: %+v", y)
	}
}

func TestValidateBranch(t *testing.T) {
	for _, ok := range []string{"main", "feature/x", "release-1.2", "v1.0.0", "a_b"} {
		if err := manifest.ValidateBranch(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}

	for _, bad := range []string{"", "-x", "a b", "a..b", "a:b", "a~1", "/a", "a/", "a.lock", "a.", "a@{1}", "a//b", "a\\b", "a?b"} {
		if err := manifest.ValidateBranch(bad); err == nil {
			t.Errorf("%q должна быть отвергнута", bad)
		}
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "gir.yaml")

	if _, err := manifest.Load(p); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("ожидалась ErrNotExist, получено %v", err)
	}

	if err := os.WriteFile(p, []byte(example), 0o600); err != nil {
		t.Fatal(err)
	}

	if m, err := manifest.Load(p); err != nil || m.Name != "share" {
		t.Errorf("Load: %v, %v", m, err)
	}

	if err := os.WriteFile(p, []byte("version: 3\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := manifest.Load(p); err == nil || !strings.HasPrefix(err.Error(), "gir.yaml:") {
		t.Errorf("ожидалась ошибка с именем файла, получено %v", err)
	}
}

func TestResolve(t *testing.T) {
	m, err := manifest.Parse("gir.yaml", []byte(strings.Replace(example, "  them:\n", "  them:\n  direct:\n    url: ssh://h/direct.git\n", 1)))
	if err != nil {
		t.Fatal(err)
	}

	// Без локального конфига — шаблон манифеста и явный адрес.
	rs, err := m.Resolve(&workspace.LocalConfig{})
	if err != nil {
		t.Fatal(err)
	}

	got := map[string]string{}
	src := map[string]manifest.Source{}

	for _, r := range rs {
		got[r.Name], src[r.Name] = r.Address, r.Source
	}

	if got["share-api"] != "git@github.com:week-book/share-api.git" || src["share-api"] != manifest.SourceTemplate {
		t.Errorf("share-api: %q %q", got["share-api"], src["share-api"])
	}

	if got["direct"] != "ssh://h/direct.git" || src["direct"] != manifest.SourceRepo {
		t.Errorf("direct: %q %q", got["direct"], src["direct"])
	}

	// Локальный шаблон с {group} и локальный адрес конкретного репо.
	local := &workspace.LocalConfig{
		URL:   "git@gitea.example:{group}/{repo}.git",
		Repos: map[string]workspace.LocalRepo{"them": {URL: "ssh://local/them.git"}},
	}

	rs, err = m.Resolve(local)
	if err != nil {
		t.Fatal(err)
	}

	for _, r := range rs {
		got[r.Name], src[r.Name] = r.Address, r.Source
	}

	want := map[string]string{
		"share-api":     "git@gitea.example:portal/share-api.git",
		"share-wrapper": "git@gitea.example:module/share-wrapper.git",
		"them":          "ssh://local/them.git",
		"direct":        "ssh://h/direct.git", // явный адрес манифеста приоритетнее локального шаблона
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("адреса: %v", got)
	}

	if src["them"] != manifest.SourceLocalRepo || src["share-api"] != manifest.SourceLocalTemplate {
		t.Errorf("источники: %v", src)
	}
}

func TestResolveErrors(t *testing.T) {
	// нет ни шаблона, ни адреса
	m, err := manifest.Parse("gir.yaml", []byte("version: 1\nname: a\nrepos:\n  x:\n"))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := m.Resolve(nil); err == nil || !strings.Contains(err.Error(), "gir.yaml:4: repos.x") {
		t.Errorf("нет адреса: %v", err)
	}

	// {group} без группы
	m, err = manifest.Parse("gir.yaml", []byte("version: 1\nname: a\nurl: \"h:{group}/{repo}\"\nrepos:\n  x:\n"))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := m.Resolve(&workspace.LocalConfig{}); err == nil || !strings.Contains(err.Error(), "{group}") {
		t.Errorf("{group} без группы: %v", err)
	}

	// некорректный локальный шаблон
	if _, err := m.Resolve(&workspace.LocalConfig{URL: "h:{nope}"}); err == nil {
		t.Error("плохой локальный шаблон должен давать ошибку")
	}
}
