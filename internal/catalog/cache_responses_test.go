// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestCacheStatsCommand(t *testing.T) {
	c := mustFind(t, "cache", "stats")
	if c.Write || c.Print == nil {
		t.Fatalf("cache stats: write %v, print %v", c.Write, c.Print != nil)
	}
	req, err := c.Prepare(Values{"op": "support.reply", "since": "2026-10-01"})
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "GET" || req.Path != "/admin/v1/cache/stats" || req.Body != nil ||
		req.Query.Encode() != "operation=support.reply&since=2026-10-01T00%3A00%3A00Z" {
		t.Fatalf("request %+v, query %s", req, req.Query.Encode())
	}
	req, err = c.Prepare(Values{"until": "2026-11-01T10:00:00Z", "since": "2026-10-01T10:00:00Z"})
	if err != nil || req.Query.Get("until") != "2026-11-01T10:00:00Z" || req.Query.Get("since") != "2026-10-01T10:00:00Z" {
		t.Fatalf("since and until: %v %v", req.Query, err)
	}

	// No flags: since is 7 days back, and there is no operation and no until.
	req, err = c.Prepare(Values{})
	if err != nil {
		t.Fatal(err)
	}
	since, err := time.Parse(time.RFC3339, req.Query.Get("since"))
	if want := time.Now().Add(-7 * 24 * time.Hour); err != nil || since.Sub(want).Abs() > time.Minute {
		t.Fatalf("default since %q, want about %v", req.Query.Get("since"), want)
	}
	if req.Query.Has("until") || req.Query.Has("operation") {
		t.Fatalf("default query %s", req.Query.Encode())
	}
	// --until alone sends no since, so the server takes the 7 days before it: a since of 7 days before now
	// would come after an older until.
	req, err = c.Prepare(Values{"until": "2026-10-01"})
	if err != nil || req.Query.Encode() != "until=2026-10-01T00%3A00%3A00Z" {
		t.Fatalf("--until alone: %s %v, want until only", req.Query.Encode(), err)
	}

	for _, flag := range []string{"since", "until"} {
		if _, err := c.Prepare(Values{flag: "soon"}); err == nil || !strings.Contains(err.Error(), "--"+flag) {
			t.Errorf("--%s soon: %v, want an error naming --%s", flag, err, flag)
		}
	}
}

