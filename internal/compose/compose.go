// Package compose — тонкая обёртка над `docker compose` (v2): сборка аргументов,
// запуск, предварительные проверки и работа с .env, см. docs/spec.md, «up, down, ps, logs».
package compose

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// DefaultBin — исполняемый файл docker.
const DefaultBin = "docker"

// Config описывает, как запускать docker compose для workspace.
type Config struct {
	Bin     string   // исполняемый файл docker; пусто — DefaultBin
	Project string   // имя compose-проекта (name из манифеста)
	Dir     string   // рабочий каталог запуска — корень workspace
	Files   []string // абсолютные пути compose-файлов, в порядке -f
	EnvFile string   // абсолютный путь для --env-file; пусто — флаг не передаётся
}

// IO — потоки, в которые попадает вывод docker compose.
type IO struct {
	Out, Err io.Writer
}

func (c Config) bin() string {
	if c.Bin == "" {
		return DefaultBin
	}

	return c.Bin
}

// Args возвращает аргументы docker: `compose -p <имя> -f ... [--env-file ...] <sub> <extra...>`.
// Для sub == "up" добавляются `--build -d`.
func (c Config) Args(sub string, extra ...string) []string {
	args := []string{"compose", "-p", c.Project}

	for _, f := range c.Files {
		args = append(args, "-f", f)
	}

	if c.EnvFile != "" {
		args = append(args, "--env-file", c.EnvFile)
	}

	args = append(args, sub)

	if sub == "up" {
		args = append(args, "--build", "-d")
	}

	return append(args, extra...)
}

// Command возвращает команду для печати (--dry-run): docker и его аргументы.
func (c Config) Command(sub string, extra ...string) string {
	return strings.Join(append([]string{c.bin()}, c.Args(sub, extra...)...), " ")
}

// ExitError — docker compose завершился с ненулевым кодом (его сообщения уже выведены).
type ExitError struct {
	Code int
}

func (e *ExitError) Error() string {
	return "docker compose завершился с кодом " + strconv.Itoa(e.Code)
}

// Run запускает docker compose и ждёт завершения. Ненулевой код возврата —
// *ExitError. SIGINT (Ctrl+C) приходит и дочернему процессу, поэтому gir его
// только переживает, а SIGTERM пересылает.
func (c Config) Run(ctx context.Context, w IO, sub string, extra ...string) error {
	cmd := exec.CommandContext(ctx, c.bin(), c.Args(sub, extra...)...) //nolint:gosec // docker и аргументы формирует gir
	cmd.Dir = c.Dir
	cmd.Stdout = w.Out
	cmd.Stderr = w.Err

	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)

	defer signal.Stop(sigs)

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("не удалось запустить %s: %w", c.bin(), err)
	}

	done := make(chan struct{})

	go func() {
		for {
			select {
			case s := <-sigs:
				if s == syscall.SIGTERM {
					_ = cmd.Process.Signal(s)
				}
			case <-done:
				return
			}
		}
	}()

	err := cmd.Wait()

	close(done)

	var exitErr *exec.ExitError

	switch {
	case err == nil:
		return nil
	case errors.As(err, &exitErr):
		return &ExitError{Code: exitErr.ExitCode()}
	default:
		return err
	}
}

// Preflight проверяет, что docker установлен, есть compose v2 и работает демон.
// Ошибка содержит подсказку, что делать.
func Preflight(ctx context.Context, bin string) error {
	if bin == "" {
		bin = DefaultBin
	}

	if _, err := exec.LookPath(bin); err != nil {
		return errors.New("docker не найден в PATH: установите Docker Engine (в WSL — Docker Desktop с интеграцией WSL или docker внутри дистрибутива)")
	}

	out, err := exec.CommandContext(ctx, bin, "compose", "version", "--short").Output() //nolint:gosec // bin — docker или тестовая подмена
	if err != nil {
		return errors.New("не найден плагин docker compose: нужен Compose v2 (проверьте `docker compose version`)")
	}

	v := strings.TrimPrefix(strings.TrimSpace(string(out)), "v")

	major, _, _ := strings.Cut(v, ".")
	if n, convErr := strconv.Atoi(major); convErr != nil || n < 2 {
		return fmt.Errorf("нужен Compose v2 или новее, найден %q", v)
	}

	if _, err := ServerVersion(ctx, bin); err != nil {
		return err
	}

	return nil
}

// ServerVersion возвращает версию демона docker или объясняет, почему он недоступен.
func ServerVersion(ctx context.Context, bin string) (string, error) {
	if bin == "" {
		bin = DefaultBin
	}

	cmd := exec.CommandContext(ctx, bin, "info", "--format", "{{.ServerVersion}}") //nolint:gosec // bin — docker или тестовая подмена

	var stderr strings.Builder

	cmd.Stderr = &stderr

	out, err := cmd.Output()
	if err != nil {
		return "", daemonError(stderr.String())
	}

	return strings.TrimSpace(string(out)), nil
}

func daemonError(stderr string) error {
	line := firstLine(stderr)

	switch low := strings.ToLower(stderr); {
	case strings.Contains(low, "permission denied"):
		return errors.New("нет прав на сокет docker: добавьте пользователя в группу docker и перелогиньтесь (или запустите через sudo)" + detail(line))
	default:
		return errors.New("демон docker недоступен — docker не запущен: запустите сервис (systemctl start docker) или Docker Desktop" + detail(line))
	}
}

func detail(line string) string {
	if line == "" {
		return ""
	}

	return " (" + line + ")"
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}

	return s
}

// CheckFiles проверяет, что все compose-файлы существуют; в сообщении пути
// показываются относительно root. Подсказка hint добавляется к сообщению.
func CheckFiles(files []string, root, hint string) error {
	var missing []string

	for _, abs := range files {
		f := abs
		if rel, err := filepath.Rel(root, abs); err == nil {
			f = rel
		}

		fi, err := os.Stat(abs)

		switch {
		case err != nil && errors.Is(err, fs.ErrNotExist):
			missing = append(missing, f+": файла нет")
		case err != nil:
			missing = append(missing, f+": "+err.Error())
		case fi.IsDir():
			missing = append(missing, f+": это каталог")
		}
	}

	if len(missing) == 0 {
		return nil
	}

	msg := "compose-файл не найден: " + strings.Join(missing, "; ")
	if hint != "" {
		msg += " (" + hint + ")"
	}

	return errors.New(msg)
}
