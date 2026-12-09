package git_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/week-book/gir/internal/git"
	"github.com/week-book/gir/internal/gittest"
)

var ctx = context.Background()

func TestParseVersion(t *testing.T) {
	tests := []struct {
		in      string
		want    git.Version
		wantErr bool
	}{
		{"git version 2.43.0\n", git.Version{2, 43, 0}, false},
		{"git version 2.39.3 (Apple Git-146)", git.Version{2, 39, 3}, false},
		{"git version 2.30", git.Version{2, 30, 0}, false},
		{"git version 2.45.1.windows.1", git.Version{2, 45, 1}, false},
		{"git version 2.43.0.rc1", git.Version{2, 43, 0}, false},
		{"", git.Version{}, true},
		{"hg version 1.0", git.Version{}, true},
		{"git version abc", git.Version{}, true},
	}

	for _, tt := range tests {
		got, err := git.ParseVersion(tt.in)
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("ParseVersion(%q) = %v, %v", tt.in, got, err)
		}
	}
}

func TestVersionAtLeast(t *testing.T) {
	v := git.Version{2, 43, 0}
	for _, tt := range []struct {
		other git.Version
		want  bool
	}{
		{git.Version{2, 30, 0}, true},
		{git.Version{2, 43, 0}, true},
		{git.Version{2, 43, 1}, false},
		{git.Version{2, 44, 0}, false},
		{git.Version{3, 0, 0}, false},
		{git.Version{1, 99, 0}, true},
	} {
		if got := v.AtLeast(tt.other); got != tt.want {
			t.Errorf("%v.AtLeast(%v) = %v", v, tt.other, got)
		}
	}

	if s := v.String(); s != "2.43.0" {
		t.Errorf("String() = %q", s)
	}
}

func TestClientVersion(t *testing.T) {
	var c git.Client

	v, err := c.Version(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if !v.AtLeast(git.MinVersion) {
		t.Errorf("git %v старше минимальной %v", v, git.MinVersion)
	}
}

func TestRunErrors(t *testing.T) {
	gittest.Isolate(t)

	c := git.Client{}

	_, err := c.Run(ctx, t.TempDir(), "rev-parse", "HEAD")

	var gerr *git.Error
	if !errors.As(err, &gerr) || gerr.ExitCode == 0 || gerr.Stderr == "" {
		t.Fatalf("ожидалась *git.Error со stderr, получено %#v", err)
	}

	if !strings.HasPrefix(err.Error(), "git rev-parse: ") {
		t.Errorf("текст ошибки: %q", err.Error())
	}

	bad := git.Client{Bin: "/nonexistent/git"}
	if _, err := bad.Run(ctx, "", "--version"); err == nil || !errors.As(err, &gerr) || gerr.ExitCode != -1 {
		t.Errorf("ожидалась ошибка запуска, получено %v", err)
	}
}

func TestRunTimeout(t *testing.T) {
	gittest.Isolate(t)

	script := filepath.Join(t.TempDir(), "slowgit")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexec sleep 5\n"), 0o700); err != nil { //nolint:gosec // тестовый скрипт
		t.Fatal(err)
	}

	c := git.Client{Bin: script, Timeout: 100 * time.Millisecond}

	start := time.Now()
	_, err := c.Run(ctx, "", "fetch")

	if !git.IsTimeout(err) {
		t.Fatalf("ожидался таймаут, получено %v", err)
	}

	if time.Since(start) > 3*time.Second {
		t.Error("таймаут не прервал процесс")
	}
}

