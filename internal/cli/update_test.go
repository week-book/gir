package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/week-book/gir/internal/gittest"
)

// advance добавляет в remote коммит (через временный клон) и возвращает его SHA.
func advance(t *testing.T, remote, file, content string) string {
	t.Helper()

	c := gittest.Clone(t, remote)
	sha := gittest.Commit(t, c, file, content, "remote: "+file)
	gittest.Run(t, c, "push", "origin", "main")

	return sha
}

func repoDir(root, name string) string { return filepath.Join(root, "repos", name) }

// rows разбирает таблицу отчёта в map repo → "result details".
func rows(t *testing.T, out string) map[string]string {
	t.Helper()

	m := map[string]string{}

	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Fields(l)
		if len(f) < 2 || f[0] == "REPO" || strings.HasPrefix(l, "ok:") {
			continue
		}

		m[f[0]] = strings.Join(f[1:], " ")
	}

	return m
}

func expectRow(t *testing.T, m map[string]string, repo, prefix string) {
	t.Helper()

	if got, ok := m[repo]; !ok || !strings.HasPrefix(got, prefix) {
		t.Errorf("%s: %q, ожидалось начало %q", repo, got, prefix)
	}
}

func TestSyncScenarios(t *testing.T) {
	names := []string{"fresh", "behind", "uptodate", "dirty", "diverged", "noremote", "noaccess", "missing", "detached", "noup", "ahead"}
	root, remotes := newWorkspace(t, names, "behind", "uptodate", "dirty", "diverged", "noremote", "noaccess", "detached", "noup", "ahead")

	// behind: на remote 2 новых коммита
	advance(t, remotes["behind"], "a.txt", "1")
	want := advance(t, remotes["behind"], "b.txt", "2")

	// dirty: правка отслеживаемого файла и новый коммит на remote
	advance(t, remotes["dirty"], "d.txt", "1")
	gittest.WriteFile(t, repoDir(root, "dirty"), "README.md", "local edit\n")

	// diverged: коммиты и там, и там
	advance(t, remotes["diverged"], "r.txt", "remote")
	gittest.Commit(t, repoDir(root, "diverged"), "l.txt", "local", "local")

	// noremote: у клона нет origin
	gittest.Run(t, repoDir(root, "noremote"), "remote", "remove", "origin")

	// noaccess: origin указывает на несуществующий адрес
	gittest.Run(t, repoDir(root, "noaccess"), "remote", "set-url", "origin", filepath.Join(t.TempDir(), "nope.git"))

	gittest.Run(t, repoDir(root, "detached"), "checkout", "-q", "--detach")
	gittest.Run(t, repoDir(root, "noup"), "checkout", "-q", "-b", "local-only")

	// ahead: только локальные коммиты
	gittest.Commit(t, repoDir(root, "ahead"), "x.txt", "x", "x")

	code, out, errOut := run(t, root, "sync")
	if code != ExitFailed {
		t.Fatalf("код %d, ожидался %d\nstdout:\n%s\nstderr:\n%s", code, ExitFailed, out, errOut)
	}

	m := rows(t, out)

	expectRow(t, m, "fresh", "ok клонирован")
	expectRow(t, m, "behind", "ok main: +2 commits")
	expectRow(t, m, "uptodate", "ok main: актуален")
	expectRow(t, m, "dirty", "skip есть локальные изменения")
	expectRow(t, m, "diverged", "skip main: расхождение")
	expectRow(t, m, "noremote", "fail ")
	expectRow(t, m, "noaccess", "fail ")
	expectRow(t, m, "detached", "skip detached HEAD")
	expectRow(t, m, "noup", "skip local-only: у ветки нет upstream")
	expectRow(t, m, "ahead", "ok main: нет новых коммитов")
	expectRow(t, m, "missing", "ok клонирован")

	if !strings.Contains(out, "ok: 5, skip: 4, fail: 2") {
		t.Errorf("неверная сводка:\n%s", out)
	}

	// порядок как в манифесте
	if strings.Index(out, "fresh") > strings.Index(out, "behind") || strings.Index(out, "behind") > strings.Index(out, "uptodate") {
		t.Errorf("нарушен порядок репозиториев:\n%s", out)
	}

	// сбои одних репо не помешали другим
	if got := gittest.Run(t, repoDir(root, "behind"), "rev-parse", "HEAD"); got != want {
		t.Errorf("behind: HEAD %s, ожидался %s", got, want)
	}

	if _, err := os.Stat(filepath.Join(repoDir(root, "fresh"), "README.md")); err != nil {
		t.Errorf("fresh не клонирован: %v", err)
	}

	// ничего нельзя потерять: правка dirty и коммит diverged на месте
	if got := readFile(t, filepath.Join(repoDir(root, "dirty"), "README.md")); got != "local edit\n" {
		t.Errorf("локальная правка потеряна: %q", got)
	}

	if _, err := os.Stat(filepath.Join(repoDir(root, "diverged"), "l.txt")); err != nil {
		t.Errorf("локальный коммит diverged потерян: %v", err)
	}

	// fetch у dirty не выполнялся: skip не трогает сеть
	if gittest.Run(t, repoDir(root, "dirty"), "rev-parse", "origin/main") == gittest.Run(t, remotes["dirty"], "rev-parse", "main") {
		t.Error("для пропущенного dirty-репо не должно быть fetch")
	}
}

