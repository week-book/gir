package git

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// ErrEmptyBundle — в bundle нечего класть (нет подходящих коммитов).
var ErrEmptyBundle = errors.New("нечего упаковывать в bundle")

// Refs — локальные ветки и теги репозитория: имя без префикса → SHA.
type Refs struct {
	Branches map[string]string
	Tags     map[string]string
}

// ListRefs возвращает локальные ветки и теги. У аннотированного тега SHA — объекта тега.
func (c *Client) ListRefs(ctx context.Context, dir string) (Refs, error) {
	out, err := c.Run(ctx, dir, "for-each-ref", "--format=%(objectname) %(refname)", "refs/heads/", "refs/tags/")
	if err != nil {
		return Refs{}, err
	}

	r := Refs{Branches: map[string]string{}, Tags: map[string]string{}}

	for _, line := range strings.Split(out, "\n") {
		sha, ref, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}

		if n, isHead := strings.CutPrefix(ref, "refs/heads/"); isHead {
			r.Branches[n] = sha
		} else if n, isTag := strings.CutPrefix(ref, "refs/tags/"); isTag {
			r.Tags[n] = sha
		}
	}

	return r, nil
}

// HasCommit сообщает, есть ли в репозитории коммит (или тег, указывающий на коммит) sha.
func (c *Client) HasCommit(ctx context.Context, dir, sha string) (bool, error) {
	if err := checkArg("sha", sha); err != nil {
		return false, err
	}

	_, err := c.Run(ctx, dir, "cat-file", "-e", sha+"^{commit}")
	if err == nil {
		return true, nil
	}

	var gerr *Error
	if errors.As(err, &gerr) && gerr.ExitCode != -1 {
		return false, nil
	}

	return false, err
}

// IsAncestor сообщает, что ancestor достижим из descendant (или равен ему).
func (c *Client) IsAncestor(ctx context.Context, dir, ancestor, descendant string) (bool, error) {
	if err := checkArg("ancestor", ancestor); err != nil {
		return false, err
	}

	if err := checkArg("descendant", descendant); err != nil {
		return false, err
	}

	_, err := c.Run(ctx, dir, "merge-base", "--is-ancestor", ancestor, descendant)
	if err == nil {
		return true, nil
	}

	var gerr *Error
	if errors.As(err, &gerr) && gerr.ExitCode == 1 {
		return false, nil
	}

	return false, err
}

// CountBetween считает коммиты, достижимые из to, но не из from.
func (c *Client) CountBetween(ctx context.Context, dir, from, to string) (int, error) {
	if err := checkArg("from", from); err != nil {
		return 0, err
	}

	if err := checkArg("to", to); err != nil {
		return 0, err
	}

	out, err := c.Run(ctx, dir, "rev-list", "--count", from+".."+to)
	if err != nil {
		return 0, err
	}

	var n int
	if _, err = fmt.Sscanf(strings.TrimSpace(out), "%d", &n); err != nil {
		return 0, fmt.Errorf("неожиданный вывод rev-list: %q", strings.TrimSpace(out))
	}

	return n, nil
}

// CreateBundle упаковывает все локальные ветки и теги в file. Коммиты, достижимые
// из exclude, в bundle не попадают (инкрементальный режим); все exclude должны
// существовать в репозитории. Если упаковывать нечего — ErrEmptyBundle.
func (c *Client) CreateBundle(ctx context.Context, dir, file string, exclude []string) error {
	if err := checkArg("file", file); err != nil {
		return err
	}

	args := []string{"bundle", "create", "--quiet", file, "--branches", "--tags"}

	sorted := append([]string(nil), exclude...)
	sort.Strings(sorted)

	for _, x := range sorted {
		if err := checkArg("sha", x); err != nil {
			return err
		}

		args = append(args, "^"+x)
	}

	_, err := c.Run(ctx, dir, args...)

	var gerr *Error
	if errors.As(err, &gerr) && strings.Contains(gerr.Stderr, "empty bundle") {
		return ErrEmptyBundle
	}

	return err
}

