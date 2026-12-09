// Package report формирует общий отчёт по репозиториям: таблицу и JSON, см. docs/spec.md, §4.
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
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
func (r Report) WriteTable(w io.Writer) error {
	for _, e := range r.Entries {
		if out := strings.TrimRight(e.Output, "\n"); out != "" {
			if _, err := fmt.Fprintf(w, "== %s ==\n%s\n\n", e.Repo, out); err != nil {
				return err
			}
		}
	}

	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "REPO\tRESULT\tDETAILS")

	for _, e := range r.Entries {
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\n", e.Repo, e.Result, Line(e.Details))
	}

	if err := tw.Flush(); err != nil {
		return err
	}

	s := r.Summary()
	_, err := fmt.Fprintf(w, "\nok: %d, skip: %d, fail: %d\n", s.OK, s.Skip, s.Fail)

	return err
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