func TestSyncClonesBaseBranch(t *testing.T) {
	root, remotes := newWorkspace(t, []string{"a"})

	c := gittest.Clone(t, remotes["a"])
	gittest.Run(t, c, "checkout", "-q", "-b", "develop")
	gittest.Commit(t, c, "dev.txt", "d", "dev")
	gittest.Run(t, c, "push", "-q", "origin", "develop")

	m := readFile(t, filepath.Join(root, "gir.yaml"))
	write(t, filepath.Join(root, "gir.yaml"), strings.Replace(m, "    url:", "    branch: develop\n    url:", 1))

	if code, out, errOut := run(t, root, "sync"); code != ExitOK {
		t.Fatalf("код %d\n%s\n%s", code, out, errOut)
	}

	if got := gittest.Run(t, repoDir(root, "a"), "branch", "--show-current"); got != "develop" {
		t.Errorf("ветка %q, ожидалась develop", got)
	}
}

func TestSyncBaseBranchMissingOnRemote(t *testing.T) {
	root, _ := newWorkspace(t, []string{"a"})
	m := readFile(t, filepath.Join(root, "gir.yaml"))
	write(t, filepath.Join(root, "gir.yaml"), strings.Replace(m, "    url:", "    branch: nope\n    url:", 1))

	code, out, _ := run(t, root, "sync")
	if code != ExitFailed || !strings.Contains(out, "fail    git clone:") {
		t.Fatalf("код %d\n%s", code, out)
	}
}

func TestSyncNotARepoDir(t *testing.T) {
	root, _ := newWorkspace(t, []string{"a", "b"})
	write(t, filepath.Join(repoDir(root, "a"), "junk.txt"), "x")

	code, out, _ := run(t, root, "sync")
	m := rows(t, out)

	if code != ExitFailed {
		t.Errorf("код %d", code)
	}

	expectRow(t, m, "a", "fail каталог repos/a существует, но не является git-репозиторием")
	expectRow(t, m, "b", "ok клонирован")
}

func TestSyncEmptyDirIsCloned(t *testing.T) {
	root, _ := newWorkspace(t, []string{"a"})
	if err := os.MkdirAll(repoDir(root, "a"), 0o750); err != nil {
		t.Fatal(err)
	}

	if code, out, _ := run(t, root, "sync"); code != ExitOK || !strings.Contains(out, "клонирован") {
		t.Fatalf("код %d\n%s", code, out)
	}
}

