package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/week-book/gir/internal/gittest"
)

// run запускает gir в каталоге dir.
func run(t *testing.T, dir string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	t.Chdir(dir)

	var o, e bytes.Buffer

	code = Run("test", args, &o, &e)

	return code, o.String(), e.String()
}

func write(t *testing.T, path, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// newWorkspace создаёт workspace: у каждого репо свой локальный bare-remote;
// клонируются те, чьи имена перечислены в cloned. Возвращает корень и remote'ы.
func newWorkspace(t *testing.T, names []string, cloned ...string) (root string, remotes map[string]string) {
	t.Helper()
	gittest.Isolate(t)

	root = t.TempDir()
	remotes = map[string]string{}

	var m strings.Builder

	m.WriteString("version: 1\nname: ws\nrepos:\n")

	for _, n := range names {
		remotes[n] = gittest.NewRemote(t)
		m.WriteString("  " + n + ":\n    url: " + remotes[n] + "\n")
	}

	write(t, filepath.Join(root, "gir.yaml"), m.String())

	for _, n := range cloned {
		gittest.Run(t, "", "clone", remotes[n], filepath.Join(root, "repos", n))
	}

	return root, remotes
}

func TestStatus(t *testing.T) {
	root, _ := newWorkspace(t, []string{"clean", "dirty", "ahead", "gone", "plain", "detached"}, "clean", "dirty", "ahead", "detached")

	gittest.WriteFile(t, filepath.Join(root, "repos", "dirty"), "README.md", "changed\n")
	gittest.WriteFile(t, filepath.Join(root, "repos", "dirty"), "new.txt", "x\n")
	gittest.Commit(t, filepath.Join(root, "repos", "ahead"), "a.txt", "a", "a")
	gittest.Run(t, filepath.Join(root, "repos", "detached"), "checkout", "--detach")
	gittest.Run(t, filepath.Join(root, "repos", "detached"), "checkout", "-q", "--detach")

	if err := os.MkdirAll(filepath.Join(root, "repos", "plain"), 0o750); err != nil {
		t.Fatal(err)
	}

	// из подкаталога корень находится подъёмом
	sub := filepath.Join(root, "repos", "clean")

	code, out, errOut := run(t, sub, "status")
	if code != ExitOK {
		t.Fatalf("код %d, stderr: %s", code, errOut)
	}

	sha := gittest.Run(t, filepath.Join(root, "repos", "detached"), "rev-parse", "--short=7", "HEAD")

	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 7 {
		t.Fatalf("ожидалось 7 строк, получено:\n%s", out)
	}

	want := []struct{ repo, rest string }{
		{"REPO", "BRANCH  SYNC  CHANGES"},
		{"clean", "main  =  чисто"},
		{"dirty", "main  =  изменено: 1, новых: 1"},
		{"ahead", "main  +1/-0  чисто"},
		{"gone", "-  -  не клонирован"},
		{"plain", "-  -  каталог не является git-репозиторием"},
		{"detached", sha + "  -  чисто"},
	}

	for i, w := range want {
		got := strings.Join(strings.Fields(lines[i]), " ")

		exp := w.repo + " " + strings.Join(strings.Fields(w.rest), " ")
		if got != exp {
			t.Errorf("строка %d: %q, ожидалось %q", i, got, exp)
		}
	}
}

func TestStatusOnlyUntrackedAndModified(t *testing.T) {
	root, _ := newWorkspace(t, []string{"a", "b"}, "a", "b")
	gittest.WriteFile(t, filepath.Join(root, "repos", "a"), "README.md", "x\n")
	gittest.WriteFile(t, filepath.Join(root, "repos", "b"), "n.txt", "x\n")

	_, out, _ := run(t, root, "status")
	if !strings.Contains(out, "изменено: 1") || !strings.Contains(out, "новых: 1") {
		t.Errorf("вывод:\n%s", out)
	}
}

func TestStatusNoUpstream(t *testing.T) {
	root, _ := newWorkspace(t, []string{"a"}, "a")
	gittest.Run(t, filepath.Join(root, "repos", "a"), "checkout", "-b", "local")

	code, out, _ := run(t, root, "status")
	if code != ExitOK || !strings.Contains(strings.Join(strings.Fields(out), " "), "a local - чисто") {
		t.Errorf("ветка без upstream: %d\n%s", code, out)
	}
}

func TestStatusBrokenRepo(t *testing.T) {
	root, _ := newWorkspace(t, []string{"a", "b"}, "a", "b")

	// HEAD указывает на ветку без коммита, объекты удалены: git status падает
	write(t, filepath.Join(root, "repos", "b", ".git", "index"), "garbage")

	code, out, errOut := run(t, root, "status")
	if code != ExitFailed || !strings.Contains(out, "ошибка:") || !strings.Contains(errOut, "не удалось") {
		t.Errorf("битый репо: %d\n%s\n%s", code, out, errOut)
	}

	if !strings.Contains(out, "a  ") {
		t.Errorf("исправный репо пропал из вывода:\n%s", out)
	}
}

func TestStatusConfigErrors(t *testing.T) {
	dir := t.TempDir()

	code, _, errOut := run(t, dir, "status")
	if code != ExitUsage || !strings.Contains(errOut, "gir.yaml") {
		t.Errorf("без workspace: %d %q", code, errOut)
	}

	write(t, filepath.Join(dir, "gir.yaml"), "version: 9\n")

	code, _, errOut = run(t, dir, "status")
	if code != ExitUsage || !strings.Contains(errOut, "gir.yaml:1: version") {
		t.Errorf("плохой манифест: %d %q", code, errOut)
	}

	write(t, filepath.Join(dir, "gir.yaml"), "version: 1\nname: a\nrepos:\n  x:\n")
	write(t, filepath.Join(dir, ".gir", "config.yaml"), "oops: 1\n")

	code, _, errOut = run(t, dir, "status")
	if code != ExitUsage || !strings.Contains(errOut, "config.yaml") {
		t.Errorf("плохой локальный конфиг: %d %q", code, errOut)
	}

	if code, _, _ = run(t, dir, "status", "--timeout", "0s"); code != ExitUsage {
		t.Errorf("--timeout 0: код %d", code)
	}
}

func TestStatusWithoutAddressesWorks(t *testing.T) {
	// status не требует адресов: сеть не нужна
	dir := t.TempDir()
	write(t, filepath.Join(dir, "gir.yaml"), "version: 1\nname: a\nrepos:\n  x:\n")

	code, out, _ := run(t, dir, "status")
	if code != ExitOK || !strings.Contains(out, "не клонирован") {
		t.Errorf("%d %q", code, out)
	}
}

func TestInit(t *testing.T) {
	gittest.Isolate(t)

	dir := filepath.Join(t.TempDir(), "My System")
	if err := os.MkdirAll(filepath.Join(dir, "repos", "svc-b", ".git"), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Join(dir, "repos", "svc-a", ".git"), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Join(dir, "repos", "not-git"), 0o750); err != nil {
		t.Fatal(err)
	}

	write(t, filepath.Join(dir, ".gitignore"), "bin/\n/.gir")

	code, _, errOut := run(t, dir, "init", "--url", "git@h:{repo}.git")
	if code != ExitOK {
		t.Fatalf("код %d: %s", code, errOut)
	}

	data := readFile(t, filepath.Join(dir, "gir.yaml"))

	for _, want := range []string{"name: my-system", `url: "git@h:{repo}.git"`, "  svc-a:\n  svc-b:\n"} {
		if !strings.Contains(data, want) {
			t.Errorf("в gir.yaml нет %q:\n%s", want, data)
		}
	}

	if strings.Contains(data, "not-git") {
		t.Error("каталог без .git попал в манифест")
	}

	gi := readFile(t, filepath.Join(dir, ".gitignore"))
	if gi != "bin/\n/.gir\nrepos/\n.env\n" {
		t.Errorf(".gitignore:\n%q", gi)
	}

	// созданный манифест рабочий
	if code, out, errOut := run(t, dir, "status"); code != ExitOK || !strings.Contains(out, "svc-a") {
		t.Errorf("status после init: %d %q %q", code, out, errOut)
	}

	// повторный init не перезаписывает и не трогает .gitignore
	code, _, errOut = run(t, dir, "init")
	if code != ExitUsage || !strings.Contains(errOut, "уже существует") {
		t.Errorf("повторный init: %d %q", code, errOut)
	}
}

func TestInitFlags(t *testing.T) {
	dir := t.TempDir()

	code, out, _ := run(t, dir, "init", "--dry-run", "--name", "demo", "--repo", "a,b")
	if code != ExitOK || !strings.Contains(out, "name: demo") || !strings.Contains(out, "# url:") {
		t.Fatalf("dry-run: %d %q", code, out)
	}

	if _, err := os.Stat(filepath.Join(dir, "gir.yaml")); err == nil {
		t.Error("--dry-run создал файл")
	}

	for _, args := range [][]string{
		{"init", "--name", "Bad Name", "--repo", "a"},
		{"init", "--repo", "a:b"},
		{"init", "--repo", "-x"},
		{"init", "--url", "no-placeholder", "--repo", "a"},
		{"init", "--url", "{x}/{repo}", "--repo", "a"},
		{"init", "--repo", "a,a"},
	} {
		if code, _, errOut := run(t, dir, args...); code != ExitUsage {
			t.Errorf("%v: код %d, stderr %q", args, code, errOut)
		}
	}

	if code, _, _ = run(t, dir, "init", "init-extra-arg"); code != ExitUsage {
		t.Errorf("лишний аргумент: код %d", code)
	}
}

func TestInitWithoutRepos(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "___")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}

	code, _, errOut := run(t, dir, "init")
	if code != ExitOK || !strings.Contains(errOut, "репозитории не найдены") || !strings.Contains(errOut, "адрес не задан") {
		t.Fatalf("%d %q", code, errOut)
	}

	data := readFile(t, filepath.Join(dir, "gir.yaml"))
	if !strings.Contains(data, "name: workspace") || !strings.Contains(data, "# my-service:") {
		t.Errorf("gir.yaml:\n%s", data)
	}
}

