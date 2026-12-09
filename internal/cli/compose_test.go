package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/week-book/gir/internal/gittest"
)

// useFakeDocker подменяет docker скриптом, который отвечает на `compose version`
// и `info`, а остальные вызовы пишет в лог. Возвращает путь к логу.
func useFakeDocker(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	bin := filepath.Join(dir, "docker")
	log := filepath.Join(dir, "calls.log")

	write(t, bin, `#!/bin/sh
if [ "$1" = compose ] && [ "$2" = version ]; then echo "${FAKE_COMPOSE_VERSION:-v5.0.2}"; exit 0; fi
if [ "$1" = info ]; then
  if [ -n "$FAKE_INFO_ERR" ]; then echo "$FAKE_INFO_ERR" >&2; exit 1; fi
  echo 29.0.0; exit 0
fi
{ echo "pwd:$(pwd)"; for a in "$@"; do echo "arg:$a"; done; echo ---; } >> "`+log+`"
echo "fake out"
exit "${FAKE_EXIT:-0}"
`)

	if err := os.Chmod(bin, 0o700); err != nil { //nolint:gosec // тестовый скрипт
		t.Fatal(err)
	}

	old := dockerBin
	dockerBin = bin

	t.Cleanup(func() { dockerBin = old })

	return log
}

// calls возвращает вызовы docker из лога: по одному элементу на вызов, аргументы через пробел.
func calls(t *testing.T, log string) []string {
	t.Helper()

	data, err := os.ReadFile(log) //nolint:gosec // тестовый лог
	if os.IsNotExist(err) {
		return nil
	}

	if err != nil {
		t.Fatal(err)
	}

	var out []string

	for _, block := range strings.Split(strings.TrimSpace(string(data)), "\n---") {
		if strings.TrimSpace(block) == "" || strings.TrimSpace(block) == "---" {
			continue
		}

		var args []string

		for _, l := range strings.Split(strings.TrimSpace(block), "\n") {
			if a, ok := strings.CutPrefix(l, "arg:"); ok {
				args = append(args, a)
			}
		}

		out = append(out, strings.Join(args, " "))
	}

	return out
}

const twoServices = "services:\n  api:\n    build: ./repos/api\n  web:\n    build:\n      context: ./repos/web\n"

// composeWorkspace — workspace из двух репозиториев с Dockerfile и compose-файлом.
func composeWorkspace(t *testing.T) string {
	t.Helper()

	gittest.Isolate(t)

	root := t.TempDir()
	write(t, filepath.Join(root, "gir.yaml"), "version: 1\nname: demo\nrepos:\n  api:\n    url: /x/api.git\n  web:\n    url: /x/web.git\n")
	write(t, filepath.Join(root, "repos", "api", "Dockerfile"), "FROM scratch\nEXPOSE 8080\n")
	write(t, filepath.Join(root, "repos", "web", "Dockerfile"), "FROM scratch\nEXPOSE 8080\n")
	write(t, filepath.Join(root, "docker-compose.yml"), twoServices)

	return root
}

func TestUp(t *testing.T) {
	log := useFakeDocker(t)
	root := composeWorkspace(t)
	write(t, filepath.Join(root, ".env.example"), "API_PORT=8080\n")

	code, out, errOut := run(t, root, "up")
	if code != ExitOK {
		t.Fatalf("код %d, stderr: %s", code, errOut)
	}

	want := "compose -p demo -f " + filepath.Join(root, "docker-compose.yml") + " --env-file " + filepath.Join(root, ".env") + " up --build -d"
	if got := calls(t, log); len(got) != 1 || got[0] != want {
		t.Errorf("вызовы docker: %q, ожидалось %q", got, want)
	}

	if !strings.Contains(out, "fake out") || !strings.Contains(errOut, "создан .env из .env.example") || !strings.Contains(errOut, "gir logs -f") {
		t.Errorf("stdout %q, stderr %q", out, errOut)
	}

	if got := readFile(t, filepath.Join(root, ".env")); got != "API_PORT=8080\n" {
		t.Errorf(".env: %q", got)
	}

	// существующий .env не перезаписывается
	write(t, filepath.Join(root, ".env"), "API_PORT=1\n")

	if code, _, _ = run(t, root, "up", "web", "--", "--force-recreate"); code != ExitOK {
		t.Fatalf("код %d", code)
	}

	if got := readFile(t, filepath.Join(root, ".env")); got != "API_PORT=1\n" {
		t.Errorf(".env перезаписан: %q", got)
	}

	if got := calls(t, log); len(got) != 2 || !strings.HasSuffix(got[1], "up --build -d web --force-recreate") {
		t.Errorf("вызовы: %q", got)
	}

	// из подкаталога корень находится подъёмом, compose запускается в корне
	if code, _, _ = run(t, filepath.Join(root, "repos", "api"), "ps"); code != ExitOK {
		t.Fatalf("ps из подкаталога: %d", code)
	}
}

