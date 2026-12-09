package git

import (
	"context"
	"reflect"
	"testing"

	"github.com/week-book/gir/internal/gittest"
)

func TestParseChanges(t *testing.T) {
	// M изменённый, R переименование (две записи), ?? новый, !! игнорируемый
	in := " M a.txt\x00R  new.txt\x00old.txt\x00?? u.txt\x00!! ign.log\x00A  b.txt\x00"
	want := []Change{{Path: "a.txt"}, {Path: "new.txt"}, {Path: "u.txt", Untracked: true}, {Path: "b.txt"}}

	if got := parseChanges(in); !reflect.DeepEqual(got, want) {
		t.Errorf("parseChanges = %+v, ожидалось %+v", got, want)
	}

	if got := parseChanges(""); len(got) != 0 {
		t.Errorf("пустой вывод: %+v", got)
	}
}

func TestBranchLifecycle(t *testing.T) {
	gittest.Isolate(t)

	ctx := context.Background()
	c := &Client{}
	remote := gittest.NewRemote(t)
	dir := gittest.Clone(t, remote)

	if ok, err := c.BranchExists(ctx, dir, "feat"); err != nil || ok {
		t.Fatalf("BranchExists(feat) = %v, %v", ok, err)
	}

	if _, err := c.BranchExists(ctx, dir, "-x"); err == nil {
		t.Error("ветка с «-» должна отклоняться")
	}

	// от origin/main, но без upstream
	if err := c.CreateBranch(ctx, dir, "feat", "origin/main"); err != nil {
		t.Fatal(err)
	}

	if _, _, err := c.Upstream(ctx, dir, "feat"); err == nil {
		t.Error("CreateBranch не должен настраивать upstream")
	}

	if err := c.CreateBranch(ctx, dir, "feat", "main"); err == nil {
		t.Error("повторное создание должно завершаться ошибкой")
	}

	if err := c.Switch(ctx, dir, "main"); err != nil {
		t.Fatal(err)
	}

	if cur, _ := c.CurrentBranch(ctx, dir); cur != "main" {
		t.Errorf("ветка %q", cur)
	}

	// ветка только на remote
	other := gittest.Clone(t, remote)
	gittest.Run(t, other, "push", "-q", "origin", "main:shared")
	gittest.Run(t, dir, "fetch", "-q")

	if ok, _ := c.RemoteBranchExists(ctx, dir, "origin", "shared"); !ok {
		t.Fatal("origin/shared должна существовать")
	}

	if ok, _ := c.RemoteBranchExists(ctx, dir, "origin", "nope"); ok {
		t.Error("origin/nope не должна существовать")
	}

	if err := c.SwitchTrack(ctx, dir, "origin", "shared"); err != nil {
		t.Fatal(err)
	}

	if r, b, err := c.Upstream(ctx, dir, "shared"); err != nil || r != "origin" || b != "shared" {
		t.Errorf("Upstream = %q %q %v", r, b, err)
	}

	for _, err := range []error{c.Switch(ctx, dir, "-x"), c.SwitchTrack(ctx, dir, "-x", "a"), c.SwitchTrack(ctx, dir, "origin", "-a"), c.CreateBranch(ctx, dir, "x", "-s")} {
		if err == nil {
			t.Error("значение с «-» должно отклоняться")
		}
	}
}

func TestChangesAndCommit(t *testing.T) {
	gittest.Isolate(t)

	ctx := context.Background()
	c := &Client{}
	dir := gittest.Clone(t, gittest.NewRemote(t))

	gittest.WriteFile(t, dir, "README.md", "changed\n")
	gittest.WriteFile(t, dir, "new.txt", "n\n")

	ch, err := c.Changes(ctx, dir)
	if err != nil || !reflect.DeepEqual(ch, []Change{{Path: "README.md"}, {Path: "new.txt", Untracked: true}}) {
		t.Fatalf("Changes = %+v, %v", ch, err)
	}

	sha, err := c.Commit(ctx, dir, "-m тоже сообщение", false)
	if err != nil || len(sha) != 7 {
		t.Fatalf("Commit = %q, %v", sha, err)
	}

	if got := gittest.Run(t, dir, "log", "-1", "--format=%s"); got != "-m тоже сообщение" {
		t.Errorf("сообщение: %q", got)
	}

	if ch, _ = c.Changes(ctx, dir); len(ch) != 1 || !ch[0].Untracked {
		t.Errorf("без all новый файл должен остаться: %+v", ch)
	}

	if _, err = c.Commit(ctx, dir, "all", true); err != nil {
		t.Fatal(err)
	}

	if ch, _ = c.Changes(ctx, dir); len(ch) != 0 {
		t.Errorf("после all: %+v", ch)
	}

	if _, err = c.Commit(ctx, dir, "пусто", false); err == nil {
		t.Error("коммит без изменений должен завершаться ошибкой")
	}
}