func TestDoctor(t *testing.T) {
	root, remotes := newWorkspace(t, []string{"ok", "moved", "missing"}, "ok", "moved")

	gittest.Run(t, filepath.Join(root, "repos", "moved"), "remote", "set-url", "origin", "/somewhere/else.git")

	if err := os.RemoveAll(remotes["missing"]); err != nil {
		t.Fatal(err)
	}

	fake := filepath.Join(t.TempDir(), "docker")
	write(t, fake, "#!/bin/sh\necho v5.0.2\n")

	if err := os.Chmod(fake, 0o700); err != nil { //nolint:gosec // тестовый скрипт
		t.Fatal(err)
	}

	old := dockerBin
	dockerBin = fake

	t.Cleanup(func() { dockerBin = old })

	code, out, _ := run(t, root, "doctor")
	if code != ExitFailed {
		t.Errorf("код %d, ожидался %d", code, ExitFailed)
	}

	for _, want := range []string{"git  ok", "docker compose  ok  5.0.2", "ok  ok  доступен", "moved  warn", "origin (/somewhere/else.git) не совпадает", "missing  fail", "ls-remote:", "docker daemon  ok", "compose  warn  compose-файл не найден: docker-compose.yml: файла нет", "ok: 4, warn: 2, fail: 1"} {
		if !strings.Contains(strings.Join(strings.Fields(strings.ReplaceAll(out, "\t", " ")), " "), strings.Join(strings.Fields(want), " ")) {
			t.Errorf("в выводе нет %q:\n%s", want, out)
		}
	}
}

