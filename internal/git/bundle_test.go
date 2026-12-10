package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/week-book/gir/internal/gittest"
)

func newRepoWithHistory(t *testing.T) (dir string, first, second string) {
	t.Helper()
	gittest.Isolate(t)

	dir = gittest.Clone(t, gittest.NewRemote(t))
	first = gittest.Run(t, dir, "rev-parse", "HEAD")
	second = gittest.Commit(t, dir, "a.txt", "a", "second")

	return dir, first, second
}

func TestRefsAndRelations(t *testing.T) {
	c := &Client{}
	ctx := context.Background()
	dir, first, second := newRepoWithHistory(t)

	gittest.Run(t, dir, "tag", "-a", "v1", "-m", "v1")
	gittest.Run(t, dir, "branch", "feat/x", first)

	refs, err := c.ListRefs(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}

	if refs.Branches["main"] != second || refs.Branches["feat/x"] != first || refs.Tags["v1"] == "" {
		t.Errorf("%+v", refs)
	}

	if ok, err := c.HasCommit(ctx, dir, second); err != nil || !ok {
		t.Errorf("HasCommit: %v %v", ok, err)
	}

	if ok, err := c.HasCommit(ctx, dir, "0123456789abcdef0123456789abcdef01234567"); err != nil || ok {
		t.Errorf("HasCommit для чужого SHA: %v %v", ok, err)
	}

	if ok, _ := c.HasCommit(ctx, dir, refs.Tags["v1"]); !ok {
		t.Error("HasCommit должен пропускать тег, указывающий на коммит")
	}

	if _, err = c.HasCommit(ctx, dir, "-x"); err == nil {
		t.Error("значение с «-» должно отклоняться")
	}

	if ok, err := c.IsAncestor(ctx, dir, first, second); err != nil || !ok {
		t.Errorf("IsAncestor(first, second): %v %v", ok, err)
	}

	if ok, err := c.IsAncestor(ctx, dir, second, first); err != nil || ok {
		t.Errorf("IsAncestor(second, first): %v %v", ok, err)
	}

	if _, err = c.IsAncestor(ctx, dir, "нет-такого", second); err == nil {
		t.Error("неизвестная ревизия должна быть ошибкой, а не «нет»")
	}

	if n, err := c.CountBetween(ctx, dir, first, second); err != nil || n != 1 {
		t.Errorf("CountBetween: %d %v", n, err)
	}

	if got, err := c.RevParse(ctx, dir, "refs/heads/main"); err != nil || got != second {
		t.Errorf("RevParse: %s %v", got, err)
	}

	if _, err = c.RevParse(ctx, dir, "refs/heads/нет"); err == nil {
		t.Error("RevParse несуществующей ветки")
	}

	for _, bad := range []func() error{
		func() error { _, e := c.IsAncestor(ctx, dir, "-a", "b"); return e },
		func() error { _, e := c.IsAncestor(ctx, dir, "a", "-b"); return e },
		func() error { _, e := c.CountBetween(ctx, dir, "-a", "b"); return e },
		func() error { _, e := c.CountBetween(ctx, dir, "a", "-b"); return e },
		func() error { _, e := c.RevParse(ctx, dir, "-x"); return e },
		func() error { return c.CreateBundle(ctx, dir, "-f", nil) },
		func() error { return c.CreateBundle(ctx, dir, "f", []string{"-x"}) },
		func() error { return c.VerifyBundle(ctx, dir, "-f") },
		func() error { return c.FetchBundle(ctx, dir, "-f") },
		func() error { return c.Init(ctx, dir, "-b") },
		func() error { return c.UpdateRef(ctx, dir, "-r", "a", "") },
		func() error { return c.UpdateRef(ctx, dir, "r", "-a", "") },
		func() error { return c.CreateBranchAt(ctx, dir, "-b", "a") },
		func() error { return c.CreateBranchAt(ctx, dir, "b", "-a") },
		func() error { return c.SwitchDetach(ctx, dir, "-a") },
		func() error { return c.MergeFF(ctx, dir, "-a") },
		func() error { return c.SetConfig(ctx, dir, "-k", "v") },
		func() error { return c.AddRemote(ctx, dir, "-n", "u") },
		func() error { return c.AddRemote(ctx, dir, "n", "-u") },
		func() error { return c.SetUpstream(ctx, dir, "-b", "u") },
		func() error { return c.SetUpstream(ctx, dir, "b", "-u") },
	} {
		if bad() == nil {
			t.Error("аргумент с «-» должен отклоняться")
		}
	}
}

