package compose

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// fakeDocker создаёт скрипт docker: отвечает на `compose version` и `info`,
// остальные вызовы записывает в лог (каталог и аргументы).
func fakeDocker(t *testing.T) (bin, log string) {
	t.Helper()

	dir := t.TempDir()
	bin = filepath.Join(dir, "docker")
	log = filepath.Join(dir, "calls.log")

	write(t, bin, `#!/bin/sh
if [ "$1" = compose ] && [ "$2" = version ]; then echo "${FAKE_COMPOSE_VERSION:-v5.0.2}"; exit 0; fi
if [ "$1" = info ]; then
  if [ -n "$FAKE_INFO_ERR" ]; then echo "$FAKE_INFO_ERR" >&2; exit 1; fi
  echo 29.0.0; exit 0
fi
{ echo "pwd:$(pwd)"; for a in "$@"; do echo "arg:$a"; done; echo ---; } >> "`+log+`"
echo "fake out"
echo "fake err" >&2
exit "${FAKE_EXIT:-0}"
`)

	if err := os.Chmod(bin, 0o700); err != nil { //nolint:gosec // тестовый скрипт
		t.Fatal(err)
	}

	return bin, log
}

func TestArgs(t *testing.T) {
	c := Config{Project: "share", Files: []string{"/w/a.yml", "/w/b.yml"}, EnvFile: "/w/.env"}

	if got, want := c.Args("up"), []string{"compose", "-p", "share", "-f", "/w/a.yml", "-f", "/w/b.yml", "--env-file", "/w/.env", "up", "--build", "-d"}; !reflect.DeepEqual(got, want) {
		t.Errorf("up: %v", got)
	}

	c.EnvFile = ""

	if got, want := c.Args("logs", "--follow", "api"), []string{"compose", "-p", "share", "-f", "/w/a.yml", "-f", "/w/b.yml", "logs", "--follow", "api"}; !reflect.DeepEqual(got, want) {
		t.Errorf("logs: %v", got)
	}

	if got := c.Command("ps"); got != "docker compose -p share -f /w/a.yml -f /w/b.yml ps" {
		t.Errorf("Command: %q", got)
	}
}

func TestRun(t *testing.T) {
	bin, log := fakeDocker(t)
	root := t.TempDir()
	c := Config{Bin: bin, Project: "p", Dir: root, Files: []string{filepath.Join(root, "c.yml")}}

	var out, errOut bytes.Buffer

	if err := c.Run(t.Context(), IO{Out: &out, Err: &errOut}, "ps", "-a"); err != nil {
		t.Fatal(err)
	}

	if out.String() != "fake out\n" || errOut.String() != "fake err\n" {
		t.Errorf("stdout %q, stderr %q", out.String(), errOut.String())
	}

	data, _ := os.ReadFile(log) //nolint:gosec // тестовый лог
	if !strings.Contains(string(data), "pwd:"+root+"\n") || !strings.HasSuffix(strings.TrimSpace(string(data)), "arg:ps\narg:-a\n---") {
		t.Errorf("лог:\n%s", data)
	}

	t.Setenv("FAKE_EXIT", "7")

	var ee *ExitError
	if err := c.Run(t.Context(), IO{Out: &out, Err: &errOut}, "ps"); !errors.As(err, &ee) || ee.Code != 7 || !strings.Contains(ee.Error(), "7") {
		t.Errorf("ожидался ExitError с кодом 7, получено %v", err)
	}

	bad := Config{Bin: filepath.Join(root, "nope"), Project: "p"}
	if err := bad.Run(t.Context(), IO{Out: &out, Err: &errOut}, "ps"); err == nil || errors.As(err, &ee) {
		t.Errorf("запуск несуществующего docker: %v", err)
	}
}

