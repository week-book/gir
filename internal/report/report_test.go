package report

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func sample() Report {
	return Report{Entries: []Entry{
		{Repo: "share-api", Result: OK, Details: "main: +3 commits"},
		{Repo: "share-app", Result: Skip, Details: "есть локальные изменения"},
		{Repo: "share-wrapper", Result: Fail, Details: "fetch: Permission denied (publickey)\nfatal: Could not read"},
	}}
}

func TestSummary(t *testing.T) {
	r := sample()

	if s := r.Summary(); s != (Summary{OK: 1, Skip: 1, Fail: 1}) {
		t.Fatalf("summary = %+v", s)
	}

	if !r.Failed() {
		t.Error("Failed() должен быть true")
	}

	if (Report{Entries: []Entry{{Repo: "a", Result: Skip, Details: "x"}}}).Failed() {
		t.Error("skip не является ошибкой")
	}
}

func TestWriteTable(t *testing.T) {
	var b bytes.Buffer
	if err := sample().Write(&b, false); err != nil {
		t.Fatal(err)
	}

	want := []string{
		"REPO           RESULT  DETAILS",
		"share-api      ok      main: +3 commits",
		"share-app      skip    есть локальные изменения",
		"share-wrapper  fail    fetch: Permission denied (publickey)",
		"ok: 1, skip: 1, fail: 1",
	}

	for _, w := range want {
		if !strings.Contains(b.String(), w+"\n") {
			t.Errorf("в выводе нет строки %q:\n%s", w, b.String())
		}
	}

	if strings.Contains(b.String(), "Could not read") {
		t.Error("в таблице должна быть только первая строка ошибки")
	}
}

func TestWriteJSON(t *testing.T) {
	var b bytes.Buffer
	if err := sample().Write(&b, true); err != nil {
		t.Fatal(err)
	}

	var got struct {
		Results []Entry `json:"results"`
		Summary Summary `json:"summary"`
	}

	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatalf("%v\n%s", err, b.String())
	}

	if len(got.Results) != 3 || got.Results[1].Repo != "share-app" || got.Results[1].Result != Skip {
		t.Errorf("results = %+v", got.Results)
	}

	if got.Summary != (Summary{1, 1, 1}) {
		t.Errorf("summary = %+v", got.Summary)
	}

	if !strings.Contains(b.String(), "есть локальные изменения") {
		t.Error("кириллица не должна экранироваться")
	}
}

func TestWriteJSONEmpty(t *testing.T) {
	var b bytes.Buffer
	if err := (Report{}).WriteJSON(&b); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(b.String(), `"results":[]`) {
		t.Errorf("пустой отчёт должен давать [], а не null: %s", b.String())
	}
}

func TestOutputBlocks(t *testing.T) {
	r := Report{Entries: []Entry{
		{Repo: "a", Result: OK, Details: "выполнено", Output: "hello\n"},
		{Repo: "b", Result: Skip, Details: "не клонирован"},
	}}

	var b bytes.Buffer
	if err := r.WriteTable(&b); err != nil {
		t.Fatal(err)
	}

	if !strings.HasPrefix(b.String(), "== a ==\nhello\n\nREPO") || strings.Contains(b.String(), "== b ==") {
		t.Errorf("вывод:\n%s", b.String())
	}

	b.Reset()

	if err := r.WriteJSON(&b); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(b.String(), `"output":"hello\n"`) || strings.Count(b.String(), `"output"`) != 1 {
		t.Errorf("json: %s", b.String())
	}
}
