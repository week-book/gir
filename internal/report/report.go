// Package report формирует общий отчёт по репозиториям: таблицу и JSON, см. docs/spec.md, §4.
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/week-book/gir/internal/ui"
)

// Result — итог операции над одним репозиторием.
type Result string

// Возможные результаты.
const (
	OK   Result = "ok"
	Skip Result = "skip"
	Fail Result = "fail"
)

// Entry — строка отчёта.
type Entry struct {
	Repo    string `json:"repo"`
	Result  Result `json:"result"`
	Details string `json:"details"`
	// Output — вывод выполненной команды (gir exec); в таблице печатается
	// блоками перед ней, в JSON — полем output.
	Output string `json:"output,omitempty"`
}

// Summary — число результатов каждого вида.
type Summary struct {
	OK   int `json:"ok"`
	Skip int `json:"skip"`
	Fail int `json:"fail"`
}

// Report — результаты в порядке репозиториев в манифесте.
type Report struct {
	Entries []Entry
}

// Summary считает итоги.
func (r Report) Summary() Summary {
	var s Summary

	for _, e := range r.Entries {
		switch e.Result {
		case OK:
			s.OK++
		case Skip:
			s.Skip++
		case Fail:
			s.Fail++
		}
	}

	return s
}

// Failed сообщает, что хотя бы в одном репозитории была ошибка.
func (r Report) Failed() bool { return r.Summary().Fail > 0 }

// Line сворачивает многострочный текст в одну строку (первую непустую).
func Line(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}

	return ""
}

// WriteTable печатает вывод команд (если есть), таблицу и итоговую строку.
// Цвет включается автоматически (см. пакет ui).
func (r Report) WriteTable(w io.Writer) error {
	return r.WriteTableColor(w, ui.Enabled(w))
}

// WriteTableColor — как WriteTable, но цвет задаётся явно.
func (r Report) WriteTableColor(w io.Writer, color bool) error {
	for _, e := range r.Entries {
		if out := strings.TrimRight(e.Output, "\n"); out != "" {
			if _, err := fmt.Fprintf(w, "%s\n%s\n\n", ui.Paint(color, ui.Bold, "== "+e.Repo+" =="), out); err != nil {
				return err
			}
		}
	}

	rows := make([][]string, 0, len(r.Entries)+1)
	rows = append(rows, []string{"REPO", "RESULT", "DETAILS"})

	for _, e := range r.Entries {
		rows = append(rows, []string{e.Repo, string(e.Result), Line(e.Details)})
	}

	err := ui.Table(w, color, rows, func(row, col int, cell string) (ui.Style, bool) {
		switch {
		case row == 0:
			return ui.Bold, true
		case col == 1:
			return ResultStyle(Result(cell))
		}

		return "", false
	})
	if err != nil {
		return err
	}

	s := r.Summary()

	_, err = fmt.Fprintf(w, "\n%s\n", SummaryLine(color, s))

	return err
}

// ResultStyle возвращает цвет результата: ok — зелёный, skip — жёлтый, fail — красный.
func ResultStyle(res Result) (ui.Style, bool) {
	switch res {
	case OK:
		return ui.Green, true
	case Skip:
		return ui.Yellow, true
	case Fail:
		return ui.Red, true
	}

	return "", false
}

// SummaryLine — итоговая строка «ok: 1, skip: 1, fail: 1»; ненулевое число ошибок красится.
func SummaryLine(color bool, s Summary) string {
	fail := fmt.Sprintf("fail: %d", s.Fail)
	if s.Fail > 0 {
		fail = ui.Paint(color, ui.Red, fail)
	}

	return fmt.Sprintf("ok: %d, skip: %d, %s", s.OK, s.Skip, fail)
}

// WriteJSON печатает отчёт в формате {"results":[...],"summary":{...}}.
func (r Report) WriteJSON(w io.Writer) error {
	entries := r.Entries
	if entries == nil {
		entries = []Entry{}
	}

	for i := range entries {
		entries[i].Details = Line(entries[i].Details)
	}

	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)

	return enc.Encode(struct {
		Results []Entry `json:"results"`
		Summary Summary `json:"summary"`
	}{entries, r.Summary()})
}

// Write печатает отчёт в выбранном формате.
func (r Report) Write(w io.Writer, asJSON bool) error {
	if asJSON {
		return r.WriteJSON(w)
	}

	return r.WriteTable(w)
}
