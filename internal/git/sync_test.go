package git

import (
	"context"
	"errors"
	"testing"

	"github.com/week-book/gir/internal/gittest"
)

func TestUpstreamAndUnpushed(t *testing.T) {
	gittest.Isolate(t)

	ctx := context.Background()
	c := &Client{}
	dir := gittest.Clone(t, gittest.NewRemote(t))

	remote, branch, err := c.Upstream(ctx, dir, "main")
	if err != nil || remote != "origin" || branch != "main" {
		t.Fatalf("Upstream = %q %q %v", remote, branch, err)
	}

	gittest.Run(t, dir, "checkout", "-q", "-b", "feature/x")

	if _, _, err = c.Upstream(ctx, dir, "feature/x"); !errors.Is(err, ErrNoUpstream) {
		t.Fatalf("ожидался ErrNoUpstream, получено %v", err)
	}

	if _, _, err = c.Upstream(ctx, dir, "-bad"); err == nil {
		t.Error("ветка с «-» должна отклоняться")
	}

	gittest.Commit(t, dir, "f.txt", "f", "f")

	n, err := c.CountUnpushed(ctx, dir, "origin")
	if err != nil || n != 1 {
		t.Fatalf("CountUnpushed = %d, %v", n, err)
	}

	if _, err = c.CountUnpushed(ctx, dir, "-x"); err == nil {
		t.Error("remote с «-» должен отклоняться")
	}
}

func TestPushSetsUpstreamWithSlashInName(t *testing.T) {
	gittest.Isolate(t)

	ctx := context.Background()
	c := &Client{}
	remote := gittest.NewRemote(t)
	dir := gittest.Clone(t, remote)

	gittest.Run(t, dir, "checkout", "-q", "-b", "feature/x")
	gittest.Commit(t, dir, "f.txt", "f", "f")

	if err := c.Push(ctx, dir, "origin", "feature/x", true); err != nil {
		t.Fatal(err)
	}

	r, b, err := c.Upstream(ctx, dir, "feature/x")
	if err != nil || r != "origin" || b != "feature/x" {
		t.Fatalf("Upstream после push -u = %q %q %v", r, b, err)
	}

	if got := gittest.Run(t, remote, "rev-parse", "feature/x"); got != gittest.Run(t, dir, "rev-parse", "HEAD") {
		t.Error("ветка не отправлена")
	}

	if err = c.Push(ctx, dir, "-origin", "x", false); err == nil {
		t.Error("remote с «-» должен отклоняться")
	}

	if err = c.Push(ctx, dir, "origin", "-x", false); err == nil {
		t.Error("ветка с «-» должна отклоняться")
	}
}

func TestPushRejectedWithoutForce(t *testing.T) {
	gittest.Isolate(t)

	ctx := context.Background()
	c := &Client{}
	remote := gittest.NewRemote(t)
	a, b := gittest.Clone(t, remote), gittest.Clone(t, remote)

	gittest.Commit(t, a, "a.txt", "a", "a")
	gittest.Run(t, a, "push", "origin", "main")
	gittest.Commit(t, b, "b.txt", "b", "b")

	if err := c.Push(ctx, b, "origin", "main", false); err == nil {
		t.Fatal("push не fast-forward должен быть отклонён")
	}
}

func TestMergeFFOnly(t *testing.T) {
	gittest.Isolate(t)

	ctx := context.Background()
	c := &Client{}
	remote := gittest.NewRemote(t)
	a, b := gittest.Clone(t, remote), gittest.Clone(t, remote)

	want := gittest.Commit(t, a, "a.txt", "a", "a")
	gittest.Run(t, a, "push", "origin", "main")

	if err := c.Fetch(ctx, b); err != nil {
		t.Fatal(err)
	}

	if err := c.MergeFFOnly(ctx, b); err != nil {
		t.Fatal(err)
	}

	if got := gittest.Run(t, b, "rev-parse", "HEAD"); got != want {
		t.Errorf("HEAD = %s, ожидался %s", got, want)
	}

	// расхождение: fast-forward невозможен
	gittest.Commit(t, a, "a2.txt", "a", "a2")
	gittest.Run(t, a, "push", "origin", "main")
	gittest.Commit(t, b, "b.txt", "b", "b")

	if err := c.Fetch(ctx, b); err != nil {
		t.Fatal(err)
	}

	if err := c.MergeFFOnly(ctx, b); err == nil {
		t.Fatal("ожидалась ошибка при расхождении")
	}
}
