package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/week-book/gir/internal/gittest"
)

// runIn запускает gir с заданным вводом; tty — считать ли ввод терминалом.
func runIn(t *testing.T, dir, stdin string, tty bool, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	t.Chdir(dir)

	old := isTerminal
	isTerminal = func(io.Reader) bool { return tty }

	t.Cleanup(func() { isTerminal = old })

	var o, e bytes.Buffer

	code = RunIn("test", args, strings.NewReader(stdin), &o, &e)

	return code, o.String(), e.String()
}

func remoteSHA(t *testing.T, remote, ref string) string {
	t.Helper()

	return gittest.Run(t, remote, "rev-parse", ref)
}

func TestPushScenarios(t *testing.T) {
	names := []string{"ahead", "clean", "rejected", "newbranch", "detached", "missing", "noremote"}
	root, remotes := newWorkspace(t, names, "ahead", "clean", "rejected", "newbranch", "detached", "noremote")

	gittest.Commit(t, repoDir(root, "ahead"), "a.txt", "1", "one")
	head := gittest.Commit(t, repoDir(root, "ahead"), "b.txt", "2", "two")

	// на remote уже есть чужой коммит: push будет отклонён (не fast-forward)
	advance(t, remotes["rejected"], "r.txt", "remote")
	gittest.Commit(t, repoDir(root, "rejected"), "l.txt", "local", "local")
	rejectedBefore := remoteSHA(t, remotes["rejected"], "main")

	gittest.Run(t, repoDir(root, "newbranch"), "checkout", "-q", "-b", "feature")
	gittest.Commit(t, repoDir(root, "newbranch"), "f.txt", "f", "feature")

	gittest.Run(t, repoDir(root, "detached"), "checkout", "-q", "--detach")

	gittest.Commit(t, repoDir(root, "noremote"), "n.txt", "n", "n")
	gittest.Run(t, repoDir(root, "noremote"), "remote", "remove", "origin")

	code, out, errOut := runIn(t, root, "", false, "push", "--yes")
	if code != ExitFailed {
		t.Fatalf("код %d\n%s\n%s", code, out, errOut)
	}

	m := rows(t, out)
	expectRow(t, m, "ahead", "ok main → origin/main: отправлено (2 commits)")
	expectRow(t, m, "clean", "skip main: нечего отправлять")
	expectRow(t, m, "rejected", "fail git push:")
	expectRow(t, m, "newbranch", "skip feature: у ветки нет upstream (для отправки нужен -u)")
	expectRow(t, m, "detached", "skip detached HEAD")
	expectRow(t, m, "missing", "skip не клонирован")
	expectRow(t, m, "noremote", "fail ")

	if got := remoteSHA(t, remotes["ahead"], "main"); got != head {
		t.Errorf("ahead: на remote %s, ожидался %s", got, head)
	}

	if got := remoteSHA(t, remotes["rejected"], "main"); got != rejectedBefore {
		t.Error("отклонённый push не должен менять remote (и никакого force)")
	}

	if !strings.Contains(errOut, "PLAN") || !strings.Contains(errOut, "ahead") {
		t.Errorf("план должен быть в stderr:\n%s", errOut)
	}

	if strings.Contains(out, "PLAN") {
		t.Error("план не должен попадать в stdout")
	}
}

func TestPushSetUpstream(t *testing.T) {
	root, remotes := newWorkspace(t, []string{"a", "b"}, "a", "b")

	for _, n := range []string{"a", "b"} {
		gittest.Run(t, repoDir(root, n), "checkout", "-q", "-b", "feature")
		gittest.Commit(t, repoDir(root, n), "f.txt", "f", "feature")
	}

	// ветка без коммитов тоже уходит с -u, если её нет на remote
	gittest.Run(t, repoDir(root, "b"), "reset", "-q", "--hard", "main")

	code, out, errOut := runIn(t, root, "", false, "push", "-u", "--yes")
	if code != ExitOK {
		t.Fatalf("код %d\n%s\n%s", code, out, errOut)
	}

	m := rows(t, out)
	expectRow(t, m, "a", "ok feature → origin/feature: отправлено (1 commit, новый upstream)")
	expectRow(t, m, "b", "ok feature → origin/feature: отправлено (0 commits, новый upstream)")

	if remoteSHA(t, remotes["a"], "feature") != gittest.Run(t, repoDir(root, "a"), "rev-parse", "HEAD") {
		t.Error("ветка не отправлена")
	}

	if got := gittest.Run(t, repoDir(root, "a"), "rev-parse", "--abbrev-ref", "@{u}"); got != "origin/feature" {
		t.Errorf("upstream = %q", got)
	}

	// повторный push ничего не отправляет
	if _, out, _ = runIn(t, root, "", false, "push", "-u", "--yes"); !strings.Contains(out, "нечего отправлять") {
		t.Errorf("повторный push:\n%s", out)
	}
}

