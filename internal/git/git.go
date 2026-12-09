// Package git — тонкая обёртка над системным git (os/exec).
//
// Используется системный git, чтобы работали SSH-ключи, credential helper и
// прокси пользователя. Запуск идёт с LC_ALL=C и GIT_TERMINAL_PROMPT=0, поэтому
// вывод разбирается стабильно, а запросов пароля нет (см. docs/spec.md, §4).
package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// DefaultTimeout — лимит на одну git-операцию по умолчанию.
const DefaultTimeout = 10 * time.Minute

// MinVersion — минимально поддерживаемая версия git.
var MinVersion = Version{2, 30, 0}

// Client запускает git. Нулевое значение готово к работе.
type Client struct {
	// Timeout — лимит на одну операцию; 0 означает DefaultTimeout.
	Timeout time.Duration
	// Bin — путь к git; пусто означает "git" из PATH.
	Bin string
	// Env — дополнительные переменные окружения (KEY=VALUE).
	Env []string
}

// Error описывает неудачный запуск git.
type Error struct {
	Args     []string
	Stderr   string
	ExitCode int // -1, если процесс не запустился или был прерван
	Err      error
}

func (e *Error) Error() string {
	msg := strings.TrimSpace(e.Stderr)
	if msg == "" && e.Err != nil {
		msg = e.Err.Error()
	}

	sub := "git"
	if len(e.Args) > 0 {
		sub = "git " + e.Args[0]
	}

	return sub + ": " + msg
}

func (e *Error) Unwrap() error { return e.Err }

// IsTimeout сообщает, что операция прервана по таймауту.
func IsTimeout(err error) bool { return errors.Is(err, context.DeadlineExceeded) }

func (c *Client) bin() string {
	if c.Bin != "" {
		return c.Bin
	}

	return "git"
}

func (c *Client) timeout() time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}

	return DefaultTimeout
}

func (c *Client) environ() []string {
	env := append(os.Environ(), "LC_ALL=C", "GIT_TERMINAL_PROMPT=0")
	if os.Getenv("GIT_SSH_COMMAND") == "" && os.Getenv("GIT_SSH") == "" {
		env = append(env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes")
	}

	return append(env, c.Env...)
}

// Run выполняет git в каталоге dir (пусто — текущий) и возвращает stdout.
func (c *Client) Run(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout())
	defer cancel()

	cmd := exec.CommandContext(ctx, c.bin(), args...) //nolint:gosec // запуск git с заданными аргументами — назначение пакета
	cmd.Dir = dir
	cmd.Env = c.environ()

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err == nil {
		return stdout.String(), nil
	}

	gerr := &Error{Args: args, Stderr: stderr.String(), ExitCode: -1, Err: err}

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		gerr.ExitCode = exitErr.ExitCode()
	}

	if ctxErr := ctx.Err(); ctxErr != nil {
		gerr.Err = ctxErr
		gerr.Stderr = fmt.Sprintf("превышен таймаут %s", c.timeout())
	}

	return stdout.String(), gerr
}

// Version — версия git.
type Version struct{ Major, Minor, Patch int }

func (v Version) String() string { return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch) }

// AtLeast сообщает, что v не старше other.
func (v Version) AtLeast(other Version) bool {
	switch {
	case v.Major != other.Major:
		return v.Major > other.Major
	case v.Minor != other.Minor:
		return v.Minor > other.Minor
	default:
		return v.Patch >= other.Patch
	}
}

// ParseVersion разбирает вывод `git --version`, например "git version 2.43.0"
// или "git version 2.39.3 (Apple Git-146)".
func ParseVersion(s string) (Version, error) {
	fields := strings.Fields(s)
	if len(fields) < 3 || fields[0] != "git" || fields[1] != "version" {
		return Version{}, fmt.Errorf("не удалось разобрать версию git: %q", strings.TrimSpace(s))
	}

	var v Version

	parts := strings.SplitN(fields[2], ".", 4)
	dst := []*int{&v.Major, &v.Minor, &v.Patch}

	for i, p := range parts {
		if i >= len(dst) {
			break
		}

		n := 0
		digits := 0

		for _, r := range p {
			if r < '0' || r > '9' {
				break
			}

			n = n*10 + int(r-'0')
			digits++
		}

		if digits == 0 {
			if i < 2 {
				return Version{}, fmt.Errorf("не удалось разобрать версию git: %q", strings.TrimSpace(s))
			}

			break
		}

		*dst[i] = n
	}

	return v, nil
}

// Version возвращает версию установленного git.
func (c *Client) Version(ctx context.Context) (Version, error) {
	out, err := c.Run(ctx, "", "--version")
	if err != nil {
		return Version{}, err
	}

	return ParseVersion(out)
}