func TestPreflight(t *testing.T) {
	bin, _ := fakeDocker(t)

	if err := Preflight(t.Context(), bin); err != nil {
		t.Fatalf("исправный docker: %v", err)
	}

	cases := []struct {
		name string
		env  map[string]string
		bin  string
		want string
	}{
		{"нет docker", nil, filepath.Join(t.TempDir(), "absent"), "docker не найден"},
		{"compose v1", map[string]string{"FAKE_COMPOSE_VERSION": "1.29.2"}, bin, "нужен Compose v2"},
		{"демон не запущен", map[string]string{"FAKE_INFO_ERR": "Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?"}, bin, "docker не запущен"},
		{"нет прав", map[string]string{"FAKE_INFO_ERR": "permission denied while trying to connect to the Docker daemon socket"}, bin, "группу docker"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for k, v := range tc.env {
				t.Setenv(k, v)
			}

			err := Preflight(t.Context(), tc.bin)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("ожидалось %q, получено %v", tc.want, err)
			}
		})
	}

	// docker есть, но без плагина compose
	noPlugin := filepath.Join(t.TempDir(), "docker")
	write(t, noPlugin, "#!/bin/sh\nexit 1\n")

	if err := os.Chmod(noPlugin, 0o700); err != nil { //nolint:gosec // тестовый скрипт
		t.Fatal(err)
	}

	if err := Preflight(t.Context(), noPlugin); err == nil || !strings.Contains(err.Error(), "плагин docker compose") {
		t.Errorf("без плагина: %v", err)
	}
}

func TestServerVersion(t *testing.T) {
	bin, _ := fakeDocker(t)

	v, err := ServerVersion(t.Context(), bin)
	if err != nil || v != "29.0.0" {
		t.Errorf("%q, %v", v, err)
	}
}

func TestCheckFiles(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "ok.yml"), "services: {}\n")

	if err := os.Mkdir(filepath.Join(root, "dir.yml"), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := CheckFiles([]string{filepath.Join(root, "ok.yml")}, root, "подсказка"); err != nil {
		t.Errorf("существующий файл: %v", err)
	}

	err := CheckFiles([]string{filepath.Join(root, "ok.yml"), filepath.Join(root, "no.yml"), filepath.Join(root, "dir.yml")}, root, "создать: gir init --compose")
	if err == nil {
		t.Fatal("ожидалась ошибка")
	}

	for _, want := range []string{"no.yml: файла нет", "dir.yml: это каталог", "(создать: gir init --compose)"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("в %q нет %q", err, want)
		}
	}

	if strings.Contains(err.Error(), root) {
		t.Errorf("пути должны быть относительными: %v", err)
	}
}

func TestPlanEnv(t *testing.T) {
	t.Run("файла нет и не нужен", func(t *testing.T) {
		p, err := PlanEnv(t.TempDir(), "", true)
		if err != nil || p != (EnvPlan{}) {
			t.Errorf("%+v, %v", p, err)
		}
	})

	t.Run("есть .env", func(t *testing.T) {
		root := t.TempDir()
		write(t, filepath.Join(root, ".env"), "A=1\n")

		p, err := PlanEnv(root, "", true)
		if err != nil || p.Path != filepath.Join(root, ".env") || p.Create || p.Example != "" {
			t.Errorf("%+v, %v", p, err)
		}
	})

	t.Run("есть шаблон", func(t *testing.T) {
		root := t.TempDir()
		write(t, filepath.Join(root, ".env.example"), "A=1\n")

		p, err := PlanEnv(root, "", false)
		if err != nil || !p.Create || p.Path != filepath.Join(root, ".env") {
			t.Fatalf("%+v, %v", p, err)
		}

		if err := p.Apply(); err != nil {
			t.Fatal(err)
		}

		if got, _ := os.ReadFile(p.Path); string(got) != "A=1\n" { //nolint:gosec // тестовый путь
			t.Errorf("содержимое %q", got)
		}

		// повторное применение не перезаписывает
		write(t, p.Path, "A=2\n")

		if err := p.Apply(); err != nil {
			t.Fatal(err)
		}

		if got, _ := os.ReadFile(p.Path); string(got) != "A=2\n" { //nolint:gosec // тестовый путь
			t.Errorf("файл перезаписан: %q", got)
		}
	})

	t.Run("явный файл без шаблона", func(t *testing.T) {
		root := t.TempDir()

		if _, err := PlanEnv(root, ".env.prod", true); err == nil || !strings.Contains(err.Error(), ".env.prod.example") {
			t.Errorf("up: %v", err)
		}

		if p, err := PlanEnv(root, ".env.prod", false); err != nil || p != (EnvPlan{}) {
			t.Errorf("не up: %+v, %v", p, err)
		}
	})

	t.Run("Apply без Create ничего не делает", func(t *testing.T) {
		if err := (EnvPlan{}).Apply(); err != nil {
			t.Error(err)
		}
	})

	t.Run("шаблон исчез", func(t *testing.T) {
		if err := (EnvPlan{Create: true, Example: "/nonexistent/x", Path: "/nonexistent/y"}).Apply(); err == nil {
			t.Error("ожидалась ошибка чтения шаблона")
		}
	})
}

