//go:build docker

package cli

// Интеграционный тест gir up / gir down на настоящем docker. Запускается явно:
//
//	go test -tags docker -run TestDockerUpDown ./internal/cli/
//
// Без работающего docker compose v2 тест пропускается. Сеть не нужна: образы
// собираются «с нуля» (FROM scratch) вокруг маленького статического бинарника.

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/week-book/gir/internal/compose"
)

const tinyService = `package main

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	fmt.Println("ready:", os.Args[1])

	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGTERM, syscall.SIGINT)
	<-c
}
`

const tinyDockerfile = `FROM scratch
COPY app /app
EXPOSE 8080
ENTRYPOINT ["/app", "%s"]
`

// freePort возвращает свободный порт хоста.
func freePort(t *testing.T) int {
	t.Helper()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = l.Close() }()

	return l.Addr().(*net.TCPAddr).Port
}

// buildTinyService собирает статический бинарник, который печатает ready и ждёт SIGTERM.
func buildTinyService(t *testing.T) string {
	t.Helper()

	src := t.TempDir()
	write(t, filepath.Join(src, "go.mod"), "module tiny\n\ngo 1.24\n")
	write(t, filepath.Join(src, "main.go"), tinyService)

	bin := filepath.Join(t.TempDir(), "app")

	cmd := exec.CommandContext(t.Context(), "go", "build", "-o", bin, ".") //nolint:gosec // тестовая сборка
	cmd.Dir = src
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOFLAGS=")

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("сборка тестового сервиса: %v\n%s", err, out)
	}

	return bin
}

func TestDockerUpDown(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()

	if err := compose.Preflight(ctx, "docker"); err != nil {
		t.Skipf("docker недоступен: %v", err)
	}

	app := buildTinyService(t)
	project := "girit" + strconv.Itoa(os.Getpid())

	root := t.TempDir()
	write(t, filepath.Join(root, "gir.yaml"), "version: 1\nname: "+project+"\nrepos:\n  alpha:\n    url: /x/alpha.git\n  beta:\n    url: /x/beta.git\n")

	for _, name := range []string{"alpha", "beta"} {
		dir := filepath.Join(root, "repos", name)
		write(t, filepath.Join(dir, "Dockerfile"), fmt.Sprintf(tinyDockerfile, name))

		data, err := os.ReadFile(app) //nolint:gosec // собранный тестом бинарник
		if err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(filepath.Join(dir, "app"), data, 0o700); err != nil { //nolint:gosec // исполняемый файл для образа
			t.Fatal(err)
		}
	}

	// что бы ни случилось, не оставляем контейнеры и образы теста
	t.Cleanup(func() {
		// -f нужен, чтобы compose знал, какие образы проекта удалять
		c := exec.CommandContext(context.Background(), "docker", "compose", "-p", project, "-f", filepath.Join(root, "docker-compose.yml"), //nolint:gosec // очистка теста
			"down", "--volumes", "--rmi", "local", "--timeout", "1")
		c.Dir = root
		_ = c.Run()
	})

	// compose-файл генерирует сама gir; порты хоста подменяем свободными в .env
	if code, _, errOut := run(t, root, "init", "--compose"); code != ExitOK {
		t.Fatalf("init --compose: код %d, stderr: %s", code, errOut)
	}

	write(t, filepath.Join(root, ".env"), fmt.Sprintf("ALPHA_PORT=%d\nBETA_PORT=%d\n", freePort(t), freePort(t)))

	if code, out, errOut := run(t, root, "up"); code != ExitOK {
		t.Fatalf("up: код %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}

	code, out, errOut := run(t, root, "ps", "--", "--format", "json")
	if code != ExitOK || strings.Count(out, `"State":"running"`) != 2 {
		t.Fatalf("ps: код %d, ожидались 2 работающих сервиса\nstdout: %s\nstderr: %s", code, out, errOut)
	}

	code, out, errOut = run(t, root, "logs", "--", "--no-color")
	if code != ExitOK || !strings.Contains(out, "ready: alpha") || !strings.Contains(out, "ready: beta") {
		t.Errorf("logs: код %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}

	if code, out, errOut = run(t, root, "down"); code != ExitOK {
		t.Fatalf("down: код %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}

	code, out, errOut = run(t, root, "ps", "--", "-q")
	if code != ExitOK || strings.TrimSpace(out) != "" {
		t.Errorf("после down остались контейнеры: код %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
}
