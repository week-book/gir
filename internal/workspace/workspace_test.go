package workspace_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/week-book/gir/internal/workspace"
)

func TestFind(t *testing.T) {
	root := t.TempDir()
	deep := filepath.Join(root, "repos", "a", "b")

	if err := os.MkdirAll(deep, 0o750); err != nil {
		t.Fatal(err)
	}

	if _, err := workspace.Find(deep); !errors.Is(err, workspace.ErrNotFound) {
		t.Fatalf("без манифеста ожидалась ErrNotFound, получено %v", err)
	}

	if err := os.WriteFile(filepath.Join(root, "gir.yaml"), []byte("version: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, start := range []string{root, deep} {
		w, err := workspace.Find(start)
		if err != nil {
			t.Fatal(err)
		}

		if w.Root != root {
			t.Errorf("Find(%s).Root = %s, ожидалось %s", start, w.Root, root)
		}
	}

	// Ближайший манифест побеждает.
	inner := filepath.Join(root, "repos", "a")
	if err := os.WriteFile(filepath.Join(inner, "gir.yaml"), []byte("version: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if w, _ := workspace.Find(deep); w == nil || w.Root != inner {
		t.Errorf("ожидался ближайший корень %s, получено %v", inner, w)
	}
}

func TestFindIgnoresDirectoryNamedManifest(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "gir.yaml"), 0o750); err != nil {
		t.Fatal(err)
	}

	if _, err := workspace.Find(root); !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("каталог gir.yaml не должен считаться манифестом: %v", err)
	}
}

func TestPaths(t *testing.T) {
	w := &workspace.Workspace{Root: "/ws"}

	for got, want := range map[string]string{
		w.ManifestPath():    "/ws/gir.yaml",
		w.StateDir():        "/ws/.gir",
		w.LocalConfigPath(): "/ws/.gir/config.yaml",
		w.LockPath():        "/ws/.gir/lock.yaml",
	} {
		if filepath.ToSlash(got) != want {
			t.Errorf("получено %s, ожидалось %s", got, want)
		}
	}
}

func TestAbs(t *testing.T) {
	w := &workspace.Workspace{Root: filepath.FromSlash("/ws")}

	if p, err := w.Abs("repos/x"); err != nil || filepath.ToSlash(p) != "/ws/repos/x" {
		t.Errorf("Abs = %q, %v", p, err)
	}

	if p, err := w.Abs("."); err != nil || filepath.ToSlash(p) != "/ws" {
		t.Errorf("Abs(.) = %q, %v", p, err)
	}

	for _, bad := range []string{"/etc", "..", "../x", "a/../../x"} {
		if _, err := w.Abs(bad); err == nil {
			t.Errorf("Abs(%q) должен вернуть ошибку", bad)
		}
	}
}
