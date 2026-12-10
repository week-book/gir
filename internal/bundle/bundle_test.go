package bundle

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	sha1 = "0123456789abcdef0123456789abcdef01234567"
	sha2 = "fedcba9876543210fedcba9876543210fedcba98"
)

func writeTmp(t *testing.T, dir, name, content string) string {
	t.Helper()

	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

// sample собирает архив: manifest + один bundle и возвращает путь и метаданные.
func sample(t *testing.T) (string, *Meta) {
	t.Helper()

	src := t.TempDir()
	mf := writeTmp(t, src, "gir.yaml", "version: 1\n")
	bf := writeTmp(t, src, "repos/api.bundle", "данные bundle")

	msum, _ := Sum(mf)
	bsum, _ := Sum(bf)

	meta := &Meta{
		Format: FormatVersion, Name: "ws", Created: "2026-12-10T00:00:00Z",
		Files: map[string]string{ManifestName: msum, "repos/api.bundle": bsum},
		Repos: map[string]RepoMeta{
			"api": {File: "repos/api.bundle", Head: Head{Branch: "main", SHA: sha1}, Branches: map[string]string{"main": sha1}, Tags: map[string]string{}},
		},
	}

	out := filepath.Join(t.TempDir(), "x.tar.gz")
	if err := Pack(out, meta, []File{{ManifestName, mf}, {"repos/api.bundle", bf}}); err != nil {
		t.Fatal(err)
	}

	return out, meta
}

func TestPackUnpack(t *testing.T) {
	out, want := sample(t)

	dest := t.TempDir()

	got, err := Unpack(out, dest)
	if err != nil {
		t.Fatal(err)
	}

	if got.Name != want.Name || got.Repos["api"].Head.SHA != sha1 {
		t.Errorf("%+v", got)
	}

	if b, _ := os.ReadFile(filepath.Join(dest, "repos", "api.bundle")); string(b) != "данные bundle" { //nolint:gosec // тестовый путь
		t.Errorf("содержимое bundle: %q", b)
	}

	// перезапись запрещена, временные файлы не остаются
	if err = Pack(out, want, nil); err == nil {
		t.Error("перезапись архива должна отклоняться")
	}

	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(out), ".gir-bundle-*")); len(left) != 0 {
		t.Errorf("остались временные файлы: %v", left)
	}
}

func TestPackMissingSourceLeavesNothing(t *testing.T) {
	_, meta := sample(t)
	out := filepath.Join(t.TempDir(), "y.tar.gz")

	if err := Pack(out, meta, []File{{"gir.yaml", filepath.Join(t.TempDir(), "нет")}}); err == nil {
		t.Fatal("ожидалась ошибка")
	}

	if entries, _ := os.ReadDir(filepath.Dir(out)); len(entries) != 0 {
		t.Errorf("остались файлы: %v", entries)
	}
}

// rawArchive собирает tar.gz из произвольных записей (для проверки защиты распаковки).
func rawArchive(t *testing.T, entries []tar.Header, bodies []string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "raw.tar.gz")

	f, err := os.Create(p) //nolint:gosec // тестовый путь
	if err != nil {
		t.Fatal(err)
	}

	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)

	for i := range entries {
		h := entries[i]
		h.Size = int64(len(bodies[i]))

		if h.Typeflag == tar.TypeSymlink {
			h.Size = 0
		}

		if err = tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}

		if h.Size > 0 {
			if _, err = tw.Write([]byte(bodies[i])); err != nil {
				t.Fatal(err)
			}
		}
	}

	if err = tw.Close(); err != nil {
		t.Fatal(err)
	}

	if err = gz.Close(); err != nil {
		t.Fatal(err)
	}

	if err = f.Close(); err != nil {
		t.Fatal(err)
	}

	return p
}