func TestUpDryRun(t *testing.T) {
	log := useFakeDocker(t)
	root := composeWorkspace(t)
	write(t, filepath.Join(root, ".env.example"), "A=1\n")

	code, out, _ := run(t, root, "up", "--dry-run")
	if code != ExitOK {
		t.Fatalf("код %d", code)
	}

	if !strings.Contains(out, "план: создать "+filepath.Join(root, ".env")) || !strings.Contains(out, "план: ") || !strings.Contains(out, " compose -p demo -f ") || !strings.Contains(out, "up --build -d") {
		t.Errorf("stdout:\n%s", out)
	}

	if c := calls(t, log); c != nil {
		t.Errorf("docker не должен вызываться: %q", c)
	}

	if _, err := os.Stat(filepath.Join(root, ".env")); err == nil {
		t.Error(".env создан в режиме --dry-run")
	}
}

func TestUpPreflightErrors(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, root string)
		env   map[string]string
		want  string
	}{
		{"нет compose-файла", func(t *testing.T, root string) {
			t.Helper()
			mustRemove(t, filepath.Join(root, "docker-compose.yml"))
		}, nil, "docker-compose.yml: файла нет (создать: gir init --compose)"},
		{"репо не клонирован", func(t *testing.T, root string) {
			t.Helper()
			mustRemove(t, filepath.Join(root, "repos", "web"))
		}, nil, "web: репозиторий web не клонирован: выполните `gir sync --repo web`"},
		{"репо — пустой каталог", func(t *testing.T, root string) {
			t.Helper()
			mustRemove(t, filepath.Join(root, "repos", "web", "Dockerfile"))
		}, nil, "репозиторий web не клонирован"},
		{"нет Dockerfile", func(t *testing.T, root string) {
			t.Helper()
			write(t, filepath.Join(root, "repos", "web", "README.md"), "x\n")
			mustRemove(t, filepath.Join(root, "repos", "web", "Dockerfile"))
		}, nil, "web: в репозитории web нет Dockerfile"},
		{"docker не запущен", nil, map[string]string{"FAKE_INFO_ERR": "Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?"}, "docker не запущен"},
		{"нет прав на docker", nil, map[string]string{"FAKE_INFO_ERR": "permission denied while trying to connect"}, "группу docker"},
		{"compose v1", nil, map[string]string{"FAKE_COMPOSE_VERSION": "1.29.2"}, "нужен Compose v2"},
		{"явный env_file без шаблона", func(t *testing.T, root string) {
			t.Helper()
			write(t, filepath.Join(root, "gir.yaml"), readFile(t, filepath.Join(root, "gir.yaml"))+"compose:\n  env_file: .env.prod\n")
		}, nil, ".env.prod не найден и нет шаблона .env.prod.example"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			log := useFakeDocker(t)
			root := composeWorkspace(t)

			for k, v := range tc.env {
				t.Setenv(k, v)
			}

			if tc.setup != nil {
				tc.setup(t, root)
			}

			code, _, errOut := run(t, root, "up")
			if code != ExitUsage || !strings.Contains(errOut, tc.want) {
				t.Errorf("код %d, stderr:\n%s\nожидалось %q", code, errOut, tc.want)
			}

			if c := calls(t, log); c != nil {
				t.Errorf("до проверок docker compose не должен запускаться: %q", c)
			}
		})
	}
}

