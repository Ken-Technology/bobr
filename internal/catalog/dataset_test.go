// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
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
		{"model", "add", "small-1", "--tier", "fake-a", "--tier", "fake-b", "--price-input", "1", "--price-output", "2",
			"--thinking-levels", "low,medium,high"},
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
	if _, err := add.Prepare(catalog.Values{"name": "gold"}); err == nil || err.Error() != "--file, --from-calls or --from-traces is required" {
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

// dsCalls makes n native calls on support.reply, each asking its own question, with header (name,
// value pairs), and answers their call ids.
func dsCalls(t *testing.T, srv *servertest.Server, first, n int, header ...string) map[string]bool {
	t.Helper()
	ids := map[string]bool{}
	for i := first; i < first+n; i++ {
		body := fmt.Sprintf(`{"operation":"support.reply","request":{"messages":[{"role":"user","content":[{"type":"text","text":"invented question %03d"}]}]}}`, i)
		resp, out := srv.Do(t, "POST", "/v1/calls", body, header...)
		var ans struct {
			CallID string `json:"call_id"`
		}
		if resp.StatusCode != http.StatusOK || json.Unmarshal(out, &ans) != nil || ans.CallID == "" {
			t.Fatalf("call %d: %d %s", i, resp.StatusCode, out)
		}
		ids[ans.CallID] = true
	}
	return ids
}

func TestDatasetAddFromCalls(t *testing.T) {
	env := evaltest.Start(t)
	srv := env.Srv
	dsCalls(t, srv, 0, 30)
	tagged := dsCalls(t, srv, 100, 5, core.HeaderRun, "try-1")
	srv.MustCLI(t, "dataset", "create", "from-prod", "--op", "support.reply")
	args := []string{"dataset", "add", "from-prod", "--from-calls", "--op", "support.reply", "--since", "1h", "--sample", "10"}

	out := srv.MustCLI(t, append(args, "--json")...)
	if !strings.Contains(out, `"added": 10`) {
		t.Fatalf("dataset add --from-calls --json:\n%s", out)
	}
	var ans struct {
		Added, Calls, Sampled int
	}
	if dsDecode(t, out, &ans); ans.Calls != 30 || ans.Sampled != 10 {
		t.Fatalf("funnel %+v, want 30 calls read and 10 cases", ans)
	}
	cases := dsLines(t, srv.MustCLI(t, "dataset", "export", "from-prod", "--include-holdout"))
	if len(cases) != 10 {
		t.Fatalf("%d cases, want 10", len(cases))
	}
	for _, c := range cases {
		if c.Recorded == nil || c.Meta.CallID != c.ID || tagged[c.ID] {
			t.Fatalf("case %s: recorded %v, meta %+v, tagged %v", c.ID, c.Recorded, c.Meta, tagged[c.ID])
		}
	}

	changes := func() int {
		t.Helper()
		ch, err := srv.Store.ListChanges(context.Background(), "demo", core.KindDataset, "from-prod", 0, 500)
		if err != nil {
			t.Fatal(err)
		}
		return len(ch)
	}
	rows := changes()
	out = srv.MustCLI(t, args...)
	want := "added 0, changed 0, unchanged 10\ncalls read 30: 10 made cases, 0 skipped with no capture, 0 skipped for zero retention\n" +
		"next: bobr dataset show <name>\n"
	if out != want {
		t.Fatalf("dataset add --from-calls again:\n%s\nwant\n%s", out, want)
	}
	if n := changes(); n != rows {
		t.Fatalf("the same add wrote a change row: %d rows, had %d", n, rows)
	}

	srv.MustCLI(t, "op", "set", "support.reply", "--sensitive", "--reason", "test")
	_, errOut, code := srv.CLI(t, args...)
	if code != 5 || !strings.Contains(errOut, "operation support.reply is sensitive") {
		t.Fatalf("a sensitive operation: exit %d, stderr %q; want 5", code, errOut)
	}
}

func TestDatasetAddFileAndCallsRefused(t *testing.T) {
	srv := servertest.Start(t)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--from-calls", "--since", "1h", "--file", dsExampleFile}, "give one of --file, --from-calls and --from-traces"},
		{nil, "--file, --from-calls or --from-traces is required"},
		{[]string{"--from-calls"}, "--since is required with --from-calls"},
		{[]string{"--file", dsExampleFile, "--since", "1h"}, "--since needs --from-calls"},
		{[]string{"--from-calls", "--since", "7x"}, "--since must be a time ago"},
	} {
		_, errOut, code := srv.CLI(t, append([]string{"dataset", "add", "gold"}, c.args...)...)
		if code != 2 || !strings.Contains(errOut, c.want) {
			t.Errorf("dataset add gold %v: exit %d, stderr %q; want 2 and %q", c.args, code, errOut, c.want)
		}
	}
}