func TestCloneAndBasics(t *testing.T) {
	gittest.Isolate(t)

	remote := gittest.NewRemote(t)
	dir := filepath.Join(t.TempDir(), "repos", "x")

	var c git.Client
	if err := c.Clone(ctx, remote, dir, "main"); err != nil {
		t.Fatal(err)
	}

	if !c.IsRepo(ctx, dir) {
		t.Error("IsRepo = false для клона")
	}

	if c.IsRepo(ctx, filepath.Join(dir, ".git")) {
		t.Error("IsRepo = true для каталога .git")
	}

	if c.IsRepo(ctx, t.TempDir()) {
		t.Error("IsRepo = true для пустого каталога")
	}

	br, err := c.CurrentBranch(ctx, dir)
	if err != nil || br != "main" {
		t.Fatalf("CurrentBranch = %q, %v", br, err)
	}

	sha, err := c.HeadSHA(ctx, dir)
	if err != nil || len(sha) != 40 {
		t.Fatalf("HeadSHA = %q, %v", sha, err)
	}

	url, err := c.RemoteURL(ctx, dir, "origin")
	if err != nil || url != remote {
		t.Errorf("RemoteURL = %q, %v", url, err)
	}

	if _, err := c.RemoteURL(ctx, dir, "nope"); err == nil {
		t.Error("ожидалась ошибка для несуществующего remote")
	}

	if err := c.LsRemote(ctx, remote); err != nil {
		t.Errorf("LsRemote: %v", err)
	}

	if err := c.LsRemote(ctx, filepath.Join(t.TempDir(), "missing.git")); err == nil {
		t.Error("LsRemote для несуществующего remote должен вернуть ошибку")
	}
}

func TestCloneRejectsBadArgs(t *testing.T) {
	var c git.Client

	if err := c.Clone(ctx, "--upload-pack=x", t.TempDir(), ""); err == nil {
		t.Error("адрес с «-» должен отклоняться")
	}

	if err := c.Clone(ctx, "", t.TempDir(), ""); err == nil {
		t.Error("пустой адрес должен отклоняться")
	}

	if err := c.Clone(ctx, "x", t.TempDir(), "-b"); err == nil {
		t.Error("ветка с «-» должна отклоняться")
	}

	if err := c.LsRemote(ctx, "-x"); err == nil {
		t.Error("LsRemote: адрес с «-» должен отклоняться")
	}

	if _, err := c.RemoteURL(ctx, t.TempDir(), "-x"); err == nil {
		t.Error("RemoteURL: remote с «-» должен отклоняться")
	}
}

func TestCloneFailure(t *testing.T) {
	gittest.Isolate(t)

	var c git.Client

	err := c.Clone(ctx, filepath.Join(t.TempDir(), "missing.git"), filepath.Join(t.TempDir(), "x"), "")
	if err == nil {
		t.Fatal("клонирование несуществующего remote должно упасть")
	}
}

func TestDetachedHead(t *testing.T) {
	gittest.Isolate(t)

	dir := gittest.Clone(t, gittest.NewRemote(t))
	gittest.Run(t, dir, "checkout", "--detach")

	var c git.Client

	if _, err := c.CurrentBranch(ctx, dir); !errors.Is(err, git.ErrDetached) {
		t.Errorf("ожидалась ErrDetached, получено %v", err)
	}

	if _, err := c.CurrentBranch(ctx, t.TempDir()); err == nil || errors.Is(err, git.ErrDetached) {
		t.Errorf("для не-репозитория ожидалась другая ошибка, получено %v", err)
	}
}

func TestStatus(t *testing.T) {
	gittest.Isolate(t)

	dir := gittest.Clone(t, gittest.NewRemote(t))

	var c git.Client

	d, err := c.Status(ctx, dir)
	if err != nil || !d.Clean() {
		t.Fatalf("чистый клон: %+v, %v", d, err)
	}

	gittest.WriteFile(t, dir, "README.md", "changed\n")
	gittest.WriteFile(t, dir, "new.txt", "x\n")
	gittest.WriteFile(t, dir, "dir/a.txt", "x\n")
	gittest.WriteFile(t, dir, "with space.txt", "x\n")

	d, err = c.Status(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}

	if want := (git.Dirty{Modified: 1, Untracked: 3}); d != want {
		t.Errorf("Status = %+v, ожидалось %+v", d, want)
	}

	if d.Clean() {
		t.Error("Clean() = true для грязного дерева")
	}

	// Переименование считается одним изменением.
	gittest.Run(t, dir, "checkout", "--", "README.md")
	gittest.Run(t, dir, "clean", "-fdq")
	gittest.Run(t, dir, "mv", "README.md", "RENAMED.md")

	d, err = c.Status(ctx, dir)
	if err != nil || d != (git.Dirty{Modified: 1}) {
		t.Errorf("после mv: %+v, %v", d, err)
	}

	// Игнорируемые файлы не считаются.
	gittest.Run(t, dir, "reset", "-q", "--hard")
	gittest.WriteFile(t, dir, ".gitignore", "*.log\n")
	gittest.Run(t, dir, "add", ".gitignore")
	gittest.Run(t, dir, "commit", "-m", "ignore")
	gittest.WriteFile(t, dir, "a.log", "x\n")

	if d, err = c.Status(ctx, dir); err != nil || !d.Clean() {
		t.Errorf("игнорируемый файл: %+v, %v", d, err)
	}

	if _, err := c.Status(ctx, t.TempDir()); err == nil {
		t.Error("Status вне репозитория должен вернуть ошибку")
	}
}