func TestPullAndFetch(t *testing.T) {
	root, remotes := newWorkspace(t, []string{"a", "b", "c"}, "a", "b")
	advance(t, remotes["a"], "n.txt", "1")
	advance(t, remotes["b"], "n.txt", "1")

	code, out, _ := run(t, root, "fetch")
	if code != ExitOK {
		t.Fatalf("код %d\n%s", code, out)
	}

	m := rows(t, out)
	expectRow(t, m, "a", "ok fetch выполнен")
	expectRow(t, m, "c", "skip не клонирован")

	// fetch не меняет рабочее дерево и ветку
	if _, err := os.Stat(filepath.Join(repoDir(root, "a"), "n.txt")); err == nil {
		t.Error("fetch не должен менять рабочее дерево")
	}

	if gittest.Run(t, repoDir(root, "a"), "rev-list", "--count", "HEAD..origin/main") != "1" {
		t.Error("fetch не получил коммит")
	}

	// pull не клонирует
	code, out, _ = run(t, root, "pull")
	m = rows(t, out)

	if code != ExitOK {
		t.Fatalf("код %d\n%s", code, out)
	}

	expectRow(t, m, "a", "ok main: +1 commit")
	expectRow(t, m, "c", "skip не клонирован")

	if _, err := os.Stat(repoDir(root, "c")); err == nil {
		t.Error("pull не должен клонировать")
	}
}

func TestFilters(t *testing.T) {
	root, _ := newWorkspace(t, []string{"api", "app", "lib"})
	write(t, filepath.Join(root, "gir.yaml"), strings.NewReplacer(
		"  api:\n", "  api:\n    tags: [backend, service]\n",
		"  app:\n", "  app:\n    tags: [frontend, service]\n",
		"  lib:\n", "  lib:\n    tags: [frontend, lib]\n",
	).Replace(readFile(t, filepath.Join(root, "gir.yaml"))))

	tests := []struct {
		args []string
		want []string
		code int
	}{
		{[]string{"--repo", "api"}, []string{"api"}, ExitOK},
		{[]string{"--repo", "api,lib"}, []string{"api", "lib"}, ExitOK},
		{[]string{"--tag", "frontend"}, []string{"app", "lib"}, ExitOK},
		{[]string{"--tag", "backend,lib"}, []string{"api", "lib"}, ExitOK},
		{[]string{"--tag", "frontend", "--repo", "app,api"}, []string{"app"}, ExitOK}, // пересечение
		{[]string{"--tag", "nope"}, nil, ExitOK},
		{[]string{"--repo", "nope"}, nil, ExitUsage},
		{[]string{"--repo", "api,nope"}, nil, ExitUsage},
	}

	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			code, out, errOut := run(t, root, append([]string{"sync", "--dry-run"}, tt.args...)...)
			if code != tt.code {
				t.Fatalf("код %d, ожидался %d\n%s%s", code, tt.code, out, errOut)
			}

			if tt.code == ExitUsage {
				if out != "" || !strings.Contains(errOut, "nope") {
					t.Errorf("при ошибке аргументов stdout пуст, stderr называет имя: %q %q", out, errOut)
				}

				return
			}

			m := rows(t, out)
			if len(m) != len(tt.want) {
				t.Fatalf("получили %v, ожидалось %v", m, tt.want)
			}

			for _, n := range tt.want {
				if _, ok := m[n]; !ok {
					t.Errorf("нет %s в %v", n, m)
				}
			}
		})
	}
}

func TestSyncDryRunChangesNothing(t *testing.T) {
	root, remotes := newWorkspace(t, []string{"fresh", "behind", "dirty"}, "behind", "dirty")
	advance(t, remotes["behind"], "n.txt", "1")
	gittest.WriteFile(t, repoDir(root, "dirty"), "README.md", "x\n")

	before := gittest.Run(t, repoDir(root, "behind"), "rev-parse", "HEAD", "origin/main")

	code, out, _ := run(t, root, "sync", "--dry-run")
	m := rows(t, out)

	if code != ExitOK {
		t.Fatalf("код %d\n%s", code, out)
	}

	expectRow(t, m, "fresh", "ok план: клонировать в repos/fresh, ветка main")
	expectRow(t, m, "behind", "ok план: fetch --prune и fast-forward")
	expectRow(t, m, "dirty", "skip есть локальные изменения")

	if _, err := os.Stat(repoDir(root, "fresh")); err == nil {
		t.Error("dry-run склонировал репозиторий")
	}

	if after := gittest.Run(t, repoDir(root, "behind"), "rev-parse", "HEAD", "origin/main"); after != before {
		t.Error("dry-run изменил репозиторий (в том числе fetch)")
	}

	// fetch --dry-run
	if _, out, _ = run(t, root, "fetch", "--dry-run"); !strings.Contains(out, "план: fetch --prune") {
		t.Errorf("fetch --dry-run:\n%s", out)
	}
}