func TestPushConfirmation(t *testing.T) {
	root, remotes := newWorkspace(t, []string{"a"}, "a")
	before := remoteSHA(t, remotes["a"], "main")
	head := gittest.Commit(t, repoDir(root, "a"), "x.txt", "x", "x")

	// без терминала и без --yes — код 2, ничего не отправлено
	code, out, errOut := runIn(t, root, "y\n", false, "push")
	if code != ExitUsage || out != "" || !strings.Contains(errOut, "--yes") {
		t.Fatalf("без tty: код %d\n%s\n%s", code, out, errOut)
	}

	if remoteSHA(t, remotes["a"], "main") != before {
		t.Fatal("без подтверждения push не должен выполняться")
	}

	// отказ — код 0, ничего не отправлено
	for _, answer := range []string{"n\n", "\n", ""} {
		code, out, errOut = runIn(t, root, answer, true, "push")
		if code != ExitOK || out != "" || !strings.Contains(errOut, "Отменено") {
			t.Fatalf("отказ %q: код %d\n%s\n%s", answer, code, out, errOut)
		}
	}

	if remoteSHA(t, remotes["a"], "main") != before {
		t.Fatal("после отказа push не должен выполняться")
	}

	// согласие
	code, out, errOut = runIn(t, root, "y\n", true, "push")
	if code != ExitOK || !strings.Contains(out, "ok      main → origin/main") {
		t.Fatalf("согласие: код %d\n%s\n%s", code, out, errOut)
	}

	if !strings.Contains(errOut, "[y/N]") || remoteSHA(t, remotes["a"], "main") != head {
		t.Errorf("push не выполнен или не было вопроса:\n%s", errOut)
	}
}

func TestPushNothingToDoNeedsNoConfirmation(t *testing.T) {
	root, _ := newWorkspace(t, []string{"a"}, "a")

	code, out, _ := runIn(t, root, "", false, "push")
	if code != ExitOK || !strings.Contains(out, "нечего отправлять") {
		t.Fatalf("код %d\n%s", code, out)
	}
}

func TestPushDryRun(t *testing.T) {
	root, remotes := newWorkspace(t, []string{"a", "b"}, "a", "b")
	before := remoteSHA(t, remotes["a"], "main")
	gittest.Commit(t, repoDir(root, "a"), "x.txt", "x", "x")

	// dry-run не спрашивает подтверждение даже без tty и ничего не отправляет
	code, out, errOut := runIn(t, root, "", false, "push", "--dry-run")
	if code != ExitOK {
		t.Fatalf("код %d\n%s\n%s", code, out, errOut)
	}

	m := rows(t, out)
	expectRow(t, m, "a", "ok план: main → origin/main (1 commit)")
	expectRow(t, m, "b", "skip main: нечего отправлять")

	if remoteSHA(t, remotes["a"], "main") != before {
		t.Error("dry-run отправил коммиты")
	}
}

func TestPushFiltersAndJSON(t *testing.T) {
	root, remotes := newWorkspace(t, []string{"a", "b"}, "a", "b")
	gittest.Commit(t, repoDir(root, "a"), "x.txt", "x", "x")
	gittest.Commit(t, repoDir(root, "b"), "y.txt", "y", "y")
	bBefore := remoteSHA(t, remotes["b"], "main")

	code, out, errOut := runIn(t, root, "", false, "push", "--repo", "a", "--yes", "--json")
	if code != ExitOK {
		t.Fatalf("код %d\n%s\n%s", code, out, errOut)
	}

	var got struct {
		Results []struct{ Repo, Result string }
		Summary struct{ OK, Skip, Fail int }
	}

	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("stdout не JSON: %v\n%s", err, out)
	}

	if len(got.Results) != 1 || got.Results[0].Repo != "a" || got.Summary.OK != 1 {
		t.Errorf("%+v", got)
	}

	if remoteSHA(t, remotes["b"], "main") != bBefore {
		t.Error("b не входит в фильтр, но был отправлен")
	}

	if code, _, _ = runIn(t, root, "", false, "push", "--repo", "zzz", "--yes"); code != ExitUsage {
		t.Errorf("неизвестный репо: код %d", code)
	}
}

func TestIsTerminal(t *testing.T) {
	if isTerminal(strings.NewReader("")) {
		t.Error("strings.Reader не терминал")
	}
}
