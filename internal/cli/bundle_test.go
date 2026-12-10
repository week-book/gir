package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/week-book/gir/internal/bundle"
	"github.com/week-book/gir/internal/gittest"
)

// refsOf — ветки и теги репозитория в виде «ref sha», отсортированные.
func refsOf(t *testing.T, dir string) string {
	t.Helper()

	return gittest.Run(t, dir, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads", "refs/tags")
}

func sha(t *testing.T, dir, rev string) string {
	t.Helper()

	return gittest.Run(t, dir, "rev-parse", rev)
}

// makeWorkspaceRepo превращает корень workspace в git-репозиторий с закоммиченными gir.yaml и .gitignore.
func makeWorkspaceRepo(t *testing.T, root string) {
	t.Helper()

	gittest.Run(t, root, "init", "-q", "-b", "main")
	write(t, filepath.Join(root, ".gitignore"), "repos/\n.gir/\n")
	gittest.Run(t, root, "add", ".")
	gittest.Run(t, root, "commit", "-q", "-m", "workspace")
}

// seedHistory добавляет в репозитории workspace разнообразную историю: ветки, теги, коммиты.
func seedHistory(t *testing.T, root string) {
	t.Helper()

	api, app, lib := repoDir(root, "api"), repoDir(root, "app"), repoDir(root, "lib")

	gittest.Commit(t, api, "a.txt", "1", "api: main 1")
	gittest.Run(t, api, "switch", "-q", "-c", "feat/x")
	gittest.Commit(t, api, "x.txt", "x", "api: feat x")
	gittest.Run(t, api, "switch", "-q", "main")

	gittest.Commit(t, app, "b.txt", "1", "app: main 1")
	gittest.Run(t, app, "tag", "-a", "v1", "-m", "release v1")
	gittest.Run(t, app, "tag", "light")
	gittest.Run(t, app, "switch", "-q", "-c", "wip")
	gittest.Commit(t, app, "w.txt", "w", "app: wip")

	gittest.Commit(t, lib, "l.txt", "1", "lib: main 1")
}

func createArchive(t *testing.T, root string, args ...string) string {
	t.Helper()

	out := filepath.Join(t.TempDir(), "x.tar.gz")

	code, stdout, stderr := run(t, root, append([]string{"bundle", "create", "-o", out}, args...)...)
	if code != ExitOK {
		t.Fatalf("bundle create: код %d\n%s\n%s", code, stdout, stderr)
	}

	return out
}

// applyClean применяет архив в новый пустой каталог и возвращает его.
func applyClean(t *testing.T, archive string) string {
	t.Helper()

	dir := t.TempDir()

	code, out, errOut := run(t, dir, "bundle", "apply", archive)
	if code != ExitOK {
		t.Fatalf("bundle apply: код %d\n%s\n%s", code, out, errOut)
	}

	return dir
}

func TestBundleCleanTransfer(t *testing.T) {
	a, remotes := newWorkspace(t, []string{"api", "app", "lib", "notcloned"}, "api", "app", "lib")
	makeWorkspaceRepo(t, a)
	seedHistory(t, a)

	code, out, errOut := run(t, a, "bundle", "create", "-o", filepath.Join(t.TempDir(), "a.tar.gz"))
	if code != ExitOK {
		t.Fatalf("код %d\n%s\n%s", code, out, errOut)
	}

	m := rows(t, out)
	expectRow(t, m, ".", "ok веток: 1")
	expectRow(t, m, "api", "ok веток: 2, тегов: 0")
	expectRow(t, m, "app", "ok веток: 2, тегов: 2")
	expectRow(t, m, "lib", "ok веток: 1")
	expectRow(t, m, "notcloned", "skip не клонирован")

	archive := createArchive(t, a)
	b := applyClean(t, archive)

	for _, n := range []string{"api", "app", "lib"} {
		if got, want := refsOf(t, repoDir(b, n)), refsOf(t, repoDir(a, n)); got != want {
			t.Errorf("%s: ветки и теги отличаются\nB:\n%s\nA:\n%s", n, got, want)
		}

		if got, want := headBranch(t, repoDir(b, n)), headBranch(t, repoDir(a, n)); got != want {
			t.Errorf("%s: HEAD на %s, ожидалась %s", n, got, want)
		}

		if got := gittest.Run(t, repoDir(b, n), "status", "--porcelain"); got != "" {
			t.Errorf("%s: рабочее дерево не чистое:\n%s", n, got)
		}

		if got := gittest.Run(t, repoDir(b, n), "remote", "get-url", "origin"); got != remotes[n] {
			t.Errorf("%s: origin %q, ожидался адрес из манифеста %q", n, got, remotes[n])
		}
	}

	// аннотированный тег остался аннотированным
	if got := gittest.Run(t, repoDir(b, "app"), "cat-file", "-t", "v1"); got != "tag" {
		t.Errorf("тег v1: тип %s", got)
	}

	// ветки bundle/* импортированы
	if got := sha(t, repoDir(b, "api"), "refs/remotes/bundle/feat/x"); got != sha(t, repoDir(a, "api"), "feat/x") {
		t.Errorf("refs/remotes/bundle/feat/x: %s", got)
	}

	// репозиторий workspace и манифест
	if got, want := sha(t, b, "HEAD"), sha(t, a, "HEAD"); got != want {
		t.Errorf("workspace: HEAD %s, ожидался %s", got, want)
	}

	if readFile(t, filepath.Join(b, "gir.yaml")) != readFile(t, filepath.Join(a, "gir.yaml")) {
		t.Error("gir.yaml отличается")
	}

	// не клонированный репо не появился; временные файлы убраны
	if _, err := os.Stat(repoDir(b, "notcloned")); err == nil {
		t.Error("notcloned создан")
	}

	if left, _ := filepath.Glob(filepath.Join(b, ".gir", "*")); len(left) > 0 {
		t.Errorf("остались временные файлы: %v", left)
	}

	// адреса remote и локальный конфиг в архив не попадают
	meta, err := bundle.Unpack(archive, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	for n, r := range meta.Repos {
		if r.File == "" {
			t.Errorf("%s: нет bundle", n)
		}
	}

	// после переноса workspace рабочий: fetch идёт на настоящий origin, sync не падает
	if code, out, errOut = run(t, b, "fetch"); code != ExitOK {
		t.Fatalf("fetch в B: код %d\n%s\n%s", code, out, errOut)
	}

	if code, out, errOut = run(t, b, "sync"); code != ExitOK {
		t.Fatalf("sync в B: код %d\n%s\n%s", code, out, errOut)
	}

	expectRow(t, rows(t, out), "lib", "ok main: нет новых коммитов")
}

func TestBundleTwoWay(t *testing.T) {
	a, _ := newWorkspace(t, []string{"api", "app", "lib"}, "api", "app", "lib")
	seedHistory(t, a)

	// A → B
	full := createArchive(t, a)
	b := applyClean(t, full)

	// правки в B: коммит в main api, новая ветка в app, lib без изменений
	gittest.Commit(t, repoDir(b, "api"), "b1.txt", "1", "api: b1")
	gittest.Commit(t, repoDir(b, "api"), "b2.txt", "2", "api: b2")
	gittest.Run(t, repoDir(b, "app"), "switch", "-q", "-c", "from-b", "main")
	gittest.Commit(t, repoDir(b, "app"), "fb.txt", "f", "app: from-b")
	gittest.Run(t, repoDir(b, "app"), "tag", "b-tag")

	// A отдаёт своё состояние, B делает инкрементальный архив
	state := filepath.Join(t.TempDir(), "a.state.yaml")

	if code, out, errOut := run(t, a, "bundle", "state", "-o", state); code != ExitOK {
		t.Fatalf("state: код %d\n%s\n%s", code, out, errOut)
	}

	incr := filepath.Join(t.TempDir(), "b.tar.gz")

	code, out, errOut := run(t, b, "bundle", "create", "--since", state, "-o", incr)
	if code != ExitOK {
		t.Fatalf("create --since: код %d\n%s\n%s", code, out, errOut)
	}

	expectRow(t, rows(t, out), "lib", "ok нет новых коммитов")

	fullInfo, _ := os.Stat(full)
	incrInfo, _ := os.Stat(incr)

	if incrInfo.Size() >= fullInfo.Size() {
		t.Errorf("инкрементальный архив (%d Б) не меньше полного (%d Б)", incrInfo.Size(), fullInfo.Size())
	}

	meta, err := bundle.Unpack(incr, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	if !meta.Incremental || meta.Repos["lib"].File != "" {
		t.Errorf("метаданные инкрементального архива: %+v", meta)
	}

	// в чистый каталог инкрементальный архив не применяется: нет предпосылок
	empty := t.TempDir()

	code, _, errOut = run(t, empty, "bundle", "apply", incr)
	if code != ExitUsage || !strings.Contains(errOut, "инкрементальный") {
		t.Fatalf("apply в чистый каталог: код %d\n%s", code, errOut)
	}

	if entries, _ := os.ReadDir(empty); len(entries) != 0 {
		t.Errorf("каталог не пуст после отказа: %v", entries)
	}

	// B → A
	if code, out, errOut = run(t, a, "bundle", "apply", incr); code != ExitOK {
		t.Fatalf("apply в A: код %d\n%s\n%s", code, out, errOut)
	}

	m := rows(t, out)
	expectRow(t, m, "api", "ok main: +2 commits")
	expectRow(t, m, "app", "ok новых веток: 1")
	expectRow(t, m, "lib", "ok без изменений")

	for _, n := range []string{"api", "app", "lib"} {
		if got, want := refsOf(t, repoDir(a, n)), refsOf(t, repoDir(b, n)); got != want {
			t.Errorf("%s: после B → A ветки и теги отличаются\nA:\n%s\nB:\n%s", n, got, want)
		}
	}

	// текущая ветка в A не менялась
	if got := headBranch(t, repoDir(a, "app")); got != "wip" {
		t.Errorf("app в A: HEAD на %s", got)
	}

	// повторное применение ничего не меняет
	code, out, errOut = run(t, a, "bundle", "apply", incr)
	if code != ExitOK {
		t.Fatalf("повторный apply: код %d\n%s\n%s", code, out, errOut)
	}

	expectRow(t, rows(t, out), "api", "ok без изменений")
}

func TestBundleCorruptArchive(t *testing.T) {
	a, _ := newWorkspace(t, []string{"api", "lib"}, "api", "lib")
	seedHistoryAPI(t, a)

	archive := createArchive(t, a)

	// содержимое bundle подменено, метаданные прежние
	stage := t.TempDir()

	meta, err := bundle.Unpack(archive, stage)
	if err != nil {
		t.Fatal(err)
	}

	f := filepath.Join(stage, "repos", "api.bundle")

	data, err := os.ReadFile(f) //nolint:gosec // тестовый путь
	if err != nil {
		t.Fatal(err)
	}

	data[len(data)/2] ^= 0xff

	if err = os.WriteFile(f, data, 0o600); err != nil {
		t.Fatal(err)
	}

	tampered := filepath.Join(t.TempDir(), "tampered.tar.gz")

	var files []bundle.File
	for _, n := range []string{"gir.yaml", "repos/api.bundle", "repos/lib.bundle"} {
		files = append(files, bundle.File{Name: n, Path: filepath.Join(stage, filepath.FromSlash(n))})
	}

	if err = bundle.Pack(tampered, meta, files); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(archive) //nolint:gosec // тестовый путь
	if err != nil {
		t.Fatal(err)
	}

	truncated := filepath.Join(t.TempDir(), "truncated.tar.gz")
	garbage := filepath.Join(t.TempDir(), "garbage.tar.gz")

	if err = os.WriteFile(truncated, raw[:len(raw)/2], 0o600); err != nil {
		t.Fatal(err)
	}

	if err = os.WriteFile(garbage, []byte("не архив"), 0o600); err != nil {
		t.Fatal(err)
	}

	for name, p := range map[string]string{"контрольная сумма": tampered, "обрезан": truncated, "мусор": garbage} {
		dir := t.TempDir()

		code, _, errOut := run(t, dir, "bundle", "apply", p)
		if code != ExitUsage || !strings.Contains(errOut, "повреждён") {
			t.Errorf("%s: код %d, stderr: %s", name, code, errOut)
		}

		if entries, _ := os.ReadDir(dir); len(entries) != 0 {
			t.Errorf("%s: каталог изменён: %v", name, entries)
		}
	}

	// целый архив применяется
	applyClean(t, archive)
}

func seedHistoryAPI(t *testing.T, root string) {
	t.Helper()

	gittest.Commit(t, repoDir(root, "api"), "a.txt", "1", "api: 1")
}

func TestBundleVerifyFailureChangesNothing(t *testing.T) {
	// репозиторий lib в B живёт своей жизнью: инкрементальный архив из A не подходит ему,
	// и изменения не должны затронуть ни lib, ни api
	a, _ := newWorkspace(t, []string{"api", "lib"}, "api", "lib")
	gittest.Commit(t, repoDir(a, "lib"), "base.txt", "b", "lib: основа")

	b := applyClean(t, createArchive(t, a))

	gittest.Commit(t, repoDir(a, "api"), "n.txt", "n", "api: новое")
	gittest.Commit(t, repoDir(a, "lib"), "n.txt", "n", "lib: новое")

	state := filepath.Join(t.TempDir(), "b.state.yaml")
	if code, out, errOut := run(t, b, "bundle", "state", "-o", state); code != ExitOK {
		t.Fatalf("state: %d\n%s\n%s", code, out, errOut)
	}

	incr := createArchive(t, a, "--since", state)

	// в B удаляем у lib историю: репо заменяется на другой с тем же именем
	libB := repoDir(b, "lib")
	if err := os.RemoveAll(libB); err != nil {
		t.Fatal(err)
	}

	other := gittest.NewRemote(t)
	gittest.Run(t, "", "clone", "-q", other, libB)

	before := sha(t, repoDir(b, "api"), "HEAD")

	code, _, errOut := run(t, b, "bundle", "apply", incr)
	if code != ExitUsage || !strings.Contains(errOut, "lib") || !strings.Contains(errOut, "ничего не изменено") {
		t.Fatalf("код %d\n%s", code, errOut)
	}

	if got := sha(t, repoDir(b, "api"), "HEAD"); got != before {
		t.Errorf("api изменён: %s → %s", before, got)
	}
}

func TestBundleApplyProtection(t *testing.T) {
	a, _ := newWorkspace(t, []string{"diverge", "dirty", "ok", "ahead", "gone"}, "diverge", "dirty", "ok", "ahead", "gone")
	b := applyClean(t, createArchive(t, a))

	// A уходит вперёд везде, кроме ahead; gone в B удаляется
	for _, n := range []string{"diverge", "dirty", "ok", "gone"} {
		gittest.Commit(t, repoDir(a, n), "new.txt", n, n+": новое в A")
	}

	incr := createArchive(t, a)

	// B: расхождение, локальные изменения, локальный коммит впереди
	divergeB := repoDir(b, "diverge")
	gittest.Commit(t, divergeB, "local.txt", "l", "diverge: своё в B")

	dirtyB := repoDir(b, "dirty")
	gittest.WriteFile(t, dirtyB, "README.md", "правка\n")

	aheadB := repoDir(b, "ahead")
	aheadSHA := gittest.Commit(t, aheadB, "ahead.txt", "a", "ahead: своё в B")

	if err := os.RemoveAll(repoDir(b, "gone")); err != nil {
		t.Fatal(err)
	}

	divergeBefore, dirtyBefore := sha(t, divergeB, "HEAD"), sha(t, dirtyB, "HEAD")

	code, out, errOut := run(t, b, "bundle", "apply", incr)
	if code != ExitFailed {
		t.Fatalf("код %d\n%s\n%s", code, out, errOut)
	}

	m := rows(t, out)
	expectRow(t, m, "diverge", "fail расхождение с bundle: main (+1/-1)")
	expectRow(t, m, "dirty", "fail локальные изменения (1) мешают обновить текущую ветку main")
	expectRow(t, m, "ok", "ok main: +1 commit")
	expectRow(t, m, "ahead", "ok без изменений")
	expectRow(t, m, "gone", "ok создан из bundle")

	// ничего не потеряно и не сдвинуто
	if got := sha(t, divergeB, "HEAD"); got != divergeBefore {
		t.Errorf("diverge: HEAD %s → %s", divergeBefore, got)
	}

	if got := sha(t, dirtyB, "HEAD"); got != dirtyBefore {
		t.Errorf("dirty: HEAD %s → %s", dirtyBefore, got)
	}

	if got := readFile(t, filepath.Join(dirtyB, "README.md")); got != "правка\n" {
		t.Errorf("dirty: правка потеряна: %q", got)
	}

	if got := sha(t, aheadB, "HEAD"); got != aheadSHA {
		t.Errorf("ahead: HEAD изменился")
	}

	// коммиты из bundle доступны для ручного объединения
	if got, want := sha(t, divergeB, "refs/remotes/bundle/main"), sha(t, repoDir(a, "diverge"), "main"); got != want {
		t.Errorf("refs/remotes/bundle/main = %s, ожидалось %s", got, want)
	}

	if got, want := sha(t, repoDir(b, "ok"), "main"), sha(t, repoDir(a, "ok"), "main"); got != want {
		t.Errorf("ok: main %s, ожидалось %s", got, want)
	}
}

func TestBundleApplyNotInManifest(t *testing.T) {
	a, _ := newWorkspace(t, []string{"api", "lib"}, "api", "lib")
	gittest.Commit(t, repoDir(a, "api"), "a-only.txt", "a", "api: только в A")

	archive := createArchive(t, a)

	// другой workspace: часть репозиториев отсутствует в манифесте, часть — в архиве
	b, _ := newWorkspace(t, []string{"api", "other"}, "api", "other")
	gittest.Commit(t, repoDir(b, "api"), "b-only.txt", "b", "api: только в B")
	// api в B — несвязанная история (свой remote): расхождение; остальное — пропуски
	code, out, errOut := run(t, b, "bundle", "apply", archive)
	if code != ExitFailed {
		t.Fatalf("код %d\n%s\n%s", code, out, errOut)
	}

	m := rows(t, out)
	expectRow(t, m, "api", "fail расхождение с bundle")
	expectRow(t, m, "other", "skip нет в архиве")
	expectRow(t, m, "lib", "skip нет в манифесте")

	// другое имя workspace — отказ
	write(t, filepath.Join(b, "gir.yaml"), strings.Replace(readFile(t, filepath.Join(b, "gir.yaml")), "name: ws", "name: not-ws", 1))

	if code, _, errOut = run(t, b, "bundle", "apply", archive); code != ExitUsage || !strings.Contains(errOut, "архив от workspace") {
		t.Errorf("другое имя: код %d\n%s", code, errOut)
	}
}

func TestBundleApplyNeedsEmptyOrWorkspace(t *testing.T) {
	a, _ := newWorkspace(t, []string{"api"}, "api")
	archive := createArchive(t, a)

	dir := t.TempDir()
	write(t, filepath.Join(dir, "file.txt"), "x")

	if code, _, errOut := run(t, dir, "bundle", "apply", archive); code != ExitUsage || !strings.Contains(errOut, "не пуст") {
		t.Errorf("непустой каталог: код %d\n%s", code, errOut)
	}

	if code, _, errOut := run(t, t.TempDir(), "bundle", "apply", filepath.Join(dir, "нет.tar.gz")); code != ExitUsage || !strings.Contains(errOut, "не найден") {
		t.Errorf("нет архива: код %d\n%s", code, errOut)
	}
}

func TestBundleDryRun(t *testing.T) {
	a, _ := newWorkspace(t, []string{"api", "lib"}, "api", "lib")
	archive := createArchive(t, a)

	// create --dry-run не создаёт файл и каталог .gir
	fresh, _ := newWorkspace(t, []string{"api"}, "api")
	out := filepath.Join(t.TempDir(), "x.tar.gz")

	code, stdout, errOut := run(t, fresh, "bundle", "create", "--dry-run", "-o", out)
	if code != ExitOK {
		t.Fatalf("код %d\n%s\n%s", code, stdout, errOut)
	}

	expectRow(t, rows(t, stdout), "api", "ok план: веток: 1")

	if _, err := os.Stat(out); err == nil {
		t.Error("dry-run создал архив")
	}

	if _, err := os.Stat(filepath.Join(fresh, ".gir")); err == nil {
		t.Error("dry-run создал .gir")
	}

	// apply --dry-run в чистый каталог ничего не создаёт
	dir := t.TempDir()

	code, stdout, errOut = run(t, dir, "bundle", "apply", "--dry-run", archive)
	if code != ExitOK {
		t.Fatalf("apply --dry-run: код %d\n%s\n%s", code, stdout, errOut)
	}

	expectRow(t, rows(t, stdout), "api", "ok план: создать из bundle")

	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("dry-run изменил каталог: %v", entries)
	}
}

func TestBundleCreateCases(t *testing.T) {
	a, _ := newWorkspace(t, []string{"clean", "dirty", "detached", "empty", "missing"}, "clean", "dirty", "detached", "empty")

	// empty: репозиторий без коммитов
	if err := os.RemoveAll(repoDir(a, "empty")); err != nil {
		t.Fatal(err)
	}

	gittest.Run(t, "", "init", "-q", "-b", "main", repoDir(a, "empty"))

	gittest.WriteFile(t, repoDir(a, "dirty"), "README.md", "правка\n")
	gittest.WriteFile(t, repoDir(a, "dirty"), "new.txt", "н\n")
	gittest.Run(t, repoDir(a, "detached"), "checkout", "-q", "--detach")

	out := filepath.Join(t.TempDir(), "x.tar.gz")

	code, stdout, errOut := run(t, a, "bundle", "create", "-o", out)
	if code != ExitFailed {
		t.Fatalf("код %d\n%s\n%s", code, stdout, errOut)
	}

	m := rows(t, stdout)
	expectRow(t, m, "clean", "ok веток: 1")
	expectRow(t, m, "dirty", "ok веток: 1")
	expectRow(t, m, "detached", "ok веток: 1")
	expectRow(t, m, "empty", "fail нет веток")
	expectRow(t, m, "missing", "skip не клонирован")

	for _, want := range []string{"dirty: есть незакоммиченные изменения (изменённых: 1, неотслеживаемых: 1)", "detached: detached HEAD", "архив неполный"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("в stderr нет %q:\n%s", want, errOut)
		}
	}

	// незакоммиченное не переносится
	b := applyClean(t, out)
	if got := readFile(t, filepath.Join(repoDir(b, "dirty"), "README.md")); got != "init\n" {
		t.Errorf("незакоммиченная правка перенеслась: %q", got)
	}

	if got := headBranch(t, repoDir(b, "detached")); got != "HEAD" {
		t.Errorf("detached в B: HEAD на %s", got)
	}

	// существующий архив не перезаписывается
	if code, _, errOut = run(t, a, "bundle", "create", "-o", out); code != ExitUsage || !strings.Contains(errOut, "уже существует") {
		t.Errorf("перезапись: код %d\n%s", code, errOut)
	}

	// фильтры; workspace-репозиторий при фильтре не включается
	makeWorkspaceRepo(t, a)

	filtered := filepath.Join(t.TempDir(), "f.tar.gz")

	code, stdout, errOut = run(t, a, "bundle", "create", "--repo", "clean", "-o", filtered)
	if code != ExitOK {
		t.Fatalf("фильтр: код %d\n%s\n%s", code, stdout, errOut)
	}

	if len(rows(t, stdout)) != 1 {
		t.Errorf("с --repo ожидалась одна строка:\n%s", stdout)
	}

	// нечего упаковывать
	only, _ := newWorkspace(t, []string{"x"})

	if code, _, errOut = run(t, only, "bundle", "create", "-o", filepath.Join(t.TempDir(), "n.tar.gz")); code != ExitUsage || !strings.Contains(errOut, "нет клонированных") {
		t.Errorf("нет клонов: код %d\n%s", code, errOut)
	}
}

func TestBundleState(t *testing.T) {
	a, _ := newWorkspace(t, []string{"api", "lib"}, "api")
	gittest.Run(t, repoDir(a, "api"), "tag", "t1")

	code, out, errOut := run(t, a, "bundle", "state", "-o", "-")
	if code != ExitOK {
		t.Fatalf("код %d\n%s", code, errOut)
	}

	st, err := bundle.ParseState("stdout", []byte(out))
	if err != nil {
		t.Fatal(err)
	}

	if st.Name != "ws" || st.Repos["api"].Branches["main"] != sha(t, repoDir(a, "api"), "main") || st.Repos["api"].Tags["t1"] == "" {
		t.Errorf("состояние: %+v", st)
	}

	if _, ok := st.Repos["lib"]; ok {
		t.Error("не клонированный lib попал в состояние")
	}

	// по умолчанию — .gir/state/state.yaml
	if code, _, errOut = run(t, a, "bundle", "state"); code != ExitOK {
		t.Fatalf("код %d\n%s", code, errOut)
	}

	if _, err = os.Stat(filepath.Join(a, ".gir", "state", "state.yaml")); err != nil {
		t.Error(err)
	}

	// состояние чужого workspace в --since — отказ
	b, _ := newWorkspace(t, []string{"api"}, "api")
	write(t, filepath.Join(b, "gir.yaml"), strings.Replace(readFile(t, filepath.Join(b, "gir.yaml")), "name: ws", "name: other", 1))

	if code, _, errOut = run(t, b, "bundle", "create", "--since", filepath.Join(a, ".gir", "state", "state.yaml"), "-o", filepath.Join(t.TempDir(), "x.tar.gz")); code != ExitUsage || !strings.Contains(errOut, "состояние workspace") {
		t.Errorf("чужое состояние: код %d\n%s", code, errOut)
	}
}

func TestInitIgnoresState(t *testing.T) {
	dir := t.TempDir()

	if code, _, errOut := run(t, dir, "init", "--repo", "a"); code != ExitOK {
		t.Fatalf("код %d\n%s", code, errOut)
	}

	if gi := readFile(t, filepath.Join(dir, ".gitignore")); !strings.Contains(gi, ".gir/") {
		t.Errorf(".gitignore без .gir/:\n%s", gi)
	}
}

func TestBundleApplyConfig(t *testing.T) {
	a, remotes := newWorkspace(t, []string{"api", "lib"}, "api", "lib")
	archive := createArchive(t, a)

	// локальный конфиг «закрытого контура»: другой адрес для api, остальное — из манифеста
	other := gittest.NewRemote(t)
	cfg := filepath.Join(t.TempDir(), "site.yaml")
	write(t, cfg, "repos:\n  api:\n    url: "+other+"\n")

	b := t.TempDir()

	code, out, errOut := run(t, b, "bundle", "apply", "--config", cfg, archive)
	if code != ExitOK {
		t.Fatalf("код %d\n%s\n%s", code, out, errOut)
	}

	if got := gittest.Run(t, repoDir(b, "api"), "remote", "get-url", "origin"); got != other {
		t.Errorf("api: origin %q, ожидался адрес из --config %q", got, other)
	}

	if got := gittest.Run(t, repoDir(b, "lib"), "remote", "get-url", "origin"); got != remotes["lib"] {
		t.Errorf("lib: origin %q", got)
	}

	if got := readFile(t, filepath.Join(b, ".gir", "config.yaml")); !strings.Contains(got, other) {
		t.Errorf(".gir/config.yaml не создан из --config:\n%s", got)
	}

	if strings.Contains(errOut, "повторите перенос с --config") {
		t.Errorf("предупреждение об адресах не нужно, когда --config задан:\n%s", errOut)
	}

	// без --config выводится предупреждение
	if _, _, errOut = run(t, t.TempDir(), "bundle", "apply", archive); !strings.Contains(errOut, "повторите перенос с --config") {
		t.Errorf("нет предупреждения об адресах:\n%s", errOut)
	}

	// в существующем workspace и с неверным файлом --config не принимается
	if code, _, errOut = run(t, a, "bundle", "apply", "--config", cfg, archive); code != ExitUsage || !strings.Contains(errOut, "только к пустому каталогу") {
		t.Errorf("существующий workspace: код %d\n%s", code, errOut)
	}

	bad := filepath.Join(t.TempDir(), "bad.yaml")
	write(t, bad, "oops: 1\n")

	empty := t.TempDir()
	if code, _, _ = run(t, empty, "bundle", "apply", "--config", bad, archive); code != ExitUsage {
		t.Errorf("неверный конфиг: код %d", code)
	}

	if entries, _ := os.ReadDir(empty); len(entries) != 0 {
		t.Errorf("каталог изменён после отказа: %v", entries)
	}
}
