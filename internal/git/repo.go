package git

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ErrDetached возвращается, когда HEAD не указывает на ветку.
var ErrDetached = errors.New("detached HEAD")

// ErrNoUpstream возвращается, когда у ветки не настроен upstream.
var ErrNoUpstream = errors.New("у ветки нет upstream")

func checkArg(name, v string) error {
	if v == "" {
		return fmt.Errorf("%s: пустое значение", name)
	}

	if strings.HasPrefix(v, "-") {
		return fmt.Errorf("%s: значение не должно начинаться с «-»: %q", name, v)
	}

	return nil
}

// Clone клонирует url в dir. Если branch не пуст, переключается на неё.
func (c *Client) Clone(ctx context.Context, url, dir, branch string) error {
	if err := checkArg("url", url); err != nil {
		return err
	}

	args := []string{"clone"}

	if branch != "" {
		if err := checkArg("branch", branch); err != nil {
			return err
		}

		args = append(args, "--branch", branch)
	}

	args = append(args, "--", url, dir)
	_, err := c.Run(ctx, "", args...)

	return err
}

// Fetch обновляет удалённые ветки (fetch --prune origin).
func (c *Client) Fetch(ctx context.Context, dir string) error {
	_, err := c.Run(ctx, dir, "fetch", "--prune", "origin")

	return err
}

// IsRepo сообщает, что dir — корень рабочего дерева git-репозитория.
func (c *Client) IsRepo(ctx context.Context, dir string) bool {
	out, err := c.Run(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return false
	}

	return sameDir(strings.TrimSpace(out), dir)
}

// CurrentBranch возвращает имя текущей ветки или ErrDetached.
func (c *Client) CurrentBranch(ctx context.Context, dir string) (string, error) {
	out, err := c.Run(ctx, dir, "symbolic-ref", "--short", "-q", "HEAD")
	if err != nil {
		var gerr *Error
		if errors.As(err, &gerr) && gerr.ExitCode == 1 {
			return "", ErrDetached
		}

		return "", err
	}

	return strings.TrimSpace(out), nil
}

// HeadSHA возвращает полный SHA коммита HEAD.
func (c *Client) HeadSHA(ctx context.Context, dir string) (string, error) {
	out, err := c.Run(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(out), nil
}

// RevParse возвращает полный SHA объекта rev (например, refs/heads/main).
func (c *Client) RevParse(ctx context.Context, dir, rev string) (string, error) {
	if err := checkArg("rev", rev); err != nil {
		return "", err
	}

	out, err := c.Run(ctx, dir, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(out), nil
}

// Dirty — число изменённых и неотслеживаемых файлов.
type Dirty struct {
	Modified  int // изменённые, добавленные, удалённые, конфликтные
	Untracked int
}

// Clean сообщает, что рабочее дерево чистое.
func (d Dirty) Clean() bool { return d.Modified == 0 && d.Untracked == 0 }

// Status считает изменённые и неотслеживаемые файлы.
func (c *Client) Status(ctx context.Context, dir string) (Dirty, error) {
	out, err := c.Run(ctx, dir, "status", "--porcelain=v1", "-z", "--untracked-files=normal")
	if err != nil {
		return Dirty{}, err
	}

	return parsePorcelain(out), nil
}

func parsePorcelain(out string) Dirty {
	var d Dirty

	entries := strings.Split(out, "\x00")
	for i := 0; i < len(entries); i++ {
		e := entries[i]
		if len(e) < 3 {
			continue
		}

		switch e[:2] {
		case "??":
			d.Untracked++
		case "!!":
		default:
			d.Modified++
			// Переименование и копирование занимают две записи.
			if e[0] == 'R' || e[0] == 'C' || e[1] == 'R' || e[1] == 'C' {
				i++
			}
		}
	}

	return d
}

// AheadBehind — отставание и опережение текущей ветки относительно upstream.
type AheadBehind struct{ Ahead, Behind int }

// AheadBehind сравнивает HEAD с upstream. Без upstream возвращает ErrNoUpstream.
func (c *Client) AheadBehind(ctx context.Context, dir string) (AheadBehind, error) {
	if _, err := c.Run(ctx, dir, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}"); err != nil {
		var gerr *Error
		if errors.As(err, &gerr) && gerr.ExitCode != -1 {
			return AheadBehind{}, ErrNoUpstream
		}

		return AheadBehind{}, err
	}

	out, err := c.Run(ctx, dir, "rev-list", "--left-right", "--count", "HEAD...@{u}")
	if err != nil {
		return AheadBehind{}, err
	}

	f := strings.Fields(out)
	if len(f) != 2 {
		return AheadBehind{}, fmt.Errorf("неожиданный вывод rev-list: %q", strings.TrimSpace(out))
	}

	a, err1 := strconv.Atoi(f[0])
	b, err2 := strconv.Atoi(f[1])

	if err1 != nil || err2 != nil {
		return AheadBehind{}, fmt.Errorf("неожиданный вывод rev-list: %q", strings.TrimSpace(out))
	}

	return AheadBehind{Ahead: a, Behind: b}, nil
}

// RemoteURL возвращает адрес remote (обычно origin).
func (c *Client) RemoteURL(ctx context.Context, dir, remote string) (string, error) {
	if err := checkArg("remote", remote); err != nil {
		return "", err
	}

	out, err := c.Run(ctx, dir, "remote", "get-url", remote)
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(out), nil
}

// LsRemote проверяет доступность remote (git ls-remote --heads).
func (c *Client) LsRemote(ctx context.Context, url string) error {
	if err := checkArg("url", url); err != nil {
		return err
	}

	_, err := c.Run(ctx, "", "ls-remote", "--heads", "--", url)

	return err
}

// Branches возвращает имена локальных веток.
func (c *Client) Branches(ctx context.Context, dir string) ([]string, error) {
	return c.refNames(ctx, dir, "refs/heads/")
}

// RemoteBranches возвращает имена веток origin без префикса "origin/".
func (c *Client) RemoteBranches(ctx context.Context, dir string) ([]string, error) {
	names, err := c.refNames(ctx, dir, "refs/remotes/origin/")
	if err != nil {
		return nil, err
	}

	out := names[:0]

	for _, n := range names {
		if n != "HEAD" {
			out = append(out, n)
		}
	}

	return out, nil
}

func (c *Client) refNames(ctx context.Context, dir, prefix string) ([]string, error) {
	out, err := c.Run(ctx, dir, "for-each-ref", "--format=%(refname:lstrip=0)", prefix)
	if err != nil {
		return nil, err
	}

	var names []string

	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if name := strings.TrimPrefix(line, prefix); line != "" && name != "" {
			names = append(names, name)
		}
	}

	return names, nil
}