func mustRemove(t *testing.T, p string) {
	t.Helper()

	if err := os.RemoveAll(p); err != nil {
		t.Fatal(err)
	}

	if strings.HasSuffix(p, "web") {
		if err := os.MkdirAll(p, 0o750); err != nil { // каталог остаётся пустым, как после неудачного clone
			t.Fatal(err)
		}
	}
}

func TestUpNoDocker(t *testing.T) {
	root := composeWorkspace(t)

	old := dockerBin
	dockerBin = "definitely-not-docker"

	t.Cleanup(func() { dockerBin = old })

	if code, _, errOut := run(t, root, "up"); code != ExitUsage || !strings.Contains(errOut, "docker не найден") {
		t.Errorf("код %d, stderr: %s", code, errOut)
	}
}

func TestComposeFailureExitCode(t *testing.T) {
	useFakeDocker(t)
	root := composeWorkspace(t)

	t.Setenv("FAKE_EXIT", "3")

	code, _, errOut := run(t, root, "up")
	if code != ExitFailed || !strings.Contains(errOut, "код возврата 3") {
		t.Errorf("код %d, stderr: %s", code, errOut)
	}
}

func TestDown(t *testing.T) {
	log := useFakeDocker(t)
	root := composeWorkspace(t)
	write(t, filepath.Join(root, ".env.example"), "A=1\n")

	// down не создаёт .env и не передаёт отсутствующий файл
	if code, _, errOut := run(t, root, "down"); code != ExitOK {
		t.Fatalf("код %d, stderr: %s", code, errOut)
	}

	if got := calls(t, log); len(got) != 1 || got[0] != "compose -p demo -f "+filepath.Join(root, "docker-compose.yml")+" down" {
		t.Errorf("вызовы: %q", got)
	}

	if _, err := os.Stat(filepath.Join(root, ".env")); err == nil {
		t.Error("down создал .env")
	}

	// тома удаляются только явно и с подтверждением; без терминала — код 2
	for _, args := range [][]string{{"down", "--volumes"}, {"down", "--", "-v"}} {
		code, _, errOut := run(t, root, args...)
		if code != ExitUsage || !strings.Contains(errOut, "--yes") {
			t.Errorf("%v: код %d, stderr: %s", args, code, errOut)
		}
	}

	if len(calls(t, log)) != 1 {
		t.Errorf("down с томами выполнился без подтверждения: %q", calls(t, log))
	}

	if code, _, _ := run(t, root, "down", "--volumes", "--yes"); code != ExitOK {
		t.Fatalf("код %d", code)
	}

	if got := calls(t, log); len(got) != 2 || !strings.HasSuffix(got[1], "down --volumes") {
		t.Errorf("вызовы: %q", got)
	}

	// --dry-run подтверждения не требует и docker не вызывает
	code, out, _ := run(t, root, "down", "--volumes", "--dry-run")
	if code != ExitOK || !strings.Contains(out, " compose -p demo -f ") || len(calls(t, log)) != 2 {
		t.Errorf("dry-run: код %d, stdout %q", code, out)
	}
}

func TestDownConfirmation(t *testing.T) {
	log := useFakeDocker(t)
	root := composeWorkspace(t)

	old := isTerminal
	isTerminal = func(io.Reader) bool { return true }

	t.Cleanup(func() { isTerminal = old })

	t.Chdir(root)

	var o, e bytes.Buffer

	if code := RunIn("test", []string{"down", "--volumes"}, strings.NewReader("n\n"), &o, &e); code != ExitOK {
		t.Fatalf("отказ: код %d, stderr %s", code, e.String())
	}

	if !strings.Contains(e.String(), "Удалить тома системы demo?") || !strings.Contains(e.String(), "отменено") || calls(t, log) != nil {
		t.Errorf("stderr %q, вызовы %q", e.String(), calls(t, log))
	}

	e.Reset()

	if code := RunIn("test", []string{"down", "--volumes"}, strings.NewReader("y\n"), &o, &e); code != ExitOK {
		t.Fatalf("согласие: код %d, stderr %s", code, e.String())
	}

	if got := calls(t, log); len(got) != 1 || !strings.HasSuffix(got[0], "down --volumes") {
		t.Errorf("вызовы: %q", got)
	}
}

