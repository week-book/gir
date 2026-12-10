package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/week-book/gir/internal/gittest"
	"github.com/week-book/gir/internal/lock"
)

func lockPath(root string) string { return filepath.Join(root, ".gir", "lock.yaml") }

func TestLockWritesBranchesAndSHA(t *testing.T) {
	root, _ := newWorkspace(t, []string{"main1", "detached", "dirty", "empty", "missing"}, "main1", "detached", "dirty", "empty")

	// empty: репозиторий без коммитов
	if err := os.RemoveAll(repoDir(root, "empty")); err != nil {
		t.Fatal(err)
	}

	gittest.Run(t, "", "init", "-q", "-b", "main", repoDir(root, "empty"))
	gittest.Run(t, repoDir(root, "detached"), "checkout", "-q", "--detach")
	gittest.WriteFile(t, repoDir(root, "dirty"), "README.md", "правка\n")

	code, out, errOut := run(t, root, "lock", "--dry-run")
	if code != ExitFailed {
		t.Fatalf("dry-run: код %d\n%s\n%s", code, out, errOut)
	}

	expectRow(t, rows(t, out), "main1", "ok план: записать main:")

	if _, err := os.Stat(lockPath(root)); err == nil {
		t.Fatal("dry-run создал lock-файл")
	}

	code, out, errOut = run(t, root, "lock")
	if code != ExitFailed {
		t.Fatalf("код %d\n%s\n%s", code, out, errOut)
	}

	m := rows(t, out)
	expectRow(t, m, "main1", "ok main: ")
	expectRow(t, m, "detached", "ok detached HEAD: ")
	expectRow(t, m, "dirty", "ok main: ")
	expectRow(t, m, "empty", "fail нет коммитов")
	expectRow(t, m, "missing", "skip не клонирован")

	if !strings.Contains(m["dirty"], "в lock не попадают") {
		t.Errorf("dirty: нет пояснения: %q", m["dirty"])
	}

	lk, err := lock.Load(lockPath(root))
	if err != nil {
		t.Fatal(err)
	}

	if e := lk.Repos["main1"]; e.Branch != "main" || e.SHA != sha(t, repoDir(root, "main1"), "HEAD") {
		t.Errorf("main1: %+v", e)
	}

	if e := lk.Repos["detached"]; e.Branch != "" || e.SHA != sha(t, repoDir(root, "detached"), "HEAD") {
		t.Errorf("detached: %+v", e)
	}

	for _, n := range []string{"empty", "missing"} {
		if _, ok := lk.Repos[n]; ok {
			t.Errorf("%s попал в lock", n)
		}
	}
}

func TestLockMergesAndRecovers(t *testing.T) {
	root, _ := newWorkspace(t, []string{"a", "b"}, "a", "b")

	if code, _, errOut := run(t, root, "lock"); code != ExitOK {
		t.Fatalf("код %d\n%s", code, errOut)
	}

	oldA := sha(t, repoDir(root, "a"), "HEAD")

	// выборочное обновление не трогает записи остальных
	gittest.Commit(t, repoDir(root, "a"), "n.txt", "n", "a: новое")
	newB := gittest.Commit(t, repoDir(root, "b"), "n.txt", "n", "b: новое")

	if code, _, errOut := run(t, root, "lock", "--repo", "b"); code != ExitOK {
		t.Fatalf("код %d\n%s", code, errOut)
	}

	lk, err := lock.Load(lockPath(root))
	if err != nil {
		t.Fatal(err)
	}

	if lk.Repos["a"].SHA != oldA || lk.Repos["b"].SHA != newB {
		t.Errorf("lock: %+v", lk.Repos)
	}

	// повреждённый lock заменяется с предупреждением
	write(t, lockPath(root), "мусор: [\n")

	code, _, errOut := run(t, root, "lock")
	if code != ExitOK || !strings.Contains(errOut, "будет заменён") {
		t.Fatalf("код %d\n%s", code, errOut)
	}

	if _, err = lock.Load(lockPath(root)); err != nil {
		t.Errorf("lock не восстановлен: %v", err)
	}

	// неизвестный репозиторий в --repo — код 2
	if code, _, _ = run(t, root, "lock", "--repo", "zzz"); code != ExitUsage {
		t.Errorf("--repo zzz: код %d", code)
	}
}