func TestCheckBuilds(t *testing.T) {
	root := t.TempDir()
	repos := []RepoDir{
		{"api", filepath.Join(root, "repos", "api")},
		{"web", filepath.Join(root, "repos", "web")},
		{"job", filepath.Join(root, "repos", "job")},
		{"lib", filepath.Join(root, "repos", "lib")},
	}

	write(t, filepath.Join(repos[0].Dir, "Dockerfile"), "FROM scratch\n")
	write(t, filepath.Join(repos[2].Dir, "docker", "Dockerfile.prod"), "FROM scratch\n")
	write(t, filepath.Join(repos[3].Dir, "README.md"), "x\n")

	if err := os.MkdirAll(repos[1].Dir, 0o750); err != nil { // пустой каталог: репо не клонирован
		t.Fatal(err)
	}

	write(t, filepath.Join(root, "docker-compose.yml"), `
services:
  api:
    build: ./repos/api
  web:
    build:
      context: ./repos/web
  job:
    build:
      context: ./repos/job
      dockerfile: docker/Dockerfile.prod
  lib:
    build:
      context: ./repos/lib
  ghost:
    build: ./repos/ghost
  elsewhere:
    build: ./tools/missing
  remote:
    build: https://github.com/x/y.git
  templated:
    build: ${CTX:-./nowhere}
  inline:
    build:
      context: ./repos/lib
      dockerfile_inline: "FROM scratch"
  image-only:
    image: redis
`)
	write(t, filepath.Join(root, "override.yml"), `
services:
  api:
    build: ./repos/ghost
  extra:
    build:
      context: ./repos/lib
      dockerfile: Missing.Dockerfile
`)

	files := []string{filepath.Join(root, "docker-compose.yml"), filepath.Join(root, "override.yml")}

	problems, err := CheckBuilds(files, repos)
	if err != nil {
		t.Fatal(err)
	}

	got := map[string]string{}
	for _, p := range problems {
		got[p.Service] = p.Msg
	}

	want := map[string]string{
		"web":       "репозиторий web не клонирован: выполните `gir sync --repo web`",
		"lib":       "в репозитории lib нет Dockerfile: добавьте его или поправьте build в compose-файле",
		"ghost":     "каталог контекста сборки ./repos/ghost не найден",
		"api":       "каталог контекста сборки ./repos/ghost не найден", // override.yml заменяет build
		"elsewhere": "каталог контекста сборки ./tools/missing не найден",
		"extra":     "в репозитории lib нет Missing.Dockerfile",
	}

	for svc, frag := range want {
		if !strings.Contains(got[svc], frag) {
			t.Errorf("%s: %q, ожидалось %q", svc, got[svc], frag)
		}
	}

	// ghost не входит в repos, поэтому «каталог не найден»; остальные — без замечаний
	for _, svc := range []string{"job", "remote", "templated", "inline", "image-only"} {
		if _, bad := got[svc]; bad {
			t.Errorf("%s: неожиданная проблема %q", svc, got[svc])
		}
	}

	if msg := FormatProblems(problems); !strings.HasPrefix(msg, "сборка невозможна:\n  - ") {
		t.Errorf("FormatProblems: %q", msg)
	}
}

func TestCheckBuildsErrors(t *testing.T) {
	root := t.TempDir()

	if p, err := CheckBuilds(nil, nil); p != nil || err != nil {
		t.Errorf("без файлов: %v, %v", p, err)
	}

	if _, err := CheckBuilds([]string{filepath.Join(root, "none.yml")}, nil); err == nil {
		t.Error("несуществующий файл")
	}

	write(t, filepath.Join(root, "bad.yml"), "services: [unclosed\n")

	if _, err := CheckBuilds([]string{filepath.Join(root, "bad.yml")}, nil); err == nil || !strings.Contains(err.Error(), "bad.yml") {
		t.Errorf("битый YAML: %v", err)
	}
}

