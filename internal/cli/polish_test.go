package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/week-book/gir/internal/gittest"
	"github.com/week-book/gir/internal/manifest"
	"github.com/week-book/gir/internal/ui"
	"github.com/week-book/gir/internal/workspace"
)

func TestUsageErrors(t *testing.T) {
	root, _ := newWorkspace(t, []string{"a"}, "a")

	cases := []struct {
		name string
		args []string
		want []string
	}{
		{"неизвестная команда", []string{"foo"}, []string{"gir: неизвестная команда \"foo\"", "Справка: gir --help"}},
		{"подсказка по опечатке", []string{"synk"}, []string{"Возможно, вы имели в виду: sync"}},
		{"лишний аргумент", []string{"status", "x"}, []string{"лишний аргумент \"x\"", "Справка: gir status --help"}},
		{"неизвестный флаг", []string{"sync", "--bogus"}, []string{"gir: неизвестный флаг: --bogus", "Справка: gir sync --help"}},
		{"неизвестный короткий флаг", []string{"sync", "-x"}, []string{"неизвестный флаг: -x\n"}},
		{"флаг без значения", []string{"sync", "--repo"}, []string{"флаг требует значения: --repo"}},
		{"неверное значение", []string{"sync", "--jobs", "abc"}, []string{"неверное значение \"abc\" для флага"}},
		{"мало аргументов", []string{"branch"}, []string{"нужно аргументов: 1, получено: 0", "Справка: gir branch --help"}},
		{"много аргументов", []string{"branch", "a", "b"}, []string{"нужно аргументов: 1, получено: 2"}},
		{"help неизвестной команды", []string{"help", "foo"}, []string{"неизвестная команда \"foo\""}},
		{"неизвестный репо", []string{"status", "--repo", "zzz"}, []string{"gir: --repo: неизвестный репозиторий \"zzz\""}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, out, errOut := run(t, root, c.args...)
			if code != ExitUsage {
				t.Errorf("код %d, ожидался %d", code, ExitUsage)
			}

			if out != "" {
				t.Errorf("stdout должен быть пуст: %q", out)
			}

			for _, w := range c.want {
				if !strings.Contains(errOut, w) {
					t.Errorf("в stderr нет %q:\n%s", w, errOut)
				}
			}

			if !strings.HasPrefix(errOut, "gir: ") {
				t.Errorf("сообщение должно начинаться с «gir: »: %q", errOut)
			}
		})
	}
}

func TestRepoFailedIsSilent(t *testing.T) {
	root, _ := newWorkspace(t, []string{"a"})
	// нет origin у клона без remote: fail
	dir := filepath.Join(root, "repos", "a")
	gittest.Run(t, "", "init", "-q", dir)
	gittest.Run(t, dir, "commit", "-q", "--allow-empty", "-m", "x")

	code, out, errOut := run(t, root, "fetch")
	if code != ExitFailed {
		t.Fatalf("код %d\n%s\n%s", code, out, errOut)
	}

	if strings.Contains(errOut, "операция завершилась") {
		t.Errorf("маркер ErrRepoFailed не должен печататься: %q", errOut)
	}

	if !strings.Contains(out, "fail") {
		t.Errorf("причина должна быть в отчёте:\n%s", out)
	}
}

func TestHelpIsRussian(t *testing.T) {
	root, _ := newWorkspace(t, []string{"a"})

	_, out, _ := run(t, root, "help", "sync")
	for _, w := range []string{"Использование:", "Флаги:", "Общие флаги:", "справка по команде sync"} {
		if !strings.Contains(out, w) {
			t.Errorf("в справке нет %q:\n%s", w, out)
		}
	}

	for _, bad := range []string{"Usage:", "Flags:", "Global Flags:", "help for"} {
		if strings.Contains(out, bad) {
			t.Errorf("в справке остался английский текст %q", bad)
		}
	}

	_, out, _ = run(t, root, "--help")
	if !strings.Contains(out, "Команды:") || !strings.Contains(out, "completion") || strings.Contains(out, "Available Commands") {
		t.Errorf("корневая справка:\n%s", out)
	}
}

