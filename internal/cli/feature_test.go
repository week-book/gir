package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/week-book/gir/internal/gittest"
)

func headBranch(t *testing.T, dir string) string {
	t.Helper()

	return gittest.Run(t, dir, "rev-parse", "--abbrev-ref", "HEAD")
}

// tagRepos дописывает репозиториям теги в манифесте workspace.
func tagRepos(t *testing.T, root string, tags map[string]string) {
	t.Helper()

	p := filepath.Join(root, "gir.yaml")
	m := readFile(t, p)

	for repo, tg := range tags {
		m = strings.Replace(m, "  "+repo+":\n", "  "+repo+":\n    tags: ["+tg+"]\n", 1)
	}

	write(t, p, m)
}

func TestBranchScenarios(t *testing.T) {
	names := []string{"ok", "dirty", "exists", "remoteonly", "missing", "other", "nobase"}
	root, remotes := newWorkspace(t, names, "ok", "dirty", "exists", "remoteonly", "other", "nobase")

	gittest.WriteFile(t, repoDir(root, "dirty"), "README.md", "local edit\n")
	gittest.Run(t, repoDir(root, "exists"), "branch", "feat")

	// ветка feat уже есть на remote, но не локально
	c := gittest.Clone(t, remotes["remoteonly"])
	gittest.Run(t, c, "push", "-q", "origin", "main:feat")
	gittest.Run(t, repoDir(root, "remoteonly"), "fetch", "-q")

	// other: стоим на другой ветке с лишним коммитом; новая ветка должна начаться от main
	gittest.Run(t, repoDir(root, "other"), "checkout", "-q", "-b", "wip")
	gittest.Commit(t, repoDir(root, "other"), "w.txt", "w", "wip")

	// nobase: базовой ветки нет нигде
	gittest.Run(t, repoDir(root, "nobase"), "checkout", "-q", "-b", "elsewhere")
	gittest.Run(t, repoDir(root, "nobase"), "branch", "-q", "-D", "main")
	gittest.Run(t, repoDir(root, "nobase"), "update-ref", "-d", "refs/remotes/origin/main")

	// без выбора репозиториев — ошибка конфигурации
	if code, _, errOut := run(t, root, "branch", "feat"); code != ExitUsage || !strings.Contains(errOut, "--all") {
		t.Fatalf("код %d, stderr: %s", code, errOut)
	}

	if code, _, _ := run(t, root, "branch", "feat", "--all", "--repo", "ok"); code != ExitUsage {
		t.Errorf("--all вместе с --repo: код %d", code)
	}

	if code, _, _ := run(t, root, "branch", "bad..name", "--all"); code != ExitUsage {
		t.Errorf("неверное имя ветки: код %d", code)
	}

	// --dry-run ничего не меняет
	code, out, _ := run(t, root, "branch", "feat", "--all", "--dry-run")
	if code != ExitFailed {
		t.Fatalf("dry-run: код %d\n%s", code, out)
	}

	expectRow(t, rows(t, out), "ok", "ok план: создать feat от main")

	if headBranch(t, repoDir(root, "ok")) != "main" {
		t.Fatal("dry-run изменил репозиторий")
	}

	code, out, errOut := run(t, root, "branch", "feat", "--all")
	if code != ExitFailed {
		t.Fatalf("код %d\n%s\n%s", code, out, errOut)
	}

	m := rows(t, out)
	expectRow(t, m, "ok", "ok создана feat от main")
	expectRow(t, m, "dirty", "skip есть локальные изменения")
	expectRow(t, m, "exists", "skip ветка feat уже существует")
	expectRow(t, m, "remoteonly", "skip ветка feat уже есть на origin")
	expectRow(t, m, "missing", "skip не клонирован")
	expectRow(t, m, "other", "ok создана feat от main")
	expectRow(t, m, "nobase", "fail базовой ветки main нет")

	if got := headBranch(t, repoDir(root, "ok")); got != "feat" {
		t.Errorf("ok: HEAD на %s", got)
	}

	if got := headBranch(t, repoDir(root, "dirty")); got != "main" {
		t.Errorf("dirty: HEAD на %s", got)
	}

	// от базовой, а не от текущей ветки
	if got, want := gittest.Run(t, repoDir(root, "other"), "rev-parse", "HEAD"), gittest.Run(t, repoDir(root, "other"), "rev-parse", "main"); got != want {
		t.Errorf("other: feat от %s, ожидалось от main (%s)", got, want)
	}

	// upstream не настраивается: иначе push ушёл бы не туда
	if _, err := os.Stat(repoDir(root, "ok")); err != nil {
		t.Fatal(err)
	}

	if out := gittest.Run(t, repoDir(root, "ok"), "for-each-ref", "--format=%(upstream)", "refs/heads/feat"); out != "" {
		t.Errorf("у новой ветки не должно быть upstream: %s", out)
	}
}