func TestCheckBuildsLowercaseDockerfileAndAbsContext(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repos", "a")
	write(t, filepath.Join(repo, "dockerfile"), "FROM scratch\n")
	write(t, filepath.Join(root, "c.yml"), "services:\n  a:\n    build: "+repo+"\n")

	problems, err := CheckBuilds([]string{filepath.Join(root, "c.yml")}, []RepoDir{{"a", repo}})
	if err != nil || len(problems) != 0 {
		t.Errorf("%v, %v", problems, err)
	}
}

func TestExposedPorts(t *testing.T) {
	p := filepath.Join(t.TempDir(), "Dockerfile")
	write(t, p, "FROM x\nexpose 8080 9090/tcp 53/udp 8000-8010 $PORT\nEXPOSE 8080 70000 # 1111\n# EXPOSE 2222\nRUN echo EXPOSE 3333\nEXPOSE 3000\n")

	got, err := ExposedPorts(p)
	if err != nil {
		t.Fatal(err)
	}

	if want := []int{8080, 9090, 3000}; !reflect.DeepEqual(got, want) {
		t.Errorf("%v, ожидалось %v", got, want)
	}

	if _, err := ExposedPorts(filepath.Join(t.TempDir(), "none")); err == nil {
		t.Error("несуществующий Dockerfile")
	}
}

func TestServiceFor(t *testing.T) {
	dir := t.TempDir()

	if _, ok, err := ServiceFor("a", dir, "./repos/a"); ok || err != nil {
		t.Errorf("без Dockerfile: %v, %v", ok, err)
	}

	write(t, filepath.Join(dir, "Dockerfile"), "FROM scratch\nEXPOSE 80\n")

	svc, ok, err := ServiceFor("a", dir, "./repos/a")
	if !ok || err != nil || !reflect.DeepEqual(svc, Service{Name: "a", Context: "./repos/a", Ports: []int{80}}) {
		t.Errorf("%+v, %v, %v", svc, ok, err)
	}
}

func TestGenerate(t *testing.T) {
	g := Generate([]Service{
		{Name: "share-api", Context: "./repos/share-api", Ports: []int{8080, 9090}},
		{Name: "share_app", Context: "./repos/share_app", Ports: []int{8080}},
		{Name: "share-app", Context: "./repos/share-app", Ports: []int{80}},
		{Name: "1st", Context: "./repos/1st"},
	})

	for _, want := range []string{
		"services:\n  share-api:\n    build:\n      context: ./repos/share-api\n    ports:\n      - \"${SHARE_API_PORT:-8080}:8080\"\n      - \"${SHARE_API_PORT_9090:-9090}:9090\"\n    restart: unless-stopped\n",
		"      - \"${SHARE_APP_PORT:-8081}:8080\"\n", // конфликт 8080 → ближайший свободный
		"      - \"${SHARE_APP_PORT_2:-80}:80\"\n",   // имена переменных share_app и share-app совпали
		"  1st:\n    build:\n      context: ./repos/1st\n    restart: unless-stopped\n",
	} {
		if !strings.Contains(g.Compose, want) {
			t.Errorf("в compose нет %q:\n%s", want, g.Compose)
		}
	}

	for _, want := range []string{"SHARE_API_PORT=8080\n", "SHARE_API_PORT_9090=9090\n", "SHARE_APP_PORT=8081\n", "SHARE_APP_PORT_2=80\n"} {
		if !strings.Contains(g.EnvExample, want) {
			t.Errorf("в .env.example нет %q:\n%s", want, g.EnvExample)
		}
	}

	if strings.Contains(g.Compose, "1st:\n    build:\n      context: ./repos/1st\n    ports") {
		t.Error("у сервиса без портов не должно быть ports")
	}

	if g := Generate([]Service{{Name: "x", Context: "./x"}}); g.EnvExample != "" {
		t.Errorf("без портов шаблон окружения не нужен: %q", g.EnvExample)
	}

	if got := envName("1st", 0, 80); got != "_1ST_PORT" {
		t.Errorf("имя переменной: %q", got)
	}
}