func TestCachePurgeCommand(t *testing.T) {
	c := mustFind(t, "cache", "purge")
	if !c.Write || !c.NeedsReason || c.Print == nil {
		t.Fatalf("cache purge: write %v, needs reason %v", c.Write, c.NeedsReason)
	}
	body := func(req Request) string {
		t.Helper()
		b, err := json.Marshal(req.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	req, err := c.Prepare(Values{"tenant": "t1", "reason": "test"})
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "POST" || req.Path != "/admin/v1/cache/purge" || body(req) != `{"tenant":"t1"}` ||
		req.Header[core.HeaderReason] != "test" || req.Query.Has("dry_run") {
		t.Fatalf("request %+v, body %s", req, body(req))
	}
	req, err = c.Prepare(Values{"tenant": "t1", "reason": "test", "dry-run": true, "on-behalf-of": "issue-7"})
	if err != nil || req.Query.Get("dry_run") != "true" || req.Header[core.HeaderOnBehalf] != "issue-7" {
		t.Fatalf("dry run: %+v, %v", req, err)
	}
	req, err = c.Prepare(Values{"all": true, "reason": "test"})
	if err != nil || body(req) != `{"all":true}` {
		t.Fatalf("--all: %s, %v", body(req), err)
	}
	req, err = c.Prepare(Values{"op": "support.reply", "reason": "test"})
	if err != nil || body(req) != `{"operation":"support.reply"}` {
		t.Fatalf("--op: %s, %v", body(req), err)
	}

	for _, v := range []Values{
		{"reason": "test"},
		{"all": false, "reason": "test"},
		{"op": "x", "all": true, "reason": "test"},
		{"op": "x", "tenant": "t1", "reason": "test"},
	} {
		if _, err := c.Prepare(v); err == nil || err.Error() != "give exactly one of --op, --tenant or --all" {
			t.Errorf("%v: %v, want the usage error", v, err)
		}
	}
	if _, err := c.Prepare(Values{"all": true}); err == nil || !strings.Contains(err.Error(), "--reason") {
		t.Errorf("no reason: %v, want --reason is required", err)
	}
}

func TestPrintCacheStats(t *testing.T) {
	c := mustFind(t, "cache", "stats")
	const answer = `{"since":"2026-10-01T00:00:00Z","until":"2026-10-08T00:00:00Z","operations":[
		{"operation":"support.reply","calls":12,"statuses":{"off":0,"hit":3,"miss":5,"partial":0,"bypass":3,"refresh":1},
		 "hit_rate":0.333333,"bypass_reasons":{"tools":2,"no_tenant":1},"saved_usd":0.0125,"saved_ms":2460,"entries":5,"bytes":20480},
		{"operation":"billing.ask","calls":2,"statuses":{"off":2,"hit":0,"miss":0,"partial":0,"bypass":0,"refresh":0},
		 "hit_rate":0,"bypass_reasons":{},"saved_usd":0,"saved_ms":0,"entries":0,"bytes":0}]}`
	var out bytes.Buffer
	if err := c.Print(&out, []byte(answer)); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		strings.Fields("OPERATION CALLS HIT MISS REFRESH BYPASS OFF HIT_RATE SAVED_USD SAVED_S ENTRIES BYTES TOP_BYPASS"),
		strings.Fields("support.reply 12 3 5 1 3 0 33.3% 0.012500 2.5 5 20480 tools (2)"),
		strings.Fields("billing.ask 2 0 0 0 0 2 0.0% 0.000000 0.0 0 0 -"),
	}
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if len(lines) != len(want) {
		t.Fatalf("printed:\n%s", out.String())
	}
	for i, l := range lines {
		if got := strings.Fields(l); strings.Join(got, " ") != strings.Join(want[i], " ") {
			t.Errorf("line %d: %q, want %q", i, got, want[i])
		}
	}
	// The columns line up: tabwriter, not a single space.
	if !strings.Contains(lines[0], "OPERATION      CALLS") {
		t.Errorf("header %q is not aligned", lines[0])
	}

	// A tie between bypass reasons picks the first by name.
	out.Reset()
	tie := `{"operations":[{"operation":"a","calls":2,"statuses":{"bypass":2},"bypass_reasons":{"tools":1,"no_tenant":1}}]}`
	if err := c.Print(&out, []byte(tie)); err != nil || !strings.Contains(out.String(), "no_tenant (1)") {
		t.Errorf("tie: %q, %v", out.String(), err)
	}

	out.Reset()
	if err := c.Print(&out, []byte(`{"since":"2026-10-01T00:00:00Z","until":"2026-10-08T00:00:00Z","operations":[]}`)); err != nil ||
		out.String() != "no calls or entries in this period\n" {
		t.Errorf("no rows: %q, %v", out.String(), err)
	}
}

func TestPrintCachePurge(t *testing.T) {
	c := mustFind(t, "cache", "purge")
	var out bytes.Buffer
	if err := c.Print(&out, []byte(`{"deleted":3,"change_id":42}`)); err != nil || out.String() != "deleted 3 stored answers (change 42)\n" {
		t.Errorf("purge: %q, %v", out.String(), err)
	}
	out.Reset()
	if err := c.Print(&out, []byte(`{"deleted":3,"change_id":0}`)); err != nil ||
		out.String() != "would delete 3 stored answers (dry run: nothing was deleted)\n" {
		t.Errorf("dry run: %q, %v", out.String(), err)
	}
}