func TestPsAndLogs(t *testing.T) {
	log := useFakeDocker(t)
	root := composeWorkspace(t)
	write(t, filepath.Join(root, ".env"), "A=1\n")

	for _, args := range [][]string{{"ps", "--", "-a"}, {"logs", "-f", "--tail", "50", "api"}, {"logs"}} {
		if code, _, errOut := run(t, root, args...); code != ExitOK {
			t.Fatalf("%v: код %d, stderr: %s", args, code, errOut)
		}
	}

	prefix := "compose -p demo -f " + filepath.Join(root, "docker-compose.yml") + " --env-file " + filepath.Join(root, ".env") + " "
	want := []string{prefix + "ps -a", prefix + "logs --follow --tail 50 api", prefix + "logs"}

	got := calls(t, log)
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("вызовы:\n%q\nожидалось:\n%q", got, want)
	}
}

func TestComposeNoWorkspace(t *testing.T) {
	useFakeDocker(t)

	if code, _, errOut := run(t, t.TempDir(), "up"); code != ExitUsage || !strings.Contains(errOut, "gir.yaml") {
		t.Errorf("код %d, stderr: %s", code, errOut)
	}
}

func TestComposeBrokenFile(t *testing.T) {
	useFakeDocker(t)
	root := composeWorkspace(t)
	write(t, filepath.Join(root, "docker-compose.yml"), "services: [oops\n")

	if code, _, errOut := run(t, root, "up"); code != ExitUsage || !strings.Contains(errOut, "docker-compose.yml") {
		t.Errorf("код %d, stderr: %s", code, errOut)
	}
}

