// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

const dsExampleFile = "../../examples/evals/support-gold.jsonl"

// dsDecode decodes a command's --json output into v.
func dsDecode(t *testing.T, out string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(out), v); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
}

// dsLines answers the non-empty lines of out, each checked to be one JSON case.
func dsLines(t *testing.T, out string) []core.Case {
	t.Helper()
	var cases []core.Case
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		if line == "" {
			continue
		}
		var c core.Case
		if err := json.Unmarshal([]byte(line), &c); err != nil || c.ID == "" {
			t.Fatalf("line %q is not a case: %v", line, err)
		}
		cases = append(cases, c)
	}
	return cases
}

func TestDatasetCommands(t *testing.T) {
	srv := servertest.Start(t)
	// The foundation's acceptance step 2.
	for _, args := range [][]string{
		{"vendor", "add", "fake-a", "--adapter", "openai", "--base-url", "http://127.0.0.1:9901/v1"},
		{"vendor", "add", "fake-b", "--adapter", "anthropic", "--base-url", "http://127.0.0.1:9902"},
		{"model", "add", "small-1", "--tier", "fake-a", "--tier", "fake-b", "--price-input", "1", "--price-output", "2"},
		{"group", "add", "support"},
		{"op", "add", "support.reply", "--group", "support", "--model", "small-1", "--thinking", "low", "--max-tokens", "512"},
	} {
		srv.MustCLI(t, args...)
	}
	var key struct {
		Key string `json:"key"`
	}
	dsDecode(t, srv.MustCLI(t, "key", "create", "ds-change", "--role", "change", "--json"), &key)
	adminKey := srv.Env["BOBR_KEY"]
	asChange := func() { srv.Env["BOBR_KEY"] = key.Key }
	asAdmin := func() { srv.Env["BOBR_KEY"] = adminKey }

	out := srv.MustCLI(t, "dataset", "create", "support-gold", "--op", "support.reply")
	if out != "dataset support-gold created\nnext: bobr dataset add support-gold --file cases.jsonl\n" {
		t.Fatalf("dataset create:\n%s", out)
	}
	if out := srv.MustCLI(t, "dataset", "create", "support-gold", "--op", "support.reply"); !strings.HasPrefix(out, "dataset support-gold exists, unchanged\n") {
		t.Fatalf("dataset create again:\n%s", out)
	}

	changeRows := func() int {
		t.Helper()
		ch, err := srv.Store.ListChanges(context.Background(), "demo", core.KindDataset, "support-gold", 0, 500)
		if err != nil {
			t.Fatal(err)
		}
		return len(ch)
	}
	var counts core.CaseCounts
	dsDecode(t, srv.MustCLI(t, "dataset", "add", "support-gold", "--file", dsExampleFile, "--json"), &counts)
	if counts != (core.CaseCounts{Added: 40}) {
		t.Fatalf("dataset add: %+v, want 40 added", counts)
	}
	rows := changeRows()
	out = srv.MustCLI(t, "dataset", "add", "support-gold", "--file", dsExampleFile)
	if out != "added 0, changed 0, unchanged 40\nnext: bobr dataset show <name>\n" {
		t.Fatalf("dataset add again:\n%s", out)
	}
	if n := changeRows(); n != rows {
		t.Fatalf("the same add wrote a change row: %d rows, had %d", n, rows)
	}

	var d core.Dataset
	dsDecode(t, srv.MustCLI(t, "dataset", "show", "support-gold", "--json"), &d)
	if d.Cases != 40 || d.Dev != 34 || d.Holdout != 6 {
		t.Fatalf("dataset show: %+v, want 40, 34 and 6", d)
	}
	out = srv.MustCLI(t, "dataset", "show", "support-gold")
	for _, want := range []string{"support-gold", "support.reply", "cases 40 (dev 34, held out 6)\n", "next: bobr dataset export support-gold\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("dataset show has no %q:\n%s", want, out)
		}
	}
	out = srv.MustCLI(t, "dataset", "list")
	if !strings.HasPrefix(out, "NAME") || !strings.Contains(out, "support-gold") || !strings.HasSuffix(out, "next: bobr dataset show <name>\n") {
		t.Fatalf("dataset list:\n%s", out)
	}

	asChange()
	if cases := dsLines(t, srv.MustCLI(t, "dataset", "export", "support-gold")); len(cases) != 34 {
		t.Fatalf("export with a change key: %d lines, want 34", len(cases))
	}
	_, errOut, code := srv.CLI(t, "dataset", "export", "support-gold", "--include-holdout")
	if code != 5 || !strings.Contains(errOut, "forbidden") || !strings.Contains(errOut, "held-out case") {
		t.Fatalf("export --include-holdout with a change key: exit %d, stderr %q; want 5 forbidden held-out case", code, errOut)
	}
	asAdmin()
	all := dsLines(t, srv.MustCLI(t, "dataset", "export", "support-gold", "--include-holdout"))
	if len(all) != 40 || all[0].ID != "c01" || all[39].ID != "c40" {
		t.Fatalf("export --include-holdout with an admin key: %d lines", len(all))
	}
	if txt := all[0].Input.Messages[0].Content[0].Text; txt != "[q01] How do I reset my password?" {
		t.Fatalf("c01 exported as %q", txt)
	}

	if out := srv.MustCLI(t, "dataset", "rm-case", "support-gold", "c01", "--dry-run"); !strings.HasPrefix(out, "dry run:") {
		t.Fatalf("rm-case --dry-run:\n%s", out)
	}
	if out := srv.MustCLI(t, "dataset", "rm-case", "support-gold", "c01"); out != "case deleted from dataset support-gold\n" {
		t.Fatalf("rm-case:\n%s", out)
	}
	dsDecode(t, srv.MustCLI(t, "dataset", "show", "support-gold", "--json"), &d)
	if d.Cases != 39 {
		t.Fatalf("after rm-case: %d cases, want 39", d.Cases)
	}
	if out := srv.MustCLI(t, "dataset", "rm", "support-gold"); out != "dataset support-gold deleted\n" {
		t.Fatalf("rm:\n%s", out)
	}
	if _, _, code := srv.CLI(t, "dataset", "show", "support-gold"); code != 5 {
		t.Fatalf("show after rm: exit %d, want 5", code)
	}
}