func TestDoctorNoWorkspaceAndNoDocker(t *testing.T) {
	gittest.Isolate(t)

	old := dockerBin
	dockerBin = "definitely-not-docker"

	t.Cleanup(func() { dockerBin = old })

	code, out, _ := run(t, t.TempDir(), "doctor")
	if code != ExitOK {
		t.Errorf("код %d", code)
	}

	if !strings.Contains(out, "docker не найден") || !strings.Contains(out, "gir.yaml не найден") {
		t.Errorf("вывод:\n%s", out)
	}
}

func TestDoctorDockerVariants(t *testing.T) {
	gittest.Isolate(t)

	old := dockerBin

	t.Cleanup(func() { dockerBin = old })

	for script, want := range map[string]string{
		"#!/bin/sh\necho 1.29.2\n": "нужен compose v2",
		"#!/bin/sh\nexit 1\n":      "docker compose недоступен",
	} {
		fake := filepath.Join(t.TempDir(), "docker")
		write(t, fake, script)

		if err := os.Chmod(fake, 0o700); err != nil { //nolint:gosec // тестовый скрипт
			t.Fatal(err)
		}

		dockerBin = fake

		if code, out, _ := run(t, t.TempDir(), "doctor"); code != ExitOK || !strings.Contains(out, want) {
			t.Errorf("%q: код %d, вывод:\n%s", want, code, out)
		}
	}
}

func TestDoctorOldGit(t *testing.T) {
	fake := filepath.Join(t.TempDir(), "git")
	write(t, fake, "#!/bin/sh\necho git version 2.20.1\n")

	if err := os.Chmod(fake, 0o700); err != nil { //nolint:gosec // тестовый скрипт
		t.Fatal(err)
	}

	c := checkGit(t.Context(), gitClientWith(fake))
	if c.result != resFail || !strings.Contains(c.details, "старше") {
		t.Errorf("%+v", c)
	}

	if c = checkGit(t.Context(), gitClientWith("/nonexistent/git")); c.result != resFail {
		t.Errorf("%+v", c)
	}
}

func TestDefaultName(t *testing.T) {
	for in, want := range map[string]string{
		"/x/My System": "my-system",
		"/x/share":     "share",
		"/x/__":        "workspace",
		"/x/A.b_c":     "a-b_c",
	} {
		if got := defaultName(in); got != want {
			t.Errorf("defaultName(%q) = %q, ожидалось %q", in, got, want)
		}
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()

	data, err := os.ReadFile(path) //nolint:gosec // тестовые пути
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}