func TestSyncLocked(t *testing.T) {
	names := []string{"same", "behind", "ahead", "diverged", "detached", "dirty", "missing", "nolock", "nosha", "feature"}
	root, _ := newWorkspace(t, names, names[:9]...)

	// репозиторий behind: на момент lock два коммита
	gittest.Commit(t, repoDir(root, "behind"), "b.txt", "1", "behind: 1")
	behindLocked := gittest.Commit(t, repoDir(root, "behind"), "b.txt", "2", "behind: 2")
	baseBehind := sha(t, repoDir(root, "behind"), "HEAD~2")

	gittest.Commit(t, repoDir(root, "diverged"), "d1.txt", "1", "diverged: до lock")
	gittest.Run(t, repoDir(root, "detached"), "checkout", "-q", "--detach")

	if code, out, errOut := run(t, root, "lock", "--repo", "same,behind,ahead,diverged,detached,dirty,missing,nosha"); code != ExitOK {
		t.Fatalf("lock: код %d\n%s\n%s", code, out, errOut)
	}

	lk, err := lock.Load(lockPath(root))
	if err != nil {
		t.Fatal(err)
	}

	// после lock
	gittest.Run(t, repoDir(root, "behind"), "reset", "-q", "--hard", baseBehind) // позади lock; коммиты остаются в базе объектов

	aheadLocked := lk.Repos["ahead"].SHA
	gittest.Commit(t, repoDir(root, "ahead"), "a.txt", "a", "ahead: после lock")

	divLocked := lk.Repos["diverged"].SHA
	gittest.Run(t, repoDir(root, "diverged"), "reset", "-q", "--hard", "HEAD~1") // lock-коммит остаётся в базе объектов
	gittest.Commit(t, repoDir(root, "diverged"), "d.txt", "d", "diverged: после lock")

	gittest.Run(t, repoDir(root, "detached"), "checkout", "-q", "main")
	gittest.Commit(t, repoDir(root, "detached"), "x.txt", "x", "detached: после lock")

	gittest.WriteFile(t, repoDir(root, "dirty"), "README.md", "правка\n")

	if err = os.RemoveAll(repoDir(root, "missing")); err != nil {
		t.Fatal(err)
	}

	lk.Repos["nosha"] = lock.Entry{Branch: "main", SHA: strings.Repeat("a", 40)}

	if err = lock.Save(lockPath(root), lk); err != nil {
		t.Fatal(err)
	}

	// --dry-run ничего не меняет
	before := sha(t, repoDir(root, "behind"), "HEAD")

	code, out, errOut := run(t, root, "sync", "--locked", "--dry-run")
	if code != ExitOK {
		t.Fatalf("dry-run: код %d\n%s\n%s", code, out, errOut)
	}

	expectRow(t, rows(t, out), "behind", "ok план: привести к main")

	if sha(t, repoDir(root, "behind"), "HEAD") != before {
		t.Fatal("dry-run изменил репозиторий")
	}

	code, out, errOut = run(t, root, "sync", "--locked")
	if code != ExitFailed {
		t.Fatalf("код %d\n%s\n%s", code, out, errOut)
	}

	m := rows(t, out)
	expectRow(t, m, "same", "ok main: уже на ")
	expectRow(t, m, "behind", "ok main: +2 commits, на ")
	expectRow(t, m, "ahead", "ok main впереди lock или разошлась с ним")
	expectRow(t, m, "diverged", "ok main впереди lock или разошлась с ним")
	expectRow(t, m, "detached", "ok detached HEAD на ")
	expectRow(t, m, "dirty", "skip есть локальные изменения")
	expectRow(t, m, "missing", "ok клонирован; ")
	expectRow(t, m, "nolock", "skip нет в lock-файле")
	expectRow(t, m, "nosha", "fail коммита ")
	expectRow(t, m, "feature", "skip нет в lock-файле")

	if got := sha(t, repoDir(root, "behind"), "HEAD"); got != behindLocked {
		t.Errorf("behind: HEAD %s, ожидался %s", got, behindLocked)
	}

	// ветки назад не двигаются: ветка осталась впереди, HEAD отсоединён на lock
	for n, want := range map[string]string{"ahead": aheadLocked, "diverged": divLocked} {
		if got := sha(t, repoDir(root, n), "HEAD"); got != want {
			t.Errorf("%s: HEAD %s, ожидался %s", n, got, want)
		}

		if got := headBranch(t, repoDir(root, n)); got != "HEAD" {
			t.Errorf("%s: ожидался detached HEAD, а на %s", n, got)
		}

		if sha(t, repoDir(root, n), "main") == want {
			t.Errorf("%s: ветка main сдвинута назад", n)
		}
	}

	if got := readFile(t, filepath.Join(repoDir(root, "dirty"), "README.md")); got != "правка\n" {
		t.Errorf("dirty: правка потеряна: %q", got)
	}

	if _, err = os.Stat(filepath.Join(repoDir(root, "missing"), "README.md")); err != nil {
		t.Errorf("missing не клонирован: %v", err)
	}

	// повторный запуск идемпотентен
	code, out, _ = run(t, root, "sync", "--locked", "--repo", "same,behind")
	if code != ExitOK {
		t.Fatalf("повтор: код %d\n%s", code, out)
	}

	expectRow(t, rows(t, out), "behind", "ok main: уже на ")
}

