package ui

import (
	"bytes"
	"testing"
)

func setEnv(t *testing.T, env map[string]string) {
	t.Helper()

	old := Getenv
	Getenv = func(k string) string { return env[k] }

	t.Cleanup(func() { Getenv = old })
}

func TestEnabledNotTerminal(t *testing.T) {
	setEnv(t, nil)

	if Enabled(&bytes.Buffer{}) {
		t.Error("буфер не терминал: цвета быть не должно")
	}
}

func TestEnabledForceAndNoColor(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want bool
	}{
		{"force", map[string]string{"CLICOLOR_FORCE": "1"}, true},
		{"no_color сильнее force", map[string]string{"CLICOLOR_FORCE": "1", "NO_COLOR": "1"}, false},
		{"dumb", map[string]string{"TERM": "dumb"}, false},
		{"force и dumb", map[string]string{"CLICOLOR_FORCE": "1", "TERM": "dumb"}, true},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			setEnv(t, c.env)

			if got := Enabled(&bytes.Buffer{}); got != c.want {
				t.Errorf("Enabled = %v, ожидалось %v", got, c.want)
			}
		})
	}
}

func TestIsTerminal(t *testing.T) {
	if IsTerminal(&bytes.Buffer{}) {
		t.Error("буфер не терминал")
	}

	null, err := openNull()
	if err != nil {
		t.Skip(err)
	}

	defer func() { _ = null.Close() }()

	if IsTerminal(null) {
		t.Error("/dev/null не терминал")
	}
}

func TestPaint(t *testing.T) {
	if got := Paint(false, Red, "x"); got != "x" {
		t.Errorf("без цвета: %q", got)
	}

	if got := Paint(true, Red, "x"); got != "\x1b[31mx\x1b[0m" {
		t.Errorf("с цветом: %q", got)
	}

	if got := Paint(true, Red, ""); got != "" {
		t.Errorf("пустой текст не красится: %q", got)
	}
}

func TestTableAlignmentIgnoresColor(t *testing.T) {
	rows := [][]string{{"REPO", "RESULT", "DETAILS"}, {"репо", "ok", "готово"}, {"share-api", "fail", "ошибка"}}
	paint := func(row, col int, _ string) (Style, bool) { return Red, row > 0 && col == 1 }

	var plain, colored bytes.Buffer

	if err := Table(&plain, false, rows, paint); err != nil {
		t.Fatal(err)
	}

	if err := Table(&colored, true, rows, paint); err != nil {
		t.Fatal(err)
	}

	want := "REPO       RESULT  DETAILS\nрепо       ok      готово\nshare-api  fail    ошибка\n"
	if plain.String() != want {
		t.Errorf("таблица:\n%q\nожидалось:\n%q", plain.String(), want)
	}

	stripped := stripANSI(colored.String())
	if stripped != want {
		t.Errorf("цветная таблица без escape:\n%q", stripped)
	}

	if colored.String() == plain.String() {
		t.Error("цветная таблица не отличается от обычной")
	}
}

func stripANSI(s string) string {
	var out []byte

	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b {
			for i < len(s) && s[i] != 'm' {
				i++
			}

			continue
		}

		out = append(out, s[i])
	}

	return string(out)
}