func TestUnpackRejectsUnsafeEntries(t *testing.T) {
	reg := func(name string) tar.Header { return tar.Header{Name: name, Mode: 0o644, Typeflag: tar.TypeReg} }

	for name, tc := range map[string]struct {
		hdrs   []tar.Header
		bodies []string
		want   string
	}{
		"выход из каталога": {[]tar.Header{reg("../evil")}, []string{"x"}, "неожиданный файл"},
		"абсолютный путь":   {[]tar.Header{reg("/etc/passwd")}, []string{"x"}, "неожиданный файл"},
		"вложенный путь":    {[]tar.Header{reg("repos/../../x.bundle")}, []string{"x"}, "неожиданный файл"},
		"чужое имя":         {[]tar.Header{reg("repos/.hidden.bundle")}, []string{"x"}, "неожиданный файл"},
		"симлинк":           {[]tar.Header{{Name: "workspace.bundle", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}}, []string{""}, "не обычный файл"},
		"повтор":            {[]tar.Header{reg("gir.yaml"), reg("gir.yaml")}, []string{"a", "b"}, "повторяется"},
		"нет meta":          {[]tar.Header{reg("gir.yaml")}, []string{"a"}, "нет meta.json"},
	} {
		_, err := Unpack(rawArchive(t, tc.hdrs, tc.bodies), t.TempDir())
		if !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, ожидалось %q", name, err, tc.want)
		}
	}
}

func TestUnpackDetectsTampering(t *testing.T) {
	_, meta := sample(t)

	data, _ := meta.Encode()

	// лишний файл, которого нет в метаданных

	extra := rawArchive(t,
		[]tar.Header{{Name: MetaName, Mode: 0o644, Typeflag: tar.TypeReg}, {Name: "gir.yaml", Mode: 0o644, Typeflag: tar.TypeReg}, {Name: "workspace.bundle", Mode: 0o644, Typeflag: tar.TypeReg}},
		[]string{string(data), "version: 1\n", "лишний"})

	if _, err := Unpack(extra, t.TempDir()); !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), "не указан в метаданных") {
		t.Errorf("лишний файл: %v", err)
	}

	// в метаданных есть файл, которого нет в архиве
	missing := rawArchive(t,
		[]tar.Header{{Name: MetaName, Mode: 0o644, Typeflag: tar.TypeReg}, {Name: "gir.yaml", Mode: 0o644, Typeflag: tar.TypeReg}},
		[]string{string(data), "version: 1\n"})

	if _, err := Unpack(missing, t.TempDir()); !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), "нет файла repos/api.bundle") {
		t.Errorf("нет файла: %v", err)
	}

	// подменённое содержимое
	wrong := rawArchive(t,
		[]tar.Header{{Name: MetaName, Mode: 0o644, Typeflag: tar.TypeReg}, {Name: "gir.yaml", Mode: 0o644, Typeflag: tar.TypeReg}, {Name: "repos/api.bundle", Mode: 0o644, Typeflag: tar.TypeReg}},
		[]string{string(data), "version: 1\n", "подмена"})

	if _, err := Unpack(wrong, t.TempDir()); !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), "контрольная сумма repos/api.bundle") {
		t.Errorf("подмена: %v", err)
	}

	if _, err := Unpack(filepath.Join(t.TempDir(), "нет"), t.TempDir()); err == nil || errors.Is(err, ErrCorrupt) {
		t.Errorf("нет файла архива: %v", err)
	}
}