func TestDatasetRevertCommand(t *testing.T) {
	srv := servertest.Start(t)
	for _, args := range [][]string{
		{"vendor", "add", "fake-a", "--adapter", "openai", "--base-url", "http://127.0.0.1:9901/v1"},
		{"model", "add", "small-1", "--tier", "fake-a", "--price-input", "1", "--price-output", "2"},
		{"group", "add", "support"},
		{"op", "add", "support.reply", "--group", "support", "--model", "small-1"},
		{"dataset", "create", "support-gold", "--op", "support.reply"},
		{"dataset", "add", "support-gold", "--file", dsExampleFile},
	} {
		srv.MustCLI(t, args...)
	}
	var before time.Time
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT clock_timestamp()`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(t.TempDir(), "bad.jsonl")
	lines := `{"id":"c01","input":{"messages":[{"role":"user","content":[{"type":"text","text":"a wrong question"}]}]}}` + "\n" +
		`{"id":"x01","input":{"messages":[{"role":"user","content":[{"type":"text","text":"a stray case"}]}]}}` + "\n"
	if err := os.WriteFile(bad, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := srv.MustCLI(t, "dataset", "add", "support-gold", "--file", bad); !strings.HasPrefix(out, "added 1, changed 1, unchanged 0\n") {
		t.Fatalf("the bad add:\n%s", out)
	}

	out := srv.MustCLI(t, "dataset", "revert", "support-gold")
	if out != "added 0, changed 1, removed 1, unchanged 39\nnext: bobr dataset show <name>\n" {
		t.Fatalf("dataset revert:\n%s", out)
	}
	// Without valid_from, which a copy sets anew, the cases now are the cases before the bad add.
	export := func(args ...string) []core.Case {
		cases := dsLines(t, srv.MustCLI(t, append([]string{"dataset", "export", "support-gold", "--include-holdout"}, args...)...))
		for i := range cases {
			cases[i].ValidFrom = time.Time{}
		}
		return cases
	}
	now, then := export(), export("--as-of", before.UTC().Format(time.RFC3339Nano))
	if len(now) != 40 || !reflect.DeepEqual(now, then) {
		t.Fatalf("after the revert: %d cases, want the 40 as of before the bad add", len(now))
	}
	out = srv.MustCLI(t, "dataset", "revert", "support-gold", "--to", before.UTC().Format(time.RFC3339Nano), "--dry-run")
	if out != "added 0, changed 0, removed 0, unchanged 40\nnext: bobr dataset show <name>\n" {
		t.Fatalf("dataset revert --to before, again:\n%s", out)
	}
}

func TestDatasetRenameCommand(t *testing.T) {
	srv := servertest.Start(t)
	for _, args := range [][]string{
		{"vendor", "add", "fake-a", "--adapter", "openai", "--base-url", "http://127.0.0.1:9901/v1"},
		{"model", "add", "small-1", "--tier", "fake-a", "--price-input", "1", "--price-output", "2"},
		{"group", "add", "support"},
		{"op", "add", "support.reply", "--group", "support", "--model", "small-1"},
		{"dataset", "create", "support-gold", "--op", "support.reply"},
		{"dataset", "create", "support-silver", "--op", "support.reply"},
	} {
		srv.MustCLI(t, args...)
	}
	// Only the dataset changes: one change, no set.
	dry := srv.MustCLI(t, "dataset", "rename", "support-silver", "support-bronze", "--dry-run")
	if dry != "would rename dataset support-silver to support-bronze at version 2\n"+
		"dry run: renaming dataset support-silver to support-bronze would write 1 change; nothing was written\n" {
		t.Fatalf("dry run printed:\n%s", dry)
	}
	out := srv.MustCLI(t, "dataset", "rename", "support-silver", "support-bronze", "--reason", "clearer name")
	if !regexp.MustCompile(`^renamed dataset support-silver to support-bronze \(change \d+\)\n`).MatchString(out) {
		t.Fatalf("rename printed:\n%s", out)
	}

	// A suite names support-gold: it follows, in one change set.
	srv.MustCLI(t, "set", "suite", "gold-quality", "--spec",
		`{"operation":"support.reply","dataset":"support-gold","scorers":[{"name":"non-empty","type":"regex","pattern":"\\S"}]}`)
	dry = srv.MustCLI(t, "dataset", "rename", "support-gold", "support-gold-v2", "--dry-run")
	if !strings.HasSuffix(dry, "dry run: renaming dataset support-gold to support-gold-v2 would write 2 changes; nothing was written\n") {
		t.Fatalf("dry run printed:\n%s", dry)
	}
	out = srv.MustCLI(t, "dataset", "rename", "support-gold", "support-gold-v2", "--reason", "split by product")
	if !regexp.MustCompile(`^renamed dataset support-gold to support-gold-v2 \(change set \d+, 2 changes\)\n`).MatchString(out) ||
		!strings.Contains(out, "updated suite gold-quality to version 2") {
		t.Fatalf("rename printed:\n%s", out)
	}
	if out := srv.MustCLI(t, "dataset", "show", "support-gold-v2"); !strings.Contains(out, "support-gold-v2") {
		t.Fatalf("dataset show:\n%s", out)
	}
	if _, errOut, code := srv.CLI(t, "dataset", "show", "support-gold"); code == 0 || !strings.Contains(errOut, "support-gold") {
		t.Fatalf("the old name: exit %d %s", code, errOut)
	}
}

func TestAgoTimes(t *testing.T) {
	revert, _, ok := catalog.Find([]string{"dataset", "revert"})
	if !ok {
		t.Fatal("no command dataset revert")
	}
	to := func(value string) (time.Time, error) {
		t.Helper()
		req, err := revert.Prepare(catalog.Values{"name": "gold", "to": value})
		if err != nil {
			return time.Time{}, err
		}
		if req.Method != "POST" || req.Path != "/admin/v1/eval/datasets/gold/revert" {
			t.Fatalf("request %+v", req)
		}
		body, _ := json.Marshal(req.Body)
		var b struct {
			To string `json:"to"`
		}
		if err := json.Unmarshal(body, &b); err != nil {
			t.Fatal(err)
		}
		at, err := time.Parse(time.RFC3339, b.To)
		if err != nil {
			t.Fatalf("--to %s sent %q, not RFC 3339", value, b.To)
		}
		return at, nil
	}
	now := time.Now()
	for value, want := range map[string]time.Time{
		"7d":                   now.AddDate(0, 0, -7),
		"24h":                  now.Add(-24 * time.Hour),
		"90m":                  now.Add(-90 * time.Minute),
		"2026-10-01":           time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC),
		"2026-10-01T15:04:05Z": time.Date(2026, 10, 1, 15, 4, 5, 0, time.UTC),
	} {
		got, err := to(value)
		if err != nil || got.Sub(want).Abs() > time.Minute {
			t.Errorf("--to %s: %v %v, want %v", value, got, err, want)
		}
	}
	if _, err := to("7x"); err == nil || !strings.Contains(err.Error(), "--to") || !strings.Contains(err.Error(), `"7x"`) {
		t.Errorf("--to 7x: %v, want an error naming --to", err)
	}
	req, err := revert.Prepare(catalog.Values{"name": "gold"})
	if body, _ := json.Marshal(req.Body); err != nil || string(body) != `{}` {
		t.Errorf("no --to: body %s, %v; want {}", body, err)
	}
}

// The acceptance step: the calls of one trace, with no --since, become cases.
func TestDatasetAddFromTrace(t *testing.T) {
	env := evaltest.Start(t)
	srv := env.Srv
	const trace = "4af7651916cd43dd8448eb211c80319c"
	inTrace := dsCalls(t, srv, 0, 1, core.HeaderTraceParent, "00-"+trace+"-00f067aa0ba90401-01")
	dsCalls(t, srv, 1, 2) // calls of other traces
	srv.MustCLI(t, "dataset", "create", "from-trace", "--op", "support.reply")
	out := srv.MustCLI(t, "dataset", "add", "from-trace", "--from-calls", "--trace", trace, "--json")
	if !strings.Contains(out, `"added": 1`) || !strings.Contains(out, `"skipped_sensitive_traces": 0`) {
		t.Fatalf("dataset add --from-calls --trace --json:\n%s", out)
	}
	if cases := dsLines(t, srv.MustCLI(t, "dataset", "export", "from-trace", "--include-holdout")); len(cases) != 1 || !inTrace[cases[0].ID] {
		t.Fatalf("cases %+v, want the trace's call", cases)
	}
}

func TestDatasetTraceNeedsFromCalls(t *testing.T) {
	srv := servertest.Start(t)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--trace", "4af7651916cd43dd8448eb211c80319c"}, "--trace goes with --from-calls or --from-traces"},
		{[]string{"--trace-where", "name:support-bot"}, "--trace-where goes with --from-calls"},
		{[]string{"--file", dsExampleFile, "--trace", "4af7651916cd43dd8448eb211c80319c"}, "--trace goes with --from-calls or --from-traces"},
	} {
		_, errOut, code := srv.CLI(t, append([]string{"dataset", "add", "gold"}, c.args...)...)
		if code != 2 || !strings.Contains(errOut, c.want) {
			t.Errorf("dataset add gold %v: exit %d, stderr %q; want 2 and %q", c.args, code, errOut, c.want)
		}
	}
	_, errOut, code := srv.CLI(t, "dataset", "add", "gold", "--from-calls", "--trace-where", "name:support-bot")
	if code != 2 || !strings.Contains(errOut, "--since is required with --from-calls") {
		t.Errorf("--trace-where with no --since: exit %d, stderr %q; want 2", code, errOut)
	}
	add, _, _ := catalog.Find([]string{"dataset", "add"})
	req, err := add.Prepare(catalog.Values{"name": "gold", "from-calls": true, "trace-where": "name:support-bot", "since": "1h"})
	if body, _ := json.Marshal(req.Body); err != nil || !strings.Contains(string(body), `"trace_where":"name:support-bot"`) ||
		!strings.Contains(string(body), `"since":"`) {
		t.Fatalf("request %+v %v", req, err)
	}
}