func TestSyncLockedBranchCases(t *testing.T) {
	root, _ := newWorkspace(t, []string{"newbranch", "switch"}, "newbranch", "switch")

	// lock снят на ветке feat; в клоне newbranch такой ветки потом не будет
	gittest.Run(t, repoDir(root, "newbranch"), "switch", "-q", "-c", "feat")
	want := gittest.Commit(t, repoDir(root, "newbranch"), "f.txt", "f", "feat")

	gittest.Run(t, repoDir(root, "switch"), "switch", "-q", "-c", "feat")
	wantSwitch := gittest.Commit(t, repoDir(root, "switch"), "f.txt", "f", "feat")

	if code, out, errOut := run(t, root, "lock"); code != ExitOK {
		t.Fatalf("lock: %d\n%s\n%s", code, out, errOut)
	}

	// newbranch: ветку удаляем, остаёмся на main; switch: переключаемся на main
	gittest.Run(t, repoDir(root, "newbranch"), "switch", "-q", "main")
	gittest.Run(t, repoDir(root, "newbranch"), "branch", "-q", "-D", "feat")
	gittest.Run(t, repoDir(root, "switch"), "switch", "-q", "main")

	code, out, errOut := run(t, root, "sync", "--locked")
	if code != ExitOK {
		t.Fatalf("код %d\n%s\n%s", code, out, errOut)
	}

	m := rows(t, out)
	expectRow(t, m, "newbranch", "ok feat: ветка создана на ")
	expectRow(t, m, "switch", "ok feat: переключён, на ")

	for n, w := range map[string]string{"newbranch": want, "switch": wantSwitch} {
		if got := headBranch(t, repoDir(root, n)); got != "feat" {
			t.Errorf("%s: HEAD на %s", n, got)
		}

		if got := sha(t, repoDir(root, n), "HEAD"); got != w {
			t.Errorf("%s: HEAD %s, ожидался %s", n, got, w)
		}
	}
}

func TestSyncLockedErrors(t *testing.T) {
	root, _ := newWorkspace(t, []string{"a"}, "a")

	code, _, errOut := run(t, root, "sync", "--locked")
	if code != ExitUsage || !strings.Contains(errOut, "gir lock") {
		t.Errorf("нет lock: код %d\n%s", code, errOut)
	}

	write(t, lockPath(root), "version: 1\nrepos:\n  a:\n    sha: не-sha\n")

	if code, _, errOut = run(t, root, "sync", "--locked"); code != ExitUsage || !strings.Contains(errOut, "repos.a.sha") {
		t.Errorf("плохой lock: код %d\n%s", code, errOut)
	}

	// запись для репозитория, которого нет в манифесте, — предупреждение
	lk := lock.New(time.Now())
	lk.Repos["a"] = lock.Entry{Branch: "main", SHA: sha(t, repoDir(root, "a"), "HEAD")}
	lk.Repos["gone"] = lock.Entry{Branch: "main", SHA: sha(t, repoDir(root, "a"), "HEAD")}

	if err := lock.Save(lockPath(root), lk); err != nil {
		t.Fatal(err)
	}

	code, _, errOut = run(t, root, "sync", "--locked")
	if code != ExitOK || !strings.Contains(errOut, "нет в манифесте: gone") {
		t.Errorf("код %d\n%s", code, errOut)
	}
}