func TestBranchBaseFromRemoteOnly(t *testing.T) {
	root, remotes := newWorkspace(t, []string{"a"}, "a")
	manifest := readFile(t, filepath.Join(root, "gir.yaml"))
	write(t, filepath.Join(root, "gir.yaml"), strings.Replace(manifest, "    url:", "    branch: develop\n    url:", 1))

	c := gittest.Clone(t, remotes["a"])
	gittest.Run(t, c, "checkout", "-q", "-b", "develop")
	gittest.Commit(t, c, "d.txt", "d", "dev")
	gittest.Run(t, c, "push", "-q", "origin", "develop")
	gittest.Run(t, repoDir(root, "a"), "fetch", "-q")

	// локальной develop нет, есть origin/develop
	code, out, errOut := run(t, root, "branch", "feat", "--repo", "a")
	if code != ExitOK {
		t.Fatalf("код %d\n%s\n%s", code, out, errOut)
	}

	expectRow(t, rows(t, out), "a", "ok создана feat от origin/develop")

	if got, want := gittest.Run(t, repoDir(root, "a"), "rev-parse", "HEAD"), gittest.Run(t, remotes["a"], "rev-parse", "develop"); got != want {
		t.Errorf("HEAD %s, ожидался %s", got, want)
	}
}

func TestCheckoutScenarios(t *testing.T) {
	names := []string{"has", "dirty", "none", "remoteonly", "missing", "already"}
	root, remotes := newWorkspace(t, names, "has", "dirty", "none", "remoteonly", "already")

	for _, n := range []string{"has", "dirty", "already"} {
		gittest.Run(t, repoDir(root, n), "checkout", "-q", "-b", "feat")
	}

	gittest.Run(t, repoDir(root, "dirty"), "checkout", "-q", "main")
	gittest.Run(t, repoDir(root, "has"), "checkout", "-q", "main")
	gittest.WriteFile(t, repoDir(root, "dirty"), "README.md", "local edit\n")
	gittest.Run(t, repoDir(root, "dirty"), "branch", "-q", "other")

	gittest.Run(t, repoDir(root, "dirty"), "checkout", "-q", "feat")
	_ = remotes

	c := gittest.Clone(t, remotes["remoteonly"])
	gittest.Run(t, c, "push", "-q", "origin", "main:feat")
	gittest.Run(t, repoDir(root, "remoteonly"), "fetch", "-q")

	// dirty стоит на feat, переключаемся с него на main: изменения мешают
	code, out, errOut := run(t, root, "checkout", "feat", "--dry-run")
	if code != ExitOK {
		t.Fatalf("dry-run: код %d\n%s\n%s", code, out, errOut)
	}

	if headBranch(t, repoDir(root, "has")) != "main" {
		t.Fatal("dry-run изменил репозиторий")
	}

	code, out, errOut = run(t, root, "checkout", "feat")
	if code != ExitOK {
		t.Fatalf("код %d\n%s\n%s", code, out, errOut)
	}

	m := rows(t, out)
	expectRow(t, m, "has", "ok переключён на feat")
	expectRow(t, m, "dirty", "ok уже на feat")
	expectRow(t, m, "none", "skip ветки feat нет ни локально, ни на origin")
	expectRow(t, m, "remoteonly", "ok создана feat из origin/feat")
	expectRow(t, m, "missing", "skip не клонирован")
	expectRow(t, m, "already", "ok уже на feat")

	if got := gittest.Run(t, repoDir(root, "remoteonly"), "rev-parse", "--abbrev-ref", "feat@{u}"); got != "origin/feat" {
		t.Errorf("upstream: %s", got)
	}

	if strings.Contains(errOut, "ни в одном") {
		t.Errorf("лишнее предупреждение:\n%s", errOut)
	}

	// грязный репозиторий не переключается
	code, out, _ = run(t, root, "checkout", "--base")
	if code != ExitOK {
		t.Fatalf("--base: код %d\n%s", code, out)
	}

	m = rows(t, out)
	expectRow(t, m, "has", "ok переключён на main")
	expectRow(t, m, "dirty", "skip есть локальные изменения")
	expectRow(t, m, "none", "ok уже на main")
	expectRow(t, m, "remoteonly", "ok переключён на main")

	if got := headBranch(t, repoDir(root, "dirty")); got != "feat" {
		t.Errorf("dirty: HEAD на %s", got)
	}

	if got := readFile(t, filepath.Join(repoDir(root, "dirty"), "README.md")); got != "local edit\n" {
		t.Errorf("правка потеряна: %q", got)
	}

	// ветки нет нигде: skip и предупреждение, не успех
	code, out, errOut = run(t, root, "checkout", "typo")
	if code != ExitOK || !strings.Contains(errOut, "ветки typo нет ни в одном") {
		t.Errorf("код %d\nstderr: %s\nstdout: %s", code, errOut, out)
	}

	// аргументы
	if code, _, _ = run(t, root, "checkout"); code != ExitUsage {
		t.Errorf("без имени: код %d", code)
	}

	if code, _, _ = run(t, root, "checkout", "feat", "--base"); code != ExitUsage {
		t.Errorf("имя и --base: код %d", code)
	}
}

