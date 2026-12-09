package git

import (
	"context"
	"errors"
	"strings"
)

// BranchExists сообщает, есть ли локальная ветка name.
func (c *Client) BranchExists(ctx context.Context, dir, name string) (bool, error) {
	return c.refExists(ctx, dir, "refs/heads/", name)
}

// RemoteBranchExists сообщает, есть ли ветка remote/name среди известных
// клону (по последнему fetch; сеть не используется).
func (c *Client) RemoteBranchExists(ctx context.Context, dir, remote, name string) (bool, error) {
	if err := checkArg("remote", remote); err != nil {
		return false, err
	}

	return c.refExists(ctx, dir, "refs/remotes/"+remote+"/", name)
}

func (c *Client) refExists(ctx context.Context, dir, prefix, name string) (bool, error) {
	if err := checkArg("branch", name); err != nil {
		return false, err
	}

	_, err := c.Run(ctx, dir, "show-ref", "--verify", "--quiet", prefix+name)
	if err == nil {
		return true, nil
	}

	var gerr *Error
	if errors.As(err, &gerr) && gerr.ExitCode == 1 {
		return false, nil
	}

	return false, err
}

// CreateBranch создаёт ветку name от start и переключается на неё. Upstream не
// настраивается (--no-track): иначе ветка от origin/main отправляла бы
// коммиты в main.
func (c *Client) CreateBranch(ctx context.Context, dir, name, start string) error {
	if err := checkArg("branch", name); err != nil {
		return err
	}

	if err := checkArg("start", start); err != nil {
		return err
	}

	_, err := c.Run(ctx, dir, "switch", "--quiet", "--no-track", "--create", name, start)

	return err
}

// Switch переключается на существующую локальную ветку.
func (c *Client) Switch(ctx context.Context, dir, name string) error {
	if err := checkArg("branch", name); err != nil {
		return err
	}

	_, err := c.Run(ctx, dir, "switch", "--quiet", name)

	return err
}

// SwitchTrack создаёт локальную ветку name из remote/name с upstream и
// переключается на неё.
func (c *Client) SwitchTrack(ctx context.Context, dir, remote, name string) error {
	if err := checkArg("remote", remote); err != nil {
		return err
	}

	if err := checkArg("branch", name); err != nil {
		return err
	}

	_, err := c.Run(ctx, dir, "switch", "--quiet", "--create", name, "--track", remote+"/"+name)

	return err
}

// Change — изменённый или неотслежённый файл рабочего дерева.
type Change struct {
	Path      string
	Untracked bool
}

// Changes перечисляет изменённые отслеживаемые и неотслеживаемые файлы
// в порядке вывода git status.
func (c *Client) Changes(ctx context.Context, dir string) ([]Change, error) {
	out, err := c.Run(ctx, dir, "status", "--porcelain=v1", "-z", "--untracked-files=normal")
	if err != nil {
		return nil, err
	}

	return parseChanges(out), nil
}

func parseChanges(out string) []Change {
	var res []Change

	entries := strings.Split(out, "\x00")
	for i := 0; i < len(entries); i++ {
		e := entries[i]
		if len(e) < 4 {
			continue
		}

		switch e[:2] {
		case "!!":
			continue
		case "??":
			res = append(res, Change{Path: e[3:], Untracked: true})
		default:
			res = append(res, Change{Path: e[3:]})
			// Переименование и копирование занимают две записи: новый и старый путь.
			if e[0] == 'R' || e[0] == 'C' || e[1] == 'R' || e[1] == 'C' {
				i++
			}
		}
	}

	return res
}

// Commit коммитит изменения. С all сначала добавляет и неотслеживаемые файлы
// (git add -A), иначе коммитятся только изменения отслеживаемых (commit -a).
// Хуки репозитория выполняются. Возвращает короткий SHA нового коммита.
func (c *Client) Commit(ctx context.Context, dir, message string, all bool) (string, error) {
	if all {
		if _, err := c.Run(ctx, dir, "add", "-A"); err != nil {
			return "", err
		}
	}

	if _, err := c.Run(ctx, dir, "commit", "--quiet", "--all", "--message="+message); err != nil {
		return "", err
	}

	out, err := c.Run(ctx, dir, "rev-parse", "--short=7", "HEAD")
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(out), nil
}