func TestStatusJSON(t *testing.T) {
	root, _ := newWorkspace(t, []string{"clean", "dirty", "ahead", "gone", "plain", "detached"}, "clean", "dirty", "ahead", "detached")
	gittest.WriteFile(t, filepath.Join(root, "repos", "dirty"), "README.md", "changed\n")
	gittest.WriteFile(t, filepath.Join(root, "repos", "dirty"), "new.txt", "x\n")
	gittest.Commit(t, filepath.Join(root, "repos", "ahead"), "a.txt", "a", "a")
	gittest.Run(t, filepath.Join(root, "repos", "detached"), "checkout", "-q", "--detach")

	if err := os.MkdirAll(filepath.Join(root, "repos", "plain"), 0o750); err != nil {
		t.Fatal(err)
	}

	code, out, errOut := run(t, root, "status", "--json")
	if code != ExitOK {
		t.Fatalf("код %d: %s", code, errOut)
	}

	var got struct {
		Repos []statusRow `json:"repos"`
	}

	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("не JSON: %v\n%s", err, out)
	}

	by := map[string]statusRow{}
	for _, r := range got.Repos {
		by[r.Repo] = r
	}

	if len(got.Repos) != 6 || got.Repos[0].Repo != "clean" {
		t.Fatalf("порядок и число репо: %+v", got.Repos)
	}

	check := func(name string, ok bool) {
		t.Helper()

		if !ok {
			t.Errorf("%s: %+v", name, by[name])
		}
	}

	check("clean", by["clean"].State == "cloned" && by["clean"].Branch == "main" && by["clean"].Upstream && by["clean"].Modified == 0)
	check("dirty", by["dirty"].Modified == 1 && by["dirty"].Untracked == 1)
	check("ahead", by["ahead"].Ahead == 1 && by["ahead"].Behind == 0)
	check("gone", by["gone"].State == "missing" && by["gone"].Branch == "")
	check("plain", by["plain"].State == "not-a-repo")
	check("detached", by["detached"].Detached && by["detached"].Branch == "" && len(by["detached"].SHA) == 40)

	if strings.Contains(out, "\x1b[") {
		t.Error("JSON не должен содержать escape-последовательностей")
	}
}

func TestStatusColor(t *testing.T) {
	root, _ := newWorkspace(t, []string{"clean", "dirty", "gone"}, "clean", "dirty")
	gittest.WriteFile(t, filepath.Join(root, "repos", "dirty"), "README.md", "changed\n")

	forceColor(t, true)

	_, out, _ := run(t, root, "status")
	if !strings.Contains(out, "\x1b[32mчисто\x1b[0m") || !strings.Contains(out, "\x1b[33mизменено: 1\x1b[0m") || !strings.Contains(out, "\x1b[33mне клонирован\x1b[0m") {
		t.Errorf("ожидался цвет:\n%q", out)
	}

	_, plain, _ := run(t, root, "status", "--json")
	if strings.Contains(plain, "\x1b[") {
		t.Error("JSON не красится")
	}

	forceColor(t, false)

	_, out, _ = run(t, root, "status")
	if strings.Contains(out, "\x1b[") {
		t.Errorf("с NO_COLOR цвета быть не должно:\n%q", out)
	}
}

func TestReportColor(t *testing.T) {
	root, _ := newWorkspace(t, []string{"a", "b"}, "a")

	forceColor(t, true)

	code, out, _ := run(t, root, "fetch", "--dry-run")
	if code != ExitOK {
		t.Fatalf("код %d\n%s", code, out)
	}

	if !strings.Contains(out, "\x1b[32mok\x1b[0m") || !strings.Contains(out, "\x1b[33mskip\x1b[0m") {
		t.Errorf("ожидался цвет результатов:\n%q", out)
	}

	forceColor(t, false)

	_, out, _ = run(t, root, "fetch", "--dry-run", "--json")
	if strings.Contains(out, "\x1b[") {
		t.Errorf("JSON не красится: %q", out)
	}
}

func TestErrorPrefixColor(t *testing.T) {
	forceColor(t, true)

	var o, e bytes.Buffer

	t.Chdir(t.TempDir())

	if code := Run("test", []string{"nope"}, &o, &e); code != ExitUsage {
		t.Fatalf("код %d", code)
	}

	if !strings.HasPrefix(e.String(), "\x1b[31mgir:\x1b[0m ") {
		t.Errorf("префикс ошибки должен быть красным: %q", e.String())
	}
}

func TestDoctorJSON(t *testing.T) {
	gittest.Isolate(t)

	old := dockerBin
	dockerBin = "/nonexistent/docker"

	t.Cleanup(func() { dockerBin = old })

	code, out, errOut := run(t, t.TempDir(), "doctor", "--json")
	if code != ExitOK {
		t.Fatalf("код %d: %s", code, errOut)
	}

	var got struct {
		Checks  []check `json:"checks"`
		Summary struct{ OK, Warn, Fail int }
	}

	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("не JSON: %v\n%s", err, out)
	}

	if len(got.Checks) < 3 || got.Checks[0].Name != "git" || got.Checks[0].Result != resOK {
		t.Errorf("проверки: %+v", got.Checks)
	}

	if got.Summary.OK != 1 || got.Summary.Warn != 2 || got.Summary.Fail != 0 {
		t.Errorf("итоги: %+v", got.Summary)
	}
}

