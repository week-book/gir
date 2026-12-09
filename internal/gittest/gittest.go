// Package gittest создаёт временные git-репозитории для тестов. Сеть не нужна:
// «remote» — это bare-репозиторий в t.TempDir().
package gittest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Isolate делает окружение git воспроизводимым: без глобальных настроек
// пользователя, с фиксированной личностью автора. Вызывается в начале теста.
func Isolate(t testing.TB) {
	t.Helper()

	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
}

// Run выполняет git в dir и возвращает stdout; при ошибке останавливает тест.
func Run(t testing.TB, dir string, args ...string) string {
	t.Helper()

	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "LC_ALL=C")

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s (в %s): %v\n%s", strings.Join(args, " "), dir, err, out)
	}

	return strings.TrimSpace(string(out))
}

// NewBare создаёт пустой bare-репозиторий и возвращает его путь.
func NewBare(t testing.TB) string {
	t.Helper()

	dir := filepath.Join(t.TempDir(), "remote.git")
	Run(t, "", "init", "--bare", "--initial-branch=main", dir)

	return dir
}

// NewRemote создаёт bare-репозиторий с одним коммитом в ветке main.
func NewRemote(t testing.TB) string {
	t.Helper()

	bare := NewBare(t)
	seed := filepath.Join(t.TempDir(), "seed")

	Run(t, "", "clone", bare, seed)
	Run(t, seed, "checkout", "-b", "main")
	WriteFile(t, seed, "README.md", "init\n")
	Run(t, seed, "add", ".")
	Run(t, seed, "commit", "-m", "init")
	Run(t, seed, "push", "-u", "origin", "main")

	return bare
}

// Clone клонирует remote во временный каталог и возвращает путь к клону.
func Clone(t testing.TB, remote string) string {
	t.Helper()

	dir := filepath.Join(t.TempDir(), "clone")
	Run(t, "", "clone", remote, dir)

	return dir
}

// WriteFile записывает файл (создавая каталоги) относительно dir.
func WriteFile(t testing.TB, dir, name, content string) {
	t.Helper()

	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Commit записывает файл и коммитит его; возвращает SHA нового коммита.
func Commit(t testing.TB, dir, name, content, msg string) string {
	t.Helper()

	WriteFile(t, dir, name, content)
	Run(t, dir, "add", name)
	Run(t, dir, "commit", "-m", msg)

	return Run(t, dir, "rev-parse", "HEAD")
}
