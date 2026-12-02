// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// jsonEqual fails unless the request's body is the same JSON as want.
func jsonEqual(t *testing.T, what string, req Request, want string) {
	t.Helper()
	var got, exp any
	if err := json.Unmarshal([]byte(bodyOf(t, req)), &got); err != nil {
		t.Fatalf("%s: the body is not JSON: %v", what, err)
	}
	if err := json.Unmarshal([]byte(want), &exp); err != nil {
		t.Fatalf("%s: want is not JSON: %v", what, err)
	}
	if !reflect.DeepEqual(got, exp) {
		t.Errorf("%s: body\n got %s\nwant %s", what, bodyOf(t, req), want)
	}
}

// TestBatchCreateBuild proves create sends only the spec keys given, in their JSON names and types,
// the idempotency key as a header, and refuses --within with --deadline and a bad --max-wait before
// anything is sent.
func TestBatchCreateBuild(t *testing.T) {
	c := mustFind(t, "batch", "create")
	req, err := c.Prepare(Values{"op": "support.reply", "within": "4h", "lanes": "batch,sync", "max-cost": 2.5,
		"max-wait": "90s", "open": true, "idempotency-key": "k1"})
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "POST" || req.Path != "/v1/batch/jobs" || len(req.Query) != 0 {
		t.Errorf("create: %s %s ?%s, want POST /v1/batch/jobs", req.Method, req.Path, req.Query.Encode())
	}
	jsonEqual(t, "create", req, `{"spec": {"operation": "support.reply", "within": "4h", "lanes": ["batch", "sync"],
		"max_cost_usd": 2.5, "max_wait_s": 90, "open": true}}`)
	if !reflect.DeepEqual(req.Header, map[string]string{core.HeaderIdempotencyKey: "k1"}) {
		t.Errorf("create: header %v, want only Idempotency-Key: k1", req.Header)
	}

	// The rest of the spec keys, each in its JSON name, and the rows.
	req, err = c.Prepare(Values{"op": "docs.embed", "deadline": "2026-12-01T09:00:00Z", "escalate": "auto", "confidence": 0.9,
		"min-chunk-rows": 500, "max-concurrency": 4, "rows": `{"custom_id": "a"}`})
	if err != nil {
		t.Fatal(err)
	}
	jsonEqual(t, "create with the other keys", req, `{"spec": {"operation": "docs.embed", "deadline": "2026-12-01T09:00:00Z",
		"escalate": "auto", "confidence": 0.9, "min_chunk_rows": 500, "max_concurrency": 4}, "rows": [{"custom_id": "a"}]}`)
	if req.Header != nil {
		t.Errorf("create without --idempotency-key: header %v, want none", req.Header)
	}

	for _, bad := range []struct {
		v    Values
		want string
	}{
		{Values{"op": "a.b", "within": "4h", "deadline": "2026-12-01T09:00:00Z"}, "set --within or --deadline, not both"},
		{Values{"op": "a.b", "max-wait": "1x"}, "--max-wait"},
		{Values{"op": "a.b", "max-wait": "1500ms"}, "--max-wait"},
		{Values{"op": "a.b", "deadline": "tomorrow"}, "--deadline"},
		{Values{"op": "a.b", "lanes": "batch,,sync"}, "--lanes"},
		{Values{"within": "4h"}, "--op is required"},
	} {
		if _, err := c.Prepare(bad.v); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("create %v: %v, want an error holding %q", bad.v, err, bad.want)
		}
	}
}

// TestBatchRowsArgument proves --rows is JSONL: each non-empty line one object, in order; a line that is
// not an object is an error naming its line; and a create or an add over its row cap is refused.
func TestBatchRowsArgument(t *testing.T) {
	rows := "{\"custom_id\": \"r1\"}\n\n{\"custom_id\": \"r2\", \"tenant\": \"t1\"}\r\n  {\"custom_id\": \"r3\"}  \n"
	req, err := mustFind(t, "batch", "add").Prepare(Values{"id": "j1", "rows": rows})
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "POST" || req.Path != "/v1/batch/jobs/j1/rows" {
		t.Errorf("add: %s %s, want POST /v1/batch/jobs/j1/rows", req.Method, req.Path)
	}
	jsonEqual(t, "add", req, `{"rows": [{"custom_id": "r1"}, {"custom_id": "r2", "tenant": "t1"}, {"custom_id": "r3"}]}`)

	for _, bad := range []struct {
		rows, want string
	}{
		{"{\"custom_id\": \"r1\"}\n[1]\n", "rows line 2: "},
		{"{\"custom_id\": \"r1\"}\n\n{not json\n", "rows line 3: "},
		{"null\n", "rows line 1: "},
		{"{\"a\": 1} {\"b\": 2}\n", "rows line 1: "},
		{"\n  \n", "no rows"},
	} {
		if _, err := mustFind(t, "batch", "add").Prepare(Values{"id": "j1", "rows": bad.rows}); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("add of %q: %v, want an error holding %q", bad.rows, err, bad.want)
		}
	}

	many := func(n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "{\"custom_id\": \"r%d\"}\n", i)
		}
		return b.String()
	}
	if _, err := mustFind(t, "batch", "create").Prepare(Values{"op": "a.b", "rows": many(core.BatchMaxCreateRows)}); err != nil {
		t.Errorf("create of 1000 rows: %v", err)
	}
	if _, err := mustFind(t, "batch", "create").Prepare(Values{"op": "a.b", "rows": many(core.BatchMaxCreateRows + 1)}); err == nil ||
		err.Error() != "rows: at most 1000 rows per request" {
		t.Errorf("create of 1001 rows: %v, want rows: at most 1000 rows per request", err)
	}
	if _, err := mustFind(t, "batch", "add").Prepare(Values{"id": "j1", "rows": many(core.BatchMaxAddRows)}); err != nil {
		t.Errorf("add of 10000 rows: %v", err)
	}
	if _, err := mustFind(t, "batch", "add").Prepare(Values{"id": "j1", "rows": many(core.BatchMaxAddRows + 1)}); err == nil ||
		err.Error() != "rows: at most 10000 rows per request" {
		t.Errorf("add of 10001 rows: %v, want rows: at most 10000 rows per request", err)
	}
	if _, err := mustFind(t, "batch", "add").Prepare(Values{"id": "j1"}); err == nil || !strings.Contains(err.Error(), "--rows is required") {
		t.Errorf("add without --rows: %v, want --rows is required", err)
	}
}