func TestDoctorColor(t *testing.T) {
	gittest.Isolate(t)

	old := dockerBin
	dockerBin = "/nonexistent/docker"

	t.Cleanup(func() { dockerBin = old })
	forceColor(t, true)

	_, out, _ := run(t, t.TempDir(), "doctor")
	if !strings.Contains(out, "\x1b[32mok\x1b[0m") || !strings.Contains(out, "\x1b[33mwarn\x1b[0m") {
		t.Errorf("ожидался цвет:\n%q", out)
	}
}

// forceColor включает (on) или выключает цвет независимо от терминала.
func forceColor(t *testing.T, on bool) {
	t.Helper()

	old := ui.Getenv

	ui.Getenv = func(k string) string {
		switch {
		case on && k == "CLICOLOR_FORCE":
			return "1"
		case !on && k == "NO_COLOR":
			return "1"
		}

		return ""
	}

	t.Cleanup(func() { ui.Getenv = old })
}

func TestCompletionScripts(t *testing.T) {
	root, _ := newWorkspace(t, []string{"a"})

	for shell, marker := range map[string]string{"bash": "bash completion V2 for gir", "zsh": "#compdef gir"} {
		code, out, errOut := run(t, root, "completion", shell)
		if code != ExitOK || !strings.Contains(out, marker) {
			t.Errorf("%s: код %d, stderr %q, вывод начинается с %q", shell, code, errOut, firstN(out, 80))
		}
	}

	if code, _, errOut := run(t, root, "completion", "fish"); code != ExitUsage || !strings.Contains(errOut, "fish") {
		t.Errorf("fish не поддерживается: код %d, %q", code, errOut)
	}

	if code, out, _ := run(t, root, "completion"); code != ExitOK || !strings.Contains(out, "bash") || !strings.Contains(out, "zsh") {
		t.Errorf("справка completion: %d\n%s", code, out)
	}
}

func firstN(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}

	return s
}

func TestCompleteRepoAndTagFlags(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "gir.yaml"), `version: 1
name: ws
url: "git@example.com:{repo}.git"
repos:
  api:
    tags: [backend, service]
  app:
    tags: [frontend, service]
  lib: {}
`)

	t.Chdir(root)

	got, _ := completeRepoFlag(nil, nil, "")
	if strings.Join(got, " ") != "api app lib" {
		t.Errorf("--repo: %v", got)
	}

	got, _ = completeRepoFlag(nil, nil, "api,a")
	if strings.Join(got, " ") != "api,app" {
		t.Errorf("повторно api предлагаться не должен: %v", got)
	}

	got, _ = completeTagFlag(nil, nil, "")
	if strings.Join(got, " ") != "backend frontend service" {
		t.Errorf("--tag: %v", got)
	}

	got, _ = completeTagFlag(nil, nil, "backend,s")
	if strings.Join(got, " ") != "backend,service" {
		t.Errorf("--tag с префиксом: %v", got)
	}

	t.Chdir(t.TempDir())

	if got, _ = completeRepoFlag(nil, nil, ""); len(got) != 0 {
		t.Errorf("вне workspace дополнений нет: %v", got)
	}

	if got, _ = completeTagFlag(nil, nil, ""); len(got) != 0 {
		t.Errorf("вне workspace дополнений нет: %v", got)
	}
}

func TestRealCompletionRequest(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "gir.yaml"), "version: 1\nname: ws\nurl: \"x/{repo}\"\nrepos:\n  api: {}\n  app: {}\n")

	code, out, errOut := run(t, root, "__complete", "status", "--repo", "a")
	if code != ExitOK {
		t.Fatalf("код %d: %s", code, errOut)
	}

	if !strings.Contains(out, "api") || !strings.Contains(out, "app") {
		t.Errorf("__complete:\n%s", out)
	}
}