func TestAheadBehind(t *testing.T) {
	gittest.Isolate(t)

	remote := gittest.NewRemote(t)
	a := gittest.Clone(t, remote)
	b := gittest.Clone(t, remote)

	var c git.Client

	ab, err := c.AheadBehind(ctx, a)
	if err != nil || ab != (git.AheadBehind{}) {
		t.Fatalf("свежий клон: %+v, %v", ab, err)
	}

	gittest.Commit(t, a, "a1.txt", "1", "a1")
	gittest.Commit(t, a, "a2.txt", "2", "a2")

	if ab, err = c.AheadBehind(ctx, a); err != nil || ab != (git.AheadBehind{Ahead: 2}) {
		t.Errorf("ahead: %+v, %v", ab, err)
	}

	gittest.Run(t, a, "push")
	gittest.Commit(t, b, "b1.txt", "1", "b1")
	gittest.Run(t, b, "fetch")

	if ab, err = c.AheadBehind(ctx, b); err != nil || ab != (git.AheadBehind{Ahead: 1, Behind: 2}) {
		t.Errorf("diverged: %+v, %v", ab, err)
	}

	gittest.Run(t, a, "checkout", "-b", "local-only")

	if _, err = c.AheadBehind(ctx, a); !errors.Is(err, git.ErrNoUpstream) {
		t.Errorf("ожидалась ErrNoUpstream, получено %v", err)
	}

	if _, err = c.AheadBehind(ctx, t.TempDir()); err == nil {
		t.Error("вне репозитория ожидалась ошибка")
	}
}

func TestFetchAndBranches(t *testing.T) {
	gittest.Isolate(t)

	remote := gittest.NewRemote(t)
	a := gittest.Clone(t, remote)
	b := gittest.Clone(t, remote)

	gittest.Run(t, a, "checkout", "-b", "feature/x")
	gittest.Commit(t, a, "f.txt", "f", "feat")
	gittest.Run(t, a, "push", "-u", "origin", "feature/x")

	var c git.Client

	if err := c.Fetch(ctx, b); err != nil {
		t.Fatal(err)
	}

	local, err := c.Branches(ctx, b)
	if err != nil || !reflect.DeepEqual(local, []string{"main"}) {
		t.Errorf("Branches = %v, %v", local, err)
	}

	rem, err := c.RemoteBranches(ctx, b)
	if err != nil || !reflect.DeepEqual(rem, []string{"feature/x", "main"}) {
		t.Errorf("RemoteBranches = %v, %v", rem, err)
	}

	// prune: удалённая ветка исчезает после fetch --prune
	gittest.Run(t, a, "push", "origin", "--delete", "feature/x")

	if err := c.Fetch(ctx, b); err != nil {
		t.Fatal(err)
	}

	if rem, _ = c.RemoteBranches(ctx, b); !reflect.DeepEqual(rem, []string{"main"}) {
		t.Errorf("после prune: %v", rem)
	}

	if _, err := c.Branches(ctx, t.TempDir()); err == nil {
		t.Error("Branches вне репозитория должен вернуть ошибку")
	}
}

func TestFetchNoAccess(t *testing.T) {
	gittest.Isolate(t)

	dir := gittest.Clone(t, gittest.NewRemote(t))
	gittest.Run(t, dir, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone.git"))

	var c git.Client
	if err := c.Fetch(ctx, dir); err == nil {
		t.Error("fetch с недоступного remote должен вернуть ошибку")
	}
}