func TestDatasetAddBuild(t *testing.T) {
	add, _, ok := catalog.Find([]string{"dataset", "add"})
	if !ok {
		t.Fatal("no command dataset add")
	}
	if _, err := add.Prepare(catalog.Values{"name": "gold"}); err == nil || err.Error() != "--file is required" {
		t.Fatalf("no --file: %v", err)
	}
	if _, err := add.Prepare(catalog.Values{"name": "gold", "file": "{\"id\":\"a\"}\n\nnot json\n"}); err == nil || err.Error() != "line 3 is not JSON" {
		t.Fatalf("a bad line: %v", err)
	}
	req, err := add.Prepare(catalog.Values{"name": "a/b", "file": "{\"id\":\"a\"}\n\n {\"id\":\"b\"} \n"})
	if err != nil || req.Method != "POST" || req.Path != "/admin/v1/eval/datasets/a%2Fb/cases" {
		t.Fatalf("request: %+v %v", req, err)
	}
	body, _ := json.Marshal(req.Body)
	if string(body) != `[{"id":"a"},{"id":"b"}]` {
		t.Fatalf("body %s", body)
	}

	export, _, _ := catalog.Find([]string{"dataset", "export"})
	req, err = export.Prepare(catalog.Values{"name": "gold", "include-holdout": true, "as-of": "2026-11-01T00:00:00Z", "cursor": "c10"})
	if err != nil || req.Query.Get("limit") != "5000" || req.Query.Get("include_holdout") != "true" ||
		req.Query.Get("as_of") != "2026-11-01T00:00:00Z" || req.Query.Get("cursor") != "c10" {
		t.Fatalf("export request: %+v %v", req, err)
	}
	var printed strings.Builder
	err = export.Print(&printed, []byte(`{"cases":[{"id":"c01", "input": {"messages": []}}],"next_cursor":"c01"}`))
	if printed.String() != `{"id":"c01","input":{"messages":[]}}`+"\n" || err == nil ||
		err.Error() != "the dataset has more than 5000 cases: run it again with --cursor c01 and append" {
		t.Fatalf("export with more: %q %v", printed.String(), err)
	}
}