// TestBatchIDsEscaped proves a job id is one escaped path segment in every command that takes one.
func TestBatchIDsEscaped(t *testing.T) {
	for _, c := range []struct {
		words  []string
		v      Values
		method string
		path   string
		body   string
	}{
		{[]string{"batch", "show"}, Values{"id": "a/b"}, "GET", "/v1/batch/jobs/a%2Fb", ""},
		{[]string{"batch", "start"}, Values{"id": "a/b"}, "POST", "/v1/batch/jobs/a%2Fb/start", ""},
		{[]string{"batch", "close"}, Values{"id": "a/b"}, "POST", "/v1/batch/jobs/a%2Fb/close", ""},
		{[]string{"batch", "cancel"}, Values{"id": "a/b"}, "POST", "/v1/batch/jobs/a%2Fb/cancel", ""},
		{[]string{"batch", "cancel"}, Values{"id": "j1", "reason": "wrong file"}, "POST", "/v1/batch/jobs/j1/cancel", `{"reason":"wrong file"}`},
		{[]string{"batch", "add"}, Values{"id": "a/b", "rows": `{"custom_id": "r1"}`}, "POST", "/v1/batch/jobs/a%2Fb/rows", `{"rows":[{"custom_id":"r1"}]}`},
		{[]string{"batch", "results"}, Values{"id": "a?b"}, "GET", "/v1/batch/jobs/a%3Fb/results", ""},
	} {
		req, err := mustFind(t, c.words...).Prepare(c.v)
		if err != nil {
			t.Errorf("%v %v: %v", c.words, c.v, err)
			continue
		}
		if req.Method != c.method || req.Path != c.path || bodyOf(t, req) != c.body || len(req.Query) != 0 {
			t.Errorf("%v %v: %s %s ?%s %s, want %s %s %s", c.words, c.v, req.Method, req.Path, req.Query.Encode(), bodyOf(t, req), c.method, c.path, c.body)
		}
	}
	if _, err := mustFind(t, "batch", "show").Prepare(Values{}); err == nil || !strings.Contains(err.Error(), "<id> is required") {
		t.Errorf("show without an id: %v, want <id> is required", err)
	}
}

// TestBatchQueries proves list and results put exactly the filters given in the query.
func TestBatchQueries(t *testing.T) {
	req, err := mustFind(t, "batch", "list").Prepare(Values{"state": "running", "limit": 10})
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "GET" || req.Path != "/v1/batch/jobs" || req.Query.Encode() != "limit=10&state=running" || req.Body != nil {
		t.Errorf("list: %s %s ?%s", req.Method, req.Path, req.Query.Encode())
	}
	req, err = mustFind(t, "batch", "list").Prepare(Values{"operation": "support.reply", "cursor": "c1"})
	if err != nil {
		t.Fatal(err)
	}
	if req.Query.Encode() != "cursor=c1&operation=support.reply" {
		t.Errorf("list --operation --cursor: ?%s", req.Query.Encode())
	}
	req, err = mustFind(t, "batch", "list").Prepare(Values{})
	if err != nil || len(req.Query) != 0 {
		t.Errorf("list with no filter: ?%s %v, want no query", req.Query.Encode(), err)
	}
	req, err = mustFind(t, "batch", "results").Prepare(Values{"id": "j1", "state": "failed", "after": "99"})
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "GET" || req.Path != "/v1/batch/jobs/j1/results" || req.Query.Encode() != "after=99&state=failed" {
		t.Errorf("results: %s %s ?%s", req.Method, req.Path, req.Query.Encode())
	}
	req, err = mustFind(t, "batch", "results").Prepare(Values{"id": "j1", "limit": 5})
	if err != nil || req.Query.Encode() != "limit=5" {
		t.Errorf("results --limit 5: ?%s %v", req.Query.Encode(), err)
	}
}

// TestBatchToolNames proves the eight commands are MCP tools by their words, none CLI-only and none an
// audited write, each prints its answer as JSON but batch list, which prints a table like the other lists, and
// each summary is one plain line under 80 characters. Other batch commands may exist (later tasks add some): only
// these eight are checked.
func TestBatchToolNames(t *testing.T) {
	want := []string{"batch_add", "batch_cancel", "batch_close", "batch_create", "batch_list", "batch_results", "batch_show", "batch_start"}
	var got []string
	for _, c := range All() {
		if !slices.Contains(want, ToolName(c)) {
			continue
		}
		got = append(got, ToolName(c))
		if c.CLIOnly || c.Write || (c.Print != nil) != (ToolName(c) == "batch_list") {
			t.Errorf("bobr %s: CLIOnly %v, Write %v, Print set %v", strings.Join(c.Path, " "), c.CLIOnly, c.Write, c.Print != nil)
		}
		if len(c.Summary) >= 80 || strings.ContainsAny(c.Summary, "\n\u2014") {
			t.Errorf("bobr %s: summary %q is not one plain line under 80 characters", strings.Join(c.Path, " "), c.Summary)
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("batch tools %q, want %q", got, want)
	}
}