func TestBundleRoundTrip(t *testing.T) {
	c := &Client{}
	ctx := context.Background()
	dir, first, second := newRepoWithHistory(t)

	gittest.Run(t, dir, "tag", "v1")

	full := filepath.Join(t.TempDir(), "full.bundle")
	if err := c.CreateBundle(ctx, dir, full, nil); err != nil {
		t.Fatal(err)
	}

	// инкрементальный: коммиты до first исключены
	incr := filepath.Join(t.TempDir(), "incr.bundle")

	third := gittest.Commit(t, dir, "b.txt", "b", "third")
	if err := c.CreateBundle(ctx, dir, incr, []string{second}); err != nil {
		t.Fatal(err)
	}

	// нечего упаковывать
	if err := c.CreateBundle(ctx, dir, filepath.Join(t.TempDir(), "e.bundle"), []string{third}); !errors.Is(err, ErrEmptyBundle) {
		t.Errorf("ожидался ErrEmptyBundle, получено %v", err)
	}

	// новый репозиторий: полный проходит проверку, инкрементальный — нет
	fresh := filepath.Join(t.TempDir(), "fresh")
	if err := c.Init(ctx, fresh, "unborn"); err != nil {
		t.Fatal(err)
	}

	if err := c.VerifyBundle(ctx, fresh, full); err != nil {
		t.Errorf("полный bundle: %v", err)
	}

	if err := c.VerifyBundle(ctx, fresh, incr); err == nil {
		t.Error("инкрементальный bundle без предпосылок должен отклоняться")
	}

	if err := c.FetchBundle(ctx, fresh, full, "+refs/heads/*:refs/remotes/bundle/*", "+refs/tags/*:refs/tags/*"); err != nil {
		t.Fatal(err)
	}

	if err := c.VerifyBundle(ctx, fresh, incr); err != nil {
		t.Errorf("инкрементальный после полного: %v", err)
	}

	if err := c.FetchBundle(ctx, fresh, incr, "+refs/heads/*:refs/remotes/bundle/*"); err != nil {
		t.Fatal(err)
	}

	if got, _ := c.RevParse(ctx, fresh, "refs/remotes/bundle/main"); got != third {
		t.Errorf("bundle/main = %s, ожидалось %s", got, third)
	}

	// ветка и upstream, переключения
	if err := c.CreateBranchAt(ctx, fresh, "main", first); err != nil {
		t.Fatal(err)
	}

	if err := c.Switch(ctx, fresh, "main"); err != nil {
		t.Fatal(err)
	}

	if err := c.MergeFF(ctx, fresh, third); err != nil {
		t.Fatal(err)
	}

	if got, _ := c.HeadSHA(ctx, fresh); got != third {
		t.Errorf("после MergeFF HEAD %s", got)
	}

	if err := c.SwitchDetach(ctx, fresh, first); err != nil {
		t.Fatal(err)
	}

	if _, err := c.CurrentBranch(ctx, fresh); !errors.Is(err, ErrDetached) {
		t.Errorf("ожидался detached HEAD: %v", err)
	}

	if err := c.UpdateRef(ctx, fresh, "refs/heads/main", second, third); err != nil {
		t.Fatal(err)
	}

	if err := c.UpdateRef(ctx, fresh, "refs/heads/main", first, third); err == nil {
		t.Error("UpdateRef с неверным старым значением должен отклоняться")
	}

	if err := c.AddRemote(ctx, fresh, "origin", dir); err != nil {
		t.Fatal(err)
	}

	if err := c.SetConfig(ctx, fresh, "branch.main.remote", "origin"); err != nil {
		t.Fatal(err)
	}

	if err := c.Fetch(ctx, fresh); err != nil {
		t.Fatal(err)
	}

	if err := c.SetUpstream(ctx, fresh, "main", "origin/main"); err != nil {
		t.Fatal(err)
	}

	if _, _, err := c.Upstream(ctx, fresh, "main"); err != nil {
		t.Errorf("upstream не настроен: %v", err)
	}

	// файл bundle недоступен
	if err := c.VerifyBundle(ctx, fresh, filepath.Join(t.TempDir(), "нет.bundle")); err == nil {
		t.Error("ожидалась ошибка для несуществующего файла")
	}

	if _, err := os.Stat(full); err != nil {
		t.Fatal(err)
	}
}
