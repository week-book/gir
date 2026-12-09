package git

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// MergeFFOnly переводит текущую ветку на её upstream, только если это
// fast-forward. Локальные изменения и коммиты не затрагиваются: при невозможности
// fast-forward git завершится ошибкой.
func (c *Client) MergeFFOnly(ctx context.Context, dir string) error {
	_, err := c.Run(ctx, dir, "merge", "--ff-only", "--quiet", "@{u}")

	return err
}

// Upstream возвращает remote и имя ветки на нём, настроенные как upstream
// текущей ветки. Без upstream возвращает ErrNoUpstream.
func (c *Client) Upstream(ctx context.Context, dir, branch string) (remote, remoteBranch string, err error) {
	if err = checkArg("branch", branch); err != nil {
		return "", "", err
	}

	out, err := c.Run(ctx, dir, "for-each-ref", "--format=%(upstream:remotename)\t%(upstream)", "refs/heads/"+branch)
	if err != nil {
		return "", "", err
	}

	remote, ref, _ := strings.Cut(strings.TrimSpace(out), "\t")
	if remote == "" || ref == "" {
		return "", "", ErrNoUpstream
	}

	// ref вида refs/remotes/<remote>/<ветка>
	name, ok := strings.CutPrefix(ref, "refs/remotes/"+remote+"/")
	if !ok || name == "" {
		return "", "", fmt.Errorf("неожиданный upstream %q", ref)
	}

	return remote, name, nil
}

// CountUnpushed считает коммиты HEAD, которых нет ни в одной ветке remote.
// Нужен для веток без upstream.
func (c *Client) CountUnpushed(ctx context.Context, dir, remote string) (int, error) {
	if err := checkArg("remote", remote); err != nil {
		return 0, err
	}

	out, err := c.Run(ctx, dir, "rev-list", "--count", "HEAD", "--not", "--remotes="+remote)
	if err != nil {
		return 0, err
	}

	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return 0, fmt.Errorf("неожиданный вывод rev-list: %q", strings.TrimSpace(out))
	}

	return n, nil
}

// Push отправляет HEAD в ветку remoteBranch на remote. Никогда не использует
// force (docs/spec.md, §4). При setUpstream настраивает upstream.
func (c *Client) Push(ctx context.Context, dir, remote, remoteBranch string, setUpstream bool) error {
	if err := checkArg("remote", remote); err != nil {
		return err
	}

	if err := checkArg("branch", remoteBranch); err != nil {
		return err
	}

	args := []string{"push"}
	if setUpstream {
		args = append(args, "--set-upstream")
	}

	args = append(args, "--", remote, "HEAD:refs/heads/"+remoteBranch)
	_, err := c.Run(ctx, dir, args...)

	return err
}