func TestDatasetCreateSubject(t *testing.T) {
	create, _, _ := catalog.Find([]string{"dataset", "create"})
	req, err := create.Prepare(catalog.Values{"name": "d", "subject": "trace"})
	body, _ := json.Marshal(req.Body)
	if err != nil || req.Method != "PUT" || req.Path != "/admin/v1/eval/datasets/d" || string(body) != `{"description":"","kind":"cases","operation":"","subject":"trace"}` {
		t.Fatalf("--subject trace: %+v %s %v", req, body, err)
	}
	req, err = create.Prepare(catalog.Values{"name": "d", "op": "support.reply"})
	if body, _ := json.Marshal(req.Body); err != nil || strings.Contains(string(body), "subject") {
		t.Fatalf("a call dataset: %s %v", body, err)
	}
	srv := servertest.Start(t)
	for args, want := range map[string]string{"": "--op is required for a call dataset", "--subject call": "--op is required for a call dataset",
		"--subject robot": "--subject takes call, trace or session"} {
		_, errOut, code := srv.CLI(t, append([]string{"dataset", "create", "d"}, strings.Fields(args)...)...)
		if code != 2 || !strings.Contains(errOut, want) {
			t.Errorf("dataset create d %s: exit %d, stderr %q; want 2 and %q", args, code, errOut, want)
		}
	}
	srv.MustCLI(t, "dataset", "create", "agent-gold", "--subject", "trace")
	if out := srv.MustCLI(t, "dataset", "show", "agent-gold"); !regexp.MustCompile(`(?m)^kind +cases\nsubject +trace$`).MatchString(out) {
		t.Errorf("dataset show:\n%s", out)
	}
}