func TestCheckoutBaseUsesPerRepoBranch(t *testing.T) {
	root, remotes := newWorkspace(t, []string{"a", "b"}, "a", "b")
	manifest := readFile(t, filepath.Join(root, "gir.yaml"))
	write(t, filepath.Join(root, "gir.yaml"), strings.Replace(manifest, "  a:\n", "  a:\n    branch: develop\n", 1))

	c := gittest.Clone(t, remotes["a"])
	gittest.Run(t, c, "push", "-q", "origin", "main:develop")
	gittest.Run(t, repoDir(root, "a"), "fetch", "-q")

	code, out, errOut := run(t, root, "checkout", "--base")
	if code != ExitOK {
		t.Fatalf("код %d\n%s\n%s", code, out, errOut)
	}

	if headBranch(t, repoDir(root, "a")) != "develop" || headBranch(t, repoDir(root, "b")) != "main" {
		t.Errorf("a: %s, b: %s", headBranch(t, repoDir(root, "a")), headBranch(t, repoDir(root, "b")))
	}
}

func TestCommitScenarios(t *testing.T) {
	names := []string{"mod", "untr", "clean", "detached", "hook", "missing", "both"}
	root, _ := newWorkspace(t, names, "mod", "untr", "clean", "detached", "hook", "both")

	gittest.WriteFile(t, repoDir(root, "mod"), "README.md", "changed\n")
	gittest.WriteFile(t, repoDir(root, "untr"), "new.txt", "new\n")
	gittest.Run(t, repoDir(root, "detached"), "checkout", "-q", "--detach")
	gittest.WriteFile(t, repoDir(root, "detached"), "README.md", "changed\n")
	gittest.WriteFile(t, repoDir(root, "hook"), "README.md", "changed\n")
	gittest.WriteFile(t, repoDir(root, "both"), "README.md", "changed\n")
	gittest.WriteFile(t, repoDir(root, "both"), "new.txt", "new\n")

	hook := filepath.Join(repoDir(root, "hook"), ".git", "hooks", "pre-commit")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho отклонено хуком >&2\nexit 1\n"), 0o700); err != nil { //nolint:gosec // тестовый хук
		t.Fatal(err)
	}

	count := func(n string) string { return gittest.Run(t, repoDir(root, n), "rev-list", "--count", "HEAD") }

	// без сообщения и без подтверждения — код 2, ничего не меняется
	if code, _, _ := run(t, root, "commit", "--yes"); code != ExitUsage {
		t.Errorf("без -m: код %d", code)
	}

	if code, _, errOut := runIn(t, root, "", false, "commit", "-m", "x"); code != ExitUsage || !strings.Contains(errOut, "--yes") {
		t.Errorf("без TTY и --yes: код %d\n%s", code, errOut)
	}

	// отказ — код 0, список показан
	code, out, errOut := runIn(t, root, "n\n", true, "commit", "-m", "x")
	if code != ExitOK || out != "" || !strings.Contains(errOut, "README.md") || !strings.Contains(errOut, "new.txt (не будет добавлен без -A)") {
		t.Fatalf("отказ: код %d\nstdout: %q\nstderr:\n%s", code, out, errOut)
	}

	if count("mod") != "1" {
		t.Fatal("после отказа появился коммит")
	}

	code, out, _ = run(t, root, "commit", "-m", "x", "--dry-run")
	if code != ExitOK {
		t.Fatalf("dry-run: код %d\n%s", code, out)
	}

	expectRow(t, rows(t, out), "mod", "ok план: коммит, main: 1 файл")

	if count("mod") != "1" {
		t.Fatal("dry-run создал коммит")
	}

	code, out, errOut = runIn(t, root, "y\n", true, "commit", "-m", "общий коммит")
	if code != ExitFailed {
		t.Fatalf("код %d\n%s\n%s", code, out, errOut)
	}

	m := rows(t, out)
	expectRow(t, m, "mod", "ok main: ")
	expectRow(t, m, "untr", "skip main: нет изменений отслеживаемых файлов (неотслеживаемых: 1")
	expectRow(t, m, "clean", "skip main: нет изменений")
	expectRow(t, m, "detached", "skip detached HEAD")
	expectRow(t, m, "hook", "fail ")
	expectRow(t, m, "missing", "skip не клонирован")
	expectRow(t, m, "both", "ok main: ")

	if got := gittest.Run(t, repoDir(root, "mod"), "log", "-1", "--format=%s"); got != "общий коммит" {
		t.Errorf("сообщение: %q", got)
	}

	// хук одного репо не помешал остальным, его изменения целы
	if count("hook") != "1" || count("both") != "2" {
		t.Errorf("hook: %s, both: %s", count("hook"), count("both"))
	}

	// без -A неотслеживаемый файл не попал в коммит
	if got := gittest.Run(t, repoDir(root, "both"), "status", "--porcelain"); got != "?? new.txt" {
		t.Errorf("both: %q", got)
	}

	// с -A попадает
	code, out, errOut = run(t, root, "commit", "-m", "с новыми", "-A", "--yes", "--repo", "untr,both")
	if code != ExitOK {
		t.Fatalf("-A: код %d\n%s\n%s", code, out, errOut)
	}

	m = rows(t, out)
	expectRow(t, m, "untr", "ok main: ")
	expectRow(t, m, "both", "ok main: ")

	if got := gittest.Run(t, repoDir(root, "untr"), "status", "--porcelain"); got != "" {
		t.Errorf("untr после -A: %q", got)
	}
}

