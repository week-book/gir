package compose

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Service — сервис для генерации docker-compose.yml.
type Service struct {
	Name    string // имя репозитория = имя сервиса
	Context string // путь контекста сборки относительно compose-файла, через «/»
	Ports   []int  // порты контейнера из EXPOSE
}

// ExposedPorts возвращает TCP-порты из инструкций EXPOSE Dockerfile. Диапазоны,
// UDP и порты с переменными пропускаются. Порядок — как в файле, без повторов.
func ExposedPorts(dockerfile string) ([]int, error) {
	f, err := os.Open(dockerfile) //nolint:gosec // путь внутри workspace
	if err != nil {
		return nil, err
	}

	defer func() { _ = f.Close() }()

	var ports []int

	seen := map[int]bool{}

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 || !strings.EqualFold(fields[0], "EXPOSE") {
			continue
		}

		for _, tok := range fields[1:] {
			if strings.HasPrefix(tok, "#") {
				break
			}

			num, proto, _ := strings.Cut(tok, "/")

			n, convErr := strconv.Atoi(num)
			if convErr != nil || n < 1 || n > 65535 || (proto != "" && !strings.EqualFold(proto, "tcp")) || seen[n] {
				continue
			}

			seen[n] = true

			ports = append(ports, n)
		}
	}

	return ports, sc.Err()
}

// ServiceFor ищет Dockerfile в корне клона и возвращает описание сервиса.
// ok == false, если Dockerfile нет.
func ServiceFor(name, repoDir, contextRel string) (svc Service, ok bool, err error) {
	df := filepath.Join(repoDir, "Dockerfile")
	if !isFile(df) {
		return Service{}, false, nil
	}

	ports, err := ExposedPorts(df)
	if err != nil {
		return Service{}, false, err
	}

	return Service{Name: name, Context: contextRel, Ports: ports}, true, nil
}

// Generated — результат генерации.
type Generated struct {
	Compose    string // содержимое docker-compose.yml
	EnvExample string // содержимое шаблона окружения; пусто, если переменных нет
}

// Generate строит docker-compose.yml и шаблон окружения. Порты хоста задаются
// переменными окружения (<ИМЯ>_PORT) со значением по умолчанию, равным порту
// контейнера; при конфликте между сервисами берётся ближайший свободный.
func Generate(services []Service) Generated {
	var (
		cb, eb   strings.Builder
		usedHost = map[int]bool{}
		usedVar  = map[string]bool{}
	)

	cb.WriteString("# Сгенерировано командой `gir init --compose`: отправная точка, а не готовая система.\n")
	cb.WriteString("# Добавьте базы данных, переменные окружения и depends_on. Порты хоста задаются в .env.\n")
	cb.WriteString("services:\n")

	for _, s := range services {
		cb.WriteString("  " + s.Name + ":\n    build:\n      context: " + s.Context + "\n")

		if len(s.Ports) > 0 {
			cb.WriteString("    ports:\n")
		}

		for i, p := range s.Ports {
			host := p
			for usedHost[host] {
				host++
			}

			usedHost[host] = true

			v := uniqueVar(envName(s.Name, i, p), usedVar)

			cb.WriteString("      - \"${" + v + ":-" + strconv.Itoa(host) + "}:" + strconv.Itoa(p) + "\"\n")
			eb.WriteString(v + "=" + strconv.Itoa(host) + "\n")
		}

		cb.WriteString("    restart: unless-stopped\n")
	}

	g := Generated{Compose: cb.String()}

	if eb.Len() > 0 {
		g.EnvExample = "# Переменные для docker compose. `gir up` создаёт .env из этого шаблона, если .env нет.\n" +
			"# .env в git не коммитится.\n" + eb.String()
	}

	return g
}

// envName строит имя переменной порта: <ИМЯ>_PORT для первого порта сервиса,
// <ИМЯ>_PORT_<порт контейнера> для остальных.
func envName(service string, idx, port int) string {
	var b strings.Builder

	for _, r := range strings.ToUpper(service) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}

	n := b.String()
	if n[0] >= '0' && n[0] <= '9' {
		n = "_" + n
	}

	if idx == 0 {
		return n + "_PORT"
	}

	return n + "_PORT_" + strconv.Itoa(port)
}

func uniqueVar(name string, used map[string]bool) string {
	v := name
	for i := 2; used[v]; i++ {
		v = name + "_" + strconv.Itoa(i)
	}

	used[v] = true

	return v
}