func TestParseMetaValidation(t *testing.T) {
	good := `{"format":1,"name":"ws","files":{"gir.yaml":"` + strings.Repeat("a", 64) + `"},"repos":{"api":{"head":{"branch":"main","sha":"` + sha1 + `"},"branches":{"main":"` + sha1 + `"},"tags":{}}}}`

	if _, err := ParseMeta([]byte(good)); err != nil {
		t.Fatalf("корректные метаданные: %v", err)
	}

	sum := strings.Repeat("a", 64)

	for name, tc := range map[string]struct{ in, want string }{
		"формат":         {strings.Replace(good, `"format":1`, `"format":9`, 1), "не поддерживается"},
		"имя":            {strings.Replace(good, `"name":"ws"`, `"name":""`, 1), "имя workspace"},
		"репо":           {strings.Replace(good, `"api":{`, `"../x":{`, 1), "имя репозитория"},
		"нет репо":       {`{"format":1,"name":"ws","files":{"gir.yaml":"` + sum + `"},"repos":{}}`, "нет репозиториев"},
		"sha":            {strings.Replace(good, `"sha":"`+sha1+`"`, `"sha":"zz"`, 1), "не похоже на SHA"},
		"ветка":          {strings.Replace(good, `"main":"`+sha1, `"-x":"`+sha1, 1), "ветки"},
		"файл репо":      {strings.Replace(good, `"head"`, `"file":"repos/../x","head"`, 1), "ожидался"},
		"файл вне files": {strings.Replace(good, `"head"`, `"file":"repos/api.bundle","head"`, 1), "не указан в files"},
		"сумма":          {strings.Replace(good, strings.Repeat("a", 64), "abc", 1), "контрольная сумма"},
		"имя файла":      {strings.Replace(good, `"files":{`, `"files":{"x/../y":"`+sum+`",`, 1), "недопустимый файл"},
		"нет манифеста":  {strings.Replace(good, `"gir.yaml"`, `"workspace.bundle"`, 1), "нет gir.yaml"},
		"нет веток":      {strings.Replace(good, `"branches":{"main":"`+sha1+`"}`, `"branches":{}`, 1), "нет веток"},
		"лишнее поле":    {strings.Replace(good, `"name":"ws"`, `"name":"ws","x":1`, 1), "unknown field"},
		"мусор в конце":  {good + "{}", "лишние данные"},
		"не json":        {"{", MetaName},
	} {
		if _, err := ParseMeta([]byte(tc.in)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, ожидалось %q", name, err, tc.want)
		}
	}
}

func TestRepoNamesAndFiles(t *testing.T) {
	m := &Meta{Repos: map[string]RepoMeta{"b": {}, WorkspaceRepo: {}, "a": {}}}

	if got := strings.Join(m.RepoNames(), ","); got != ".,a,b" {
		t.Errorf("порядок: %s", got)
	}

	if RepoFile("a") != "repos/a.bundle" || RepoFile(WorkspaceRepo) != WorkspaceFile {
		t.Error("RepoFile")
	}
}

func TestStateRoundTrip(t *testing.T) {
	s := &State{Version: StateVersion, Name: "ws", Created: "t", Repos: map[string]RefState{
		"api":         {Branches: map[string]string{"main": sha1, "dev": sha1}, Tags: map[string]string{"v1": sha2}},
		WorkspaceRepo: {Branches: map[string]string{"main": sha2}},
	}}

	data, err := s.Encode()
	if err != nil {
		t.Fatal(err)
	}

	got, err := ParseState("state.yaml", data)
	if err != nil {
		t.Fatal(err)
	}

	if shas := got.SHAs("api"); len(shas) != 2 || shas[0] != sha1 || shas[1] != sha2 {
		t.Errorf("SHAs: %v", shas)
	}

	if got.SHAs("нет") != nil {
		t.Error("SHAs неизвестного репозитория")
	}

	for name, tc := range map[string]struct{ in, want string }{
		"версия": {"version: 5\n", "version"},
		"репо":   {"version: 1\nrepos:\n  '../x':\n    branches: {}\n", "имя репозитория"},
		"sha":    {"version: 1\nrepos:\n  a:\n    branches:\n      main: плохо\n", "не похоже на SHA"},
		"поле":   {"version: 1\nx: 1\n", "x"},
		"пусто":  {"", "state.yaml"},
	} {
		if _, err := ParseState("state.yaml", []byte(tc.in)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, ожидалось %q", name, err, tc.want)
		}
	}
}

func TestSumMissing(t *testing.T) {
	if _, err := Sum(filepath.Join(t.TempDir(), "нет")); err == nil {
		t.Error("ожидалась ошибка")
	}
}