func TestCompleteBranches(t *testing.T) {
	root, _ := newWorkspace(t, []string{"a", "b", "c"}, "a", "b")
	gittest.Run(t, filepath.Join(root, "repos", "a"), "branch", "feature-x")
	gittest.Run(t, filepath.Join(root, "repos", "b"), "branch", "feature-y")

	code, out, errOut := run(t, root, "__complete", "checkout", "feature")
	if code != ExitOK {
		t.Fatalf("код %d: %s", code, errOut)
	}

	if !strings.Contains(out, "feature-x") || !strings.Contains(out, "feature-y") || strings.Contains(out, "\nmain\n") {
		t.Errorf("__complete checkout:\n%s", out)
	}

	_, out, _ = run(t, root, "__complete", "checkout", "main", "")
	if strings.Contains(out, "feature") {
		t.Errorf("после первого аргумента ветки не предлагаются:\n%s", out)
	}

	_, out, _ = run(t, root, "__complete", "checkout", "--base", "")
	if strings.Contains(out, "feature") {
		t.Errorf("с --base ветки не предлагаются:\n%s", out)
	}

	_, out, _ = run(t, t.TempDir(), "__complete", "checkout", "")
	if strings.Contains(out, "feature") {
		t.Errorf("вне workspace дополнений нет:\n%s", out)
	}
}

func TestReferenceUpToDate(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteReference(&buf); err != nil {
		t.Fatal(err)
	}

	got := buf.String()
	for _, c := range []string{"sync", "bundle apply", "completion zsh", "gir up"} {
		if !strings.Contains(got, "## gir "+c) && !strings.Contains(got, c) {
			t.Errorf("в справочнике нет %q", c)
		}
	}

	if strings.Contains(got, "## gir help") {
		t.Error("help в справочник не входит")
	}

	want, err := os.ReadFile(filepath.Join("..", "..", "docs", "commands.md"))
	if err != nil {
		t.Fatalf("docs/commands.md: %v (создайте: make docs)", err)
	}

	if string(want) != got {
		t.Error("docs/commands.md устарел: выполните make docs")
	}
}

// copyTree копирует каталог src в dst.
func copyTree(t *testing.T, src, dst string) {
	t.Helper()

	err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}

		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)

		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}

		data, err := os.ReadFile(p) //nolint:gosec // тестовый путь
		if err != nil {
			return err
		}

		return os.WriteFile(target, data, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Пример workspace из examples/share должен работать с настоящими командами:
// манифест читается, локальный конфиг-образец разбирается, compose проходит предпроверки up.
func TestExampleWorkspace(t *testing.T) {
	gittest.Isolate(t)

	root := t.TempDir()
	copyTree(t, filepath.Join("..", "..", "examples", "share"), root)

	for _, r := range []string{"share-api", "share-app"} {
		dir := filepath.Join(root, "repos", r)
		gittest.Run(t, "", "init", "-q", dir)
		write(t, filepath.Join(dir, "Dockerfile"), "FROM scratch\nEXPOSE 80\n")
	}

	code, out, errOut := run(t, root, "status")
	if code != ExitOK {
		t.Fatalf("status: код %d: %s", code, errOut)
	}

	for _, r := range []string{"share-api", "share-wrapper", "share-app", "them", "components"} {
		if !strings.Contains(out, r) {
			t.Errorf("в status нет %q:\n%s", r, out)
		}
	}

	code, out, errOut = run(t, root, "up", "--dry-run")
	if code != ExitOK {
		t.Fatalf("up --dry-run: код %d: %s\n%s", code, errOut, out)
	}

	if !strings.Contains(out, "-p share") || !strings.Contains(out, ".env") {
		t.Errorf("up --dry-run:\n%s", out)
	}

	// образец локального конфига разбирается и меняет адреса
	m, err := manifest.Load(filepath.Join(root, "gir.yaml"))
	if err != nil {
		t.Fatal(err)
	}

	lc, err := workspace.LoadLocalConfig(filepath.Join(root, "local-config.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}

	home, err := m.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}

	work, err := m.Resolve(lc)
	if err != nil {
		t.Fatal(err)
	}

	addr := func(rs []manifest.ResolvedRepo, name string) string {
		for _, r := range rs {
			if r.Name == name {
				return r.Address
			}
		}

		return ""
	}

	if got := addr(home, "them"); got != "git@github.com:week-book/them.git" {
		t.Errorf("домашний адрес them: %q", got)
	}

	if got := addr(work, "them"); got != "git@gitea.example.com:portal/them.git" {
		t.Errorf("рабочий адрес them: %q", got)
	}

	if got := addr(work, "share-wrapper"); got != "git@gitea.example.com:module/share-wrapper.git" {
		t.Errorf("рабочий адрес share-wrapper: %q", got)
	}
}