// VerifyBundle проверяет целостность bundle и наличие в репозитории dir его предпосылок.
func (c *Client) VerifyBundle(ctx context.Context, dir, file string) error {
	if err := checkArg("file", file); err != nil {
		return err
	}

	_, err := c.Run(ctx, dir, "bundle", "verify", "--quiet", file)

	return err
}

// FetchBundle получает ссылки из bundle по refspec'ам, без тегов сверх указанных.
func (c *Client) FetchBundle(ctx context.Context, dir, file string, refspecs ...string) error {
	if err := checkArg("file", file); err != nil {
		return err
	}

	args := append([]string{"fetch", "--quiet", "--no-tags", "--", file}, refspecs...)
	_, err := c.Run(ctx, dir, args...)

	return err
}

// Init создаёт пустой репозиторий с неродившейся веткой initialBranch.
func (c *Client) Init(ctx context.Context, dir, initialBranch string) error {
	if err := checkArg("branch", initialBranch); err != nil {
		return err
	}

	_, err := c.Run(ctx, "", "init", "--quiet", "--initial-branch="+initialBranch, "--", dir)

	return err
}

// UpdateRef ставит ref на sha; при непустом old — только если ref сейчас указывает на old.
func (c *Client) UpdateRef(ctx context.Context, dir, ref, sha, old string) error {
	if err := checkArg("ref", ref); err != nil {
		return err
	}

	if err := checkArg("sha", sha); err != nil {
		return err
	}

	args := []string{"update-ref", ref, sha}
	if old != "" {
		args = append(args, old)
	}

	_, err := c.Run(ctx, dir, args...)

	return err
}

// CreateBranchAt создаёт ветку name на коммите sha, не переключаясь на неё.
func (c *Client) CreateBranchAt(ctx context.Context, dir, name, sha string) error {
	if err := checkArg("branch", name); err != nil {
		return err
	}

	if err := checkArg("sha", sha); err != nil {
		return err
	}

	_, err := c.Run(ctx, dir, "branch", "--quiet", "--no-track", name, sha)

	return err
}

// SwitchDetach переключается на коммит sha в состоянии detached HEAD.
func (c *Client) SwitchDetach(ctx context.Context, dir, sha string) error {
	if err := checkArg("sha", sha); err != nil {
		return err
	}

	_, err := c.Run(ctx, dir, "switch", "--quiet", "--detach", sha)

	return err
}

// MergeFF переводит текущую ветку на коммит sha, только если это fast-forward.
func (c *Client) MergeFF(ctx context.Context, dir, sha string) error {
	if err := checkArg("sha", sha); err != nil {
		return err
	}

	_, err := c.Run(ctx, dir, "merge", "--ff-only", "--quiet", sha)

	return err
}

// SetConfig записывает локальную настройку репозитория.
func (c *Client) SetConfig(ctx context.Context, dir, key, value string) error {
	if err := checkArg("key", key); err != nil {
		return err
	}

	_, err := c.Run(ctx, dir, "config", "--local", key, value)

	return err
}

// AddRemote добавляет remote name с адресом url.
func (c *Client) AddRemote(ctx context.Context, dir, name, url string) error {
	if err := checkArg("remote", name); err != nil {
		return err
	}

	if err := checkArg("url", url); err != nil {
		return err
	}

	_, err := c.Run(ctx, dir, "remote", "add", "--", name, url)

	return err
}

// SetUpstream настраивает upstream ветки на существующую ветку remote.
func (c *Client) SetUpstream(ctx context.Context, dir, branch, upstream string) error {
	if err := checkArg("branch", branch); err != nil {
		return err
	}

	if err := checkArg("upstream", upstream); err != nil {
		return err
	}

	_, err := c.Run(ctx, dir, "branch", "--quiet", "--set-upstream-to="+upstream, branch)

	return err
}