func TestExec(t *testing.T) {
	root, _ := newWorkspace(t, []string{"a", "b", "missing"}, "a", "b")

	code, out, errOut := run(t, root, "exec", "--", "sh", "-c", `echo "$GIR_REPO"; pwd; echo err >&2; test "$GIR_REPO" != b || exit 3`)
	if code != ExitFailed {
		t.Fatalf("код %d\n%s\n%s", code, out, errOut)
	}

	// pwd может вернуть путь с симлинками: сравниваем хвост
	for _, w := range []string{"== a ==\na\n", "/repos/a\nerr\n", "== b ==\nb\n"} {
		if !strings.Contains(out, w) {
			t.Errorf("нет %q в выводе:\n%s", w, out)
		}
	}

	m := rows(t, out)
	expectRow(t, m, "a", "ok выполнено")
	expectRow(t, m, "b", "fail код возврата 3")
	expectRow(t, m, "missing", "skip не клонирован")

	// корень workspace доступен команде
	_, out, _ = run(t, root, "exec", "--repo", "a", "--", "sh", "-c", `test -f "$GIR_ROOT/gir.yaml" && echo found`)
	if !strings.Contains(out, "found") {
		t.Errorf("GIR_ROOT:\n%s", out)
	}

	// команды нет в PATH — ошибка репо, а не паника
	code, out, _ = run(t, root, "exec", "--", "gir-no-such-command")
	if code != ExitFailed || !strings.Contains(out, "fail") {
		t.Errorf("код %d\n%s", code, out)
	}

	// --json: вывод в поле output, stdout — чистый JSON
	code, out, _ = run(t, root, "exec", "--repo", "a", "--json", "--", "echo", "hi")
	if code != ExitOK {
		t.Fatalf("json: код %d\n%s", code, out)
	}

	var rep struct {
		Results []struct{ Repo, Result, Output string }
	}

	if err := json.Unmarshal([]byte(out), &rep); err != nil || len(rep.Results) != 1 || rep.Results[0].Output != "hi\n" {
		t.Errorf("json: %v\n%s", err, out)
	}

	// dry-run не запускает команду
	_, out, _ = run(t, root, "exec", "--dry-run", "--", "sh", "-c", "touch ran")
	expectRow(t, rows(t, out), "a", "ok план: sh -c touch ran")

	if _, err := os.Stat(filepath.Join(repoDir(root, "a"), "ran")); err == nil {
		t.Error("dry-run запустил команду")
	}

	// команда обязана идти после --
	for _, args := range [][]string{{"exec"}, {"exec", "ls"}, {"exec", "--repo", "a", "ls"}} {
		if code, _, _ = run(t, root, args...); code != ExitUsage {
			t.Errorf("%v: код %d", args, code)
		}
	}
}