func TestInitCompose(t *testing.T) {
	root := composeWorkspace(t)
	mustRemove(t, filepath.Join(root, "docker-compose.yml"))
	write(t, filepath.Join(root, "repos", "lib", "README.md"), "библиотека без Dockerfile\n")
	write(t, filepath.Join(root, "gir.yaml"), "version: 1\nname: demo\nrepos:\n  api:\n    url: /x/api.git\n  web:\n    url: /x/web.git\n  lib:\n    url: /x/lib.git\n  absent:\n    url: /x/absent.git\n")
	write(t, filepath.Join(root, ".gitignore"), "repos/\n")

	manifestBefore := readFile(t, filepath.Join(root, "gir.yaml"))

	code, out, errOut := run(t, root, "init", "--compose", "--dry-run")
	if code != ExitOK || !strings.Contains(out, "# --- docker-compose.yml ---") || !strings.Contains(out, "# --- .env.example ---") {
		t.Fatalf("dry-run: код %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}

	if _, err := os.Stat(filepath.Join(root, "docker-compose.yml")); err == nil {
		t.Fatal("--dry-run создал файл")
	}

	code, _, errOut = run(t, root, "init", "--compose")
	if code != ExitOK {
		t.Fatalf("код %d, stderr: %s", code, errOut)
	}

	for _, want := range []string{"создан docker-compose.yml (сервисов: 2)", "создан .env.example", "без Dockerfile в корне (в compose не включены): lib", "не клонированы (Dockerfile не проверялся): absent", ".gitignore: добавлено .gir/, .env"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("в stderr нет %q:\n%s", want, errOut)
		}
	}

	c := readFile(t, filepath.Join(root, "docker-compose.yml"))
	for _, want := range []string{"  api:\n    build:\n      context: ./repos/api\n", `"${API_PORT:-8080}:8080"`, `"${WEB_PORT:-8081}:8080"`} {
		if !strings.Contains(c, want) {
			t.Errorf("в docker-compose.yml нет %q:\n%s", want, c)
		}
	}

	if strings.Contains(c, "lib:") {
		t.Errorf("репозиторий без Dockerfile попал в compose:\n%s", c)
	}

	if e := readFile(t, filepath.Join(root, ".env.example")); !strings.Contains(e, "API_PORT=8080\n") || !strings.Contains(e, "WEB_PORT=8081\n") {
		t.Errorf(".env.example:\n%s", e)
	}

	if readFile(t, filepath.Join(root, "gir.yaml")) != manifestBefore {
		t.Error("манифест изменён")
	}

	// сгенерированное проходит предпроверки up
	log := useFakeDocker(t)
	write(t, filepath.Join(root, "gir.yaml"), strings.Replace(manifestBefore, "  lib:\n    url: /x/lib.git\n  absent:\n    url: /x/absent.git\n", "", 1))

	if code, _, errOut = run(t, root, "up"); code != ExitOK {
		t.Fatalf("up по сгенерированному: код %d, stderr: %s", code, errOut)
	}

	if len(calls(t, log)) != 1 {
		t.Errorf("вызовы: %q", calls(t, log))
	}

	// повторный запуск ничего не перезаписывает
	write(t, filepath.Join(root, "docker-compose.yml"), "services: {}\n")

	code, _, errOut = run(t, root, "init", "--compose")
	if code != ExitOK || !strings.Contains(errOut, "docker-compose.yml уже существует и не изменён") || readFile(t, filepath.Join(root, "docker-compose.yml")) != "services: {}\n" {
		t.Errorf("повторный запуск: код %d, stderr: %s", code, errOut)
	}

	// без --compose существующий манифест по-прежнему защищён
	if code, _, _ = run(t, root, "init"); code != ExitUsage {
		t.Errorf("init поверх манифеста: код %d", code)
	}
}

func TestInitComposeNewWorkspaceAndSubdir(t *testing.T) {
	gittest.Isolate(t)

	dir := t.TempDir()
	write(t, filepath.Join(dir, "repos", "api", "Dockerfile"), "FROM scratch\nEXPOSE 9000\n")

	// новый манифест и compose за один вызов; compose-файл лежит в подкаталоге
	code, _, errOut := run(t, dir, "init", "--repo", "api", "--url", "/x/{repo}.git", "--compose")
	if code != ExitOK {
		t.Fatalf("код %d, stderr: %s", code, errOut)
	}

	if !strings.Contains(readFile(t, filepath.Join(dir, "docker-compose.yml")), "context: ./repos/api") {
		t.Errorf("docker-compose.yml:\n%s", readFile(t, filepath.Join(dir, "docker-compose.yml")))
	}

	sub := t.TempDir()
	write(t, filepath.Join(sub, "gir.yaml"), "version: 1\nname: s\nrepos:\n  api:\n    url: /x/api.git\ncompose:\n  files: [deploy/compose.yml]\n  env_file: .env.local\n")
	write(t, filepath.Join(sub, "repos", "api", "Dockerfile"), "FROM scratch\nEXPOSE 80\n")
	write(t, filepath.Join(sub, ".env.local.example"), "СВОЁ=1\n")

	if code, _, errOut = run(t, sub, "init", "--compose"); code != ExitOK {
		t.Fatalf("код %d, stderr: %s", code, errOut)
	}

	if c := readFile(t, filepath.Join(sub, "deploy", "compose.yml")); !strings.Contains(c, "context: ../repos/api") {
		t.Errorf("deploy/compose.yml:\n%s", c)
	}

	if !strings.Contains(errOut, ".env.local.example уже существует и не изменён") || readFile(t, filepath.Join(sub, ".env.local.example")) != "СВОЁ=1\n" {
		t.Errorf("stderr: %s", errOut)
	}

	if !strings.Contains(readFile(t, filepath.Join(sub, ".gitignore")), ".env.local") {
		t.Errorf(".gitignore:\n%s", readFile(t, filepath.Join(sub, ".gitignore")))
	}

	// проверка сборки учитывает каталог compose-файла
	useFakeDocker(t)

	if code, _, errOut = run(t, sub, "up"); code != ExitOK {
		t.Errorf("up: код %d, stderr: %s", code, errOut)
	}
}

func TestInitComposeNothingToGenerate(t *testing.T) {
	gittest.Isolate(t)

	dir := t.TempDir()

	// манифест без репозиториев
	code, _, errOut := run(t, dir, "init", "--compose")
	if code != ExitOK || !strings.Contains(errOut, "docker-compose.yml не создан: в манифесте нет репозиториев") {
		t.Errorf("код %d, stderr: %s", code, errOut)
	}

	// репозитории есть, Dockerfile нет
	write(t, filepath.Join(dir, "gir.yaml"), "version: 1\nname: n\nrepos:\n  lib:\n    url: /x/lib.git\n")
	write(t, filepath.Join(dir, "repos", "lib", "README.md"), "x\n")

	code, _, errOut = run(t, dir, "init", "--compose")
	if code != ExitOK || !strings.Contains(errOut, "docker-compose.yml не создан: не найдено ни одного репозитория с Dockerfile") {
		t.Errorf("код %d, stderr: %s", code, errOut)
	}

	if _, err := os.Stat(filepath.Join(dir, "docker-compose.yml")); err == nil {
		t.Error("файл создан без сервисов")
	}

	// битый манифест при --compose — ошибка конфигурации
	write(t, filepath.Join(dir, "gir.yaml"), "version: 2\n")

	if code, _, _ = run(t, dir, "init", "--compose"); code != ExitUsage {
		t.Errorf("битый манифест: код %d", code)
	}
}

func TestInitComposeDryRunNewManifest(t *testing.T) {
	gittest.Isolate(t)

	dir := t.TempDir()
	write(t, filepath.Join(dir, "repos", "api", "Dockerfile"), "FROM scratch\nEXPOSE 80\n")

	code, out, _ := run(t, dir, "init", "--repo", "api", "--compose", "--dry-run")
	if code != ExitOK || !strings.Contains(out, "version: 1") || !strings.Contains(out, "# --- docker-compose.yml ---") {
		t.Errorf("код %d, stdout:\n%s", code, out)
	}

	if _, err := os.Stat(filepath.Join(dir, "gir.yaml")); err == nil {
		t.Error("--dry-run создал манифест")
	}
}

func TestDoctorCompose(t *testing.T) {
	useFakeDocker(t)
	root := composeWorkspace(t)
	write(t, filepath.Join(root, ".env.example"), "A=1\n")

	norm := func(s string) string { return strings.Join(strings.Fields(s), " ") }

	_, out, _ := run(t, root, "doctor")
	if o := norm(out); !strings.Contains(o, "docker daemon ok работает, сервер 29.0.0") || !strings.Contains(o, "compose ok docker-compose.yml; нет .env: gir up создаст его из .env.example") {
		t.Errorf("doctor:\n%s", out)
	}

	write(t, filepath.Join(root, ".env"), "A=1\n")

	if _, out, _ = run(t, root, "doctor"); !strings.Contains(norm(out), "compose ok docker-compose.yml; .env") {
		t.Errorf("doctor с .env:\n%s", out)
	}

	mustRemove(t, filepath.Join(root, "repos", "web"))

	if _, out, _ = run(t, root, "doctor"); !strings.Contains(norm(out), "compose warn web: репозиторий web не клонирован") {
		t.Errorf("doctor без клона:\n%s", out)
	}

	write(t, filepath.Join(root, "docker-compose.yml"), "services: [oops\n")

	if _, out, _ = run(t, root, "doctor"); !strings.Contains(norm(out), "compose warn docker-compose.yml: не удалось разобрать") {
		t.Errorf("doctor с битым compose:\n%s", out)
	}

	// демон не запущен — предупреждение, а не ошибка
	t.Setenv("FAKE_INFO_ERR", "Cannot connect to the Docker daemon")

	// (адреса репозиториев в тесте недоступны, поэтому общий код 1 — нас интересует строка демона)
	_, out, _ = run(t, root, "doctor")
	if !strings.Contains(norm(out), "docker daemon warn демон docker недоступен — docker не запущен") {
		t.Errorf("doctor без демона:\n%s", out)
	}
}
