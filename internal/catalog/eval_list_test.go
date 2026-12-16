// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"strings"
	"testing"
)

// TestEvalListPages: bobr eval list pages past the newest 50 as the route does: --limit and --cursor go to the
// route's limit and cursor, and a page with more after it ends with the cursor to pass next.
func TestEvalListPages(t *testing.T) {
	c := mustFind(t, "eval", "list")
	req, err := c.Prepare(Values{"limit": 2, "cursor": "r2", "suite": "smoke"})
	if err != nil || req.Path != "/admin/v1/eval/runs" || req.Query.Get("limit") != "2" || req.Query.Get("cursor") != "r2" ||
		req.Query.Get("suite") != "smoke" {
		t.Fatalf("eval list --limit 2 --cursor r2 --suite smoke: %+v %v", req, err)
	}
	if req, err = c.Prepare(Values{}); err != nil || req.Query.Has("limit") || req.Query.Has("cursor") {
		t.Fatalf("eval list: %+v %v, want no limit and no cursor", req, err)
	}

	run := func(id string) map[string]any {
		return map[string]any{"id": id, "kind": "run", "suite": "smoke", "status": "done", "spent_usd": 0,
			"created_at": "2026-03-01T10:00:00Z"}
	}
	out := printed(t, c, map[string]any{"runs": []any{run("r3"), run("r4")}, "next_cursor": "r4"})
	if lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n"); len(lines) != 4 || lines[3] != "more: --cursor r4" {
		t.Errorf("a page with more printed\n%s\nwant a header, two rows and more: --cursor r4", out)
	}
	if out = printed(t, c, map[string]any{"runs": []any{run("r5")}}); strings.Contains(out, "more:") {
		t.Errorf("the last page printed\n%s\nwant no more line", out)
	}
}