// Сквозной сценарий: ветка → правки в двух репо → общий commit → общий push.
func TestFeatureFlow(t *testing.T) {
	root, remotes := newWorkspace(t, []string{"api", "app", "lib"}, "api", "app", "lib")
	tagRepos(t, root, map[string]string{"api": "backend", "app": "frontend", "lib": "lib"})

	// 1. ветка только в api и app (по --repo)
	code, out, errOut := run(t, root, "branch", "feature-x", "--repo", "api,app")
	if code != ExitOK {
		t.Fatalf("branch: код %d\n%s\n%s", code, out, errOut)
	}

	if headBranch(t, repoDir(root, "api")) != "feature-x" || headBranch(t, repoDir(root, "lib")) != "main" {
		t.Fatal("ветка создана не там")
	}

	// 2. правки в двух репо (в lib не трогаем)
	gittest.WriteFile(t, repoDir(root, "api"), "api.txt", "api\n")
	gittest.WriteFile(t, repoDir(root, "api"), "README.md", "api change\n")
	gittest.WriteFile(t, repoDir(root, "app"), "app.txt", "app\n")

	// 3. общий commit: api — изменение README, app — только новый файл (-A)
	code, out, errOut = run(t, root, "commit", "-m", "feature x", "-A", "--yes")
	if code != ExitOK {
		t.Fatalf("commit: код %d\n%s\n%s", code, out, errOut)
	}

	m := rows(t, out)
	expectRow(t, m, "api", "ok feature-x: ")
	expectRow(t, m, "app", "ok feature-x: ")
	expectRow(t, m, "lib", "skip main: нет изменений")

	// 4. общий push: без -u новые ветки пропускаются
	code, out, _ = run(t, root, "push", "--yes")
	if code != ExitOK {
		t.Fatalf("push без -u: код %d\n%s", code, out)
	}

	expectRow(t, rows(t, out), "api", "skip feature-x: у ветки нет upstream")

	code, out, errOut = run(t, root, "push", "-u", "--yes")
	if code != ExitOK {
		t.Fatalf("push -u: код %d\n%s\n%s", code, out, errOut)
	}

	m = rows(t, out)
	expectRow(t, m, "api", "ok feature-x → origin/feature-x")
	expectRow(t, m, "app", "ok feature-x → origin/feature-x")
	expectRow(t, m, "lib", "skip main: нечего отправлять")

	for _, n := range []string{"api", "app"} {
		local := gittest.Run(t, repoDir(root, n), "rev-parse", "HEAD")
		if got := gittest.Run(t, remotes[n], "rev-parse", "feature-x"); got != local {
			t.Errorf("%s: на remote %s, локально %s", n, got, local)
		}

		if got := gittest.Run(t, remotes[n], "rev-parse", "main"); got == local {
			t.Errorf("%s: main на remote сдвинулся", n)
		}
	}

	if out := gittest.Run(t, remotes["lib"], "branch", "--list"); strings.Contains(out, "feature-x") {
		t.Error("lib не должен получить ветку")
	}

	// 5. вернуться на базовые ветки, затем снова на фичу
	if code, out, _ = run(t, root, "checkout", "--base"); code != ExitOK {
		t.Fatalf("checkout --base: код %d\n%s", code, out)
	}

	if headBranch(t, repoDir(root, "api")) != "main" {
		t.Error("api не на main")
	}

	code, out, _ = run(t, root, "checkout", "feature-x", "--tag", "backend,frontend")
	if code != ExitOK {
		t.Fatalf("checkout: код %d\n%s", code, out)
	}

	if headBranch(t, repoDir(root, "app")) != "feature-x" || headBranch(t, repoDir(root, "lib")) != "main" {
		t.Error("checkout по тегам затронул не те репо")
	}

	// 6. exec видит ветку
	_, out, _ = run(t, root, "exec", "--tag", "backend", "--", "git", "rev-parse", "--abbrev-ref", "HEAD")
	if !strings.Contains(out, "== api ==\nfeature-x\n") || strings.Contains(out, "== lib ==") {
		t.Errorf("exec:\n%s", out)
	}
}
