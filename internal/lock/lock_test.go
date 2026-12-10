package lock

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const sha1 = "0123456789abcdef0123456789abcdef01234567"

func TestSaveLoadRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), ".gir", "lock.yaml")

	l := New(time.Date(2026, 12, 10, 1, 2, 3, 0, time.UTC))
	l.Repos["api"] = Entry{Branch: "main", SHA: sha1}
	l.Repos["det"] = Entry{SHA: sha1}

	if err := Save(p, l); err != nil {
		t.Fatal(err)
	}

	got, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}

	if got.Created != "2026-12-10T01:02:03Z" || got.Repos["api"].Branch != "main" || got.Repos["det"].Branch != "" || got.Repos["det"].SHA != sha1 {
		t.Errorf("%+v", got)
	}

	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(p), ".tmp-*")); len(left) != 0 {
		t.Errorf("остались временные файлы: %v", left)
	}
}

func TestLoadNotFound(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "нет.yaml")); !errors.Is(err, ErrNotFound) {
		t.Errorf("ожидался ErrNotFound, получено %v", err)
	}

	if _, err := Load(t.TempDir()); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("чтение каталога: %v", err)
	}
}

func TestParseErrors(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"версия":      {"version: 2\nrepos: {}\n", "version"},
		"sha":         {"version: 1\nrepos:\n  a:\n    sha: xyz\n", "repos.a.sha"},
		"ветка":       {"version: 1\nrepos:\n  a:\n    branch: -x\n    sha: " + sha1 + "\n", "repos.a.branch"},
		"поле":        {"version: 1\nrepos: {}\nлишнее: 1\n", "лишнее"},
		"не yaml":     {"version: [\n", "lock.yaml"},
		"пустой файл": {"", "version"},
	} {
		if _, err := Parse("lock.yaml", []byte(tc.in)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, ожидалось упоминание %q", name, err, tc.want)
		}
	}

	l, err := Parse("lock.yaml", []byte("version: 1\n"))
	if err != nil || l.Repos == nil {
		t.Errorf("без repos: %v %+v", err, l)
	}
}

func TestWriteFileAtomicErrors(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "file")

	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := WriteFileAtomic(filepath.Join(blocker, "x"), []byte("x"), 0o644); err == nil {
		t.Error("ожидалась ошибка: родитель — файл")
	}

	// назначение — непустой каталог: переименование не удаётся, временный файл убирается
	target := filepath.Join(dir, "target")
	if err := os.MkdirAll(filepath.Join(target, "inner"), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := WriteFileAtomic(target, []byte("x"), 0o644); err == nil {
		t.Error("ожидалась ошибка: назначение — каталог")
	}

	if left, _ := filepath.Glob(filepath.Join(dir, ".tmp-*")); len(left) != 0 {
		t.Errorf("остались временные файлы: %v", left)
	}
}

func TestShortSHA256(t *testing.T) {
	if _, err := Parse("l", []byte("version: 1\nrepos:\n  a:\n    sha: "+strings.Repeat("a", 64)+"\n")); err != nil {
		t.Errorf("SHA-256 должен приниматься: %v", err)
	}
}