func TestDatasetAddFromTracesFlags(t *testing.T) {
	add, _, _ := catalog.Find([]string{"dataset", "add"})
	const a, b = "4af7651916cd43dd8448eb211c80319c", "5af7651916cd43dd8448eb211c80319c"
	req, err := add.Prepare(catalog.Values{"name": "g", "from-traces": true, "trace": []string{a, b}, "sample": 3, "expected": "recorded"})
	body, _ := json.Marshal(req.Body)
	if err != nil || req.Method != "POST" || req.Path != "/admin/v1/eval/datasets/g/from-traces" ||
		string(body) != `{"expected":"recorded","sample":3,"trace_ids":["`+a+`","`+b+`"]}` {
		t.Fatalf("--from-traces --trace A --trace B: %+v %s %v", req, body, err)
	}
	req, err = add.Prepare(catalog.Values{"name": "g", "from-traces": true, "where": "tag:vip,loop", "since": "1h", "until": "2026-10-01"})
	var got map[string]any
	if body, _ := json.Marshal(req.Body); err != nil || json.Unmarshal(body, &got) != nil || got["where"] != "tag:vip,loop" ||
		got["until"] != "2026-10-01T00:00:00Z" || got["since"] == nil || got["trace_ids"] != nil {
		t.Fatalf("--where: %s %v", body, err)
	}
	if _, err := add.Prepare(catalog.Values{"name": "g", "from-calls": true, "trace": []string{a, b}}); err == nil || err.Error() != "--from-calls takes one --trace" {
		t.Fatalf("--from-calls with two --trace: %v", err)
	}
	req, err = add.Prepare(catalog.Values{"name": "g", "from-calls": true, "trace": []string{a}})
	if body, _ := json.Marshal(req.Body); err != nil || string(body) != `{"trace":"`+a+`"}` {
		t.Fatalf("--from-calls --trace A: %s %v", body, err)
	}
	srv := servertest.Start(t)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--where", "tag:vip", "--since", "1h"}, "--where goes with --from-traces"},
		{[]string{"--from-calls", "--since", "1h", "--where", "tag:vip"}, "--where goes with --from-traces"},
		{[]string{"--from-traces", "--where", "tag:vip"}, "--since is required with --where"},
		{[]string{"--trace", a}, "--trace goes with --from-calls or --from-traces"},
		{[]string{"--file", dsExampleFile, "--from-traces", "--trace", a}, "give one of --file, --from-calls and --from-traces"},
		{[]string{"--from-calls", "--from-traces", "--trace", a}, "give one of --file, --from-calls and --from-traces"},
		{[]string{"--from-traces", "--trace", a, "--op", "support.reply"}, "--op goes with --from-calls"},
		{[]string{"--from-traces", "--trace", a, "--trace-where", "name:x"}, "--trace-where goes with --from-calls"},
	} {
		_, errOut, code := srv.CLI(t, append([]string{"dataset", "add", "gold"}, c.args...)...)
		if code != 2 || !strings.Contains(errOut, c.want) {
			t.Errorf("dataset add gold %v: exit %d, stderr %q; want 2 and %q", c.args, code, errOut, c.want)
		}
	}
	var printed strings.Builder
	if err := add.Print(&printed, []byte(`{"added":1,"changed":0,"unchanged":2,"skipped":{"trace_sensitive":1,"no_text":3}}`)); err != nil ||
		printed.String() != "added 1, changed 0, unchanged 2\nskipped: no_text 3, trace_sensitive 1\nnext: bobr dataset show <name>\n" {
		t.Fatalf("print: %q %v", printed.String(), err)
	}
}