func TestSyncJSON(t *testing.T) {
	root, _ := newWorkspace(t, []string{"a", "b"}, "a")
	gittest.Run(t, repoDir(root, "a"), "remote", "remove", "origin")

	code, out, _ := run(t, root, "sync", "--json", "--jobs", "2")
	if code != ExitFailed {
		t.Fatalf("код %d", code)
	}

	var got struct {
		Results []struct{ Repo, Result, Details string }
		Summary struct{ OK, Skip, Fail int }
	}

	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("stdout не JSON: %v\n%s", err, out)
	}

	if len(got.Results) != 2 || got.Results[0].Repo != "a" || got.Results[0].Result != "fail" || got.Results[1].Result != "ok" {
		t.Errorf("results = %+v", got.Results)
	}

	if got.Summary.OK != 1 || got.Summary.Fail != 1 {
		t.Errorf("summary = %+v", got.Summary)
	}
}

func TestOriginMismatchWarns(t *testing.T) {
	root, _ := newWorkspace(t, []string{"a"}, "a")
	other := gittest.NewRemote(t)
	gittest.Run(t, repoDir(root, "a"), "remote", "set-url", "origin", other)

	code, out, errOut := run(t, root, "sync")
	if code != ExitOK {
		t.Fatalf("код %d\n%s", code, out)
	}

	if !strings.Contains(errOut, "origin") || !strings.Contains(errOut, "не совпадает") {
		t.Errorf("нет предупреждения в stderr: %q", errOut)
	}

	if strings.Contains(out, "не совпадает") {
		t.Error("предупреждение не должно попадать в stdout")
	}

	if got := gittest.Run(t, repoDir(root, "a"), "remote", "get-url", "origin"); got != other {
		t.Errorf("origin изменён: %s", got)
	}
}

func TestBadFlags(t *testing.T) {
	root, _ := newWorkspace(t, []string{"a"})

	for _, args := range [][]string{
		{"sync", "--jobs", "0"},
		{"sync", "--jobs", "-2"},
		{"pull", "--jobs", "x"},
		{"sync", "extra"},
	} {
		if code, out, _ := run(t, root, args...); code != ExitUsage || out != "" {
			t.Errorf("%v: код %d, stdout %q", args, code, out)
		}
	}

	if _, err := os.Stat(repoDir(root, "a")); err == nil {
		t.Error("при ошибке аргументов ничего не должно выполняться")
	}
}

func TestJobsFromLocalConfig(t *testing.T) {
	root, _ := newWorkspace(t, []string{"a", "b"})
	write(t, filepath.Join(root, ".gir", "config.yaml"), "jobs: 1\n")

	if code, out, errOut := run(t, root, "sync"); code != ExitOK {
		t.Fatalf("код %d\n%s%s", code, out, errOut)
	}
}

func TestStatusAndDoctorFilters(t *testing.T) {
	root, _ := newWorkspace(t, []string{"a", "b"}, "a", "b")

	_, out, _ := run(t, root, "status", "--repo", "b")
	if strings.Contains(out, "\na ") || !strings.Contains(out, "\nb ") {
		t.Errorf("status --repo b:\n%s", out)
	}

	_, out, _ = run(t, root, "doctor", "--repo", "a", "--jobs", "2")
	if strings.Contains(out, "\nb ") || !strings.Contains(out, "\na ") {
		t.Errorf("doctor --repo a:\n%s", out)
	}

	if code, _, _ := run(t, root, "doctor", "--repo", "zzz"); code != ExitUsage {
		t.Errorf("doctor с неизвестным репо: код %d", code)
	}

	if code, _, _ := run(t, root, "status", "--repo", "zzz"); code != ExitUsage {
		t.Errorf("status с неизвестным репо: код %d", code)
	}
}
