package workspace_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/week-book/gir/internal/workspace"
)

func writeCfg(t *testing.T, content string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

func TestLoadLocalConfig(t *testing.T) {
	c, err := workspace.LoadLocalConfig(writeCfg(t, "url: \"git@g:{group}/{repo}.git\"\njobs: 8\nrepos:\n  a:\n    url: ssh://x/a.git\n"))
	if err != nil {
		t.Fatal(err)
	}

	if c.Template() != "git@g:{group}/{repo}.git" || c.Jobs != 8 || c.RepoURL("a") != "ssh://x/a.git" || c.RepoURL("b") != "" {
		t.Errorf("конфиг: %+v", c)
	}
}

func TestLoadLocalConfigMissingAndEmpty(t *testing.T) {
	c, err := workspace.LoadLocalConfig(filepath.Join(t.TempDir(), "nope.yaml"))
	if err != nil || c == nil || c.Template() != "" || c.RepoURL("x") != "" {
		t.Errorf("отсутствующий файл: %+v, %v", c, err)
	}

	if c, err = workspace.LoadLocalConfig(writeCfg(t, "# только комментарий\n")); err != nil || c == nil {
		t.Errorf("пустой файл: %+v, %v", c, err)
	}

	var nilCfg *workspace.LocalConfig
	if nilCfg.Template() != "" || nilCfg.RepoURL("x") != "" {
		t.Error("nil-конфиг должен вести себя как пустой")
	}
}

func TestLoadLocalConfigErrors(t *testing.T) {
	tests := map[string]string{
		"unknown":  "color: red\n",
		"jobs":     "jobs: -1\n",
		"badurl":   "repos:\n  a:\n    url: -x\n",
		"syntax":   "url: [\n",
		"type":     "jobs: many\n",
		"repoopts": "repos:\n  a:\n    extra: 1\n",
	}

	for name, src := range tests {
		p := writeCfg(t, src)

		_, err := workspace.LoadLocalConfig(p)
		if err == nil || !strings.HasPrefix(err.Error(), p) {
			t.Errorf("%s: ожидалась ошибка с путём файла, получено %v", name, err)
		}
	}
}

func TestLoadLocalConfigUnreadable(t *testing.T) {
	// каталог вместо файла: ошибка чтения, а не «нет файла»
	if _, err := workspace.LoadLocalConfig(t.TempDir()); err == nil {
		t.Error("ожидалась ошибка")
	}
}
