// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"
)

func TestPromptHistoryBuild(t *testing.T) {
	prepare := func(words []string, v Values) Request {
		t.Helper()
		c, _, ok := Find(words)
		if !ok || c.Write || (c.Print == nil && c.PrintArgs == nil) {
			t.Fatalf("%v: found %v", words, ok)
		}
		req, err := c.Prepare(v)
		if err != nil {
			t.Fatalf("%v: %v", words, err)
		}
		if req.Method != "GET" || req.Body != nil {
			t.Fatalf("%v: %+v", words, req)
		}
		return req
	}

	req := prepare([]string{"prompt", "history"}, Values{"name": "support/reply-system"})
	if req.Path != "/admin/v1/prompts/support%2Freply-system/versions" || req.Query.Encode() != "" {
		t.Errorf("history: %+v", req)
	}
	req = prepare([]string{"prompt", "history"}, Values{"name": "support/reply-system", "limit": 2, "before": 4})
	if req.Query.Encode() != "before=4&limit=2" {
		t.Errorf("history with flags: %s", req.Query.Encode())
	}

	req = prepare([]string{"prompt", "diff"}, Values{"name": "support/reply-system", "from": 1, "to": 2})
	if req.Path != "/admin/v1/prompts/support%2Freply-system/diff" || req.Query.Encode() != "from=1&to=2" {
		t.Errorf("diff: %+v", req)
	}
	if c, _, _ := Find([]string{"prompt", "diff"}); func() error { _, err := c.Prepare(Values{"name": "a", "from": 1}); return err }() == nil {
		t.Error("diff without --to: no error")
	}

	// stats: the default is 7 days back.
	req = prepare([]string{"prompt", "stats"}, Values{"name": "support/reply-system"})
	since, err := time.Parse(time.RFC3339, req.Query.Get("since"))
	if req.Path != "/admin/v1/prompts/support%2Freply-system/stats" || err != nil ||
		since.Sub(time.Now().AddDate(0, 0, -7)).Abs() > time.Minute {
		t.Errorf("stats: %+v", req)
	}
	for _, c := range []struct {
		in   string
		back time.Duration
	}{{"7d", 7 * 24 * time.Hour}, {"1d", 24 * time.Hour}, {"24h", 24 * time.Hour}, {"90m", 90 * time.Minute}} {
		req := prepare([]string{"prompt", "stats"}, Values{"name": "a", "since": c.in})
		if since, err := time.Parse(time.RFC3339, req.Query.Get("since")); err != nil || since.Sub(time.Now().Add(-c.back)).Abs() > time.Minute {
			t.Errorf("--since %s: %s", c.in, req.Query.Get("since"))
		}
	}
	for in, want := range map[string]string{"2026-10-01": "2026-10-01T00:00:00Z", "2026-10-01T15:04:05Z": "2026-10-01T15:04:05Z"} {
		if req := prepare([]string{"prompt", "stats"}, Values{"name": "a", "since": in}); req.Query.Get("since") != want {
			t.Errorf("--since %s: %s, want %s", in, req.Query.Get("since"), want)
		}
	}
	c, _, _ := Find([]string{"prompt", "stats"})
	// More than 100000 days back gives a time outside RFC 3339, which the server refuses: a usage error instead.
	for _, in := range []string{"soon", "d", "-1d", "-1h", "1w", "100001d", "99999999999999d"} {
		_, err := c.Prepare(Values{"name": "a", "since": in})
		if err == nil || err.Error() != `--since must be like 7d, 24h, 2026-10-01 or 2026-10-01T15:04:05Z, not "`+in+`"` {
			t.Errorf("--since %s: %v", in, err)
		}
	}
}

func TestPromptSinceMaxDays(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	if got, err := promptSince("100000d", now); err != nil || got != now.AddDate(0, 0, -100000).Format(time.RFC3339) {
		t.Errorf("100000d: %q, %v", got, err)
	}
}

func TestPromptHistoryPrint(t *testing.T) {
	for _, c := range []struct {
		name  string
		print func(w io.Writer, body []byte) error
		body  string
		want  string
	}{
		{"history", printPromptHistory,
			`{"name":"a/b","versions":[` +
				`{"version":3,"created_at":"2026-06-02T09:30:59Z","actor":"admin","reason":"back","labels":[]},` +
				`{"version":2,"created_at":"2026-06-01T11:00:00+02:00","actor":"agent","reason":"gone","deleted":true,"labels":[]},` +
				`{"version":1,"created_at":"2026-06-01T08:00:00Z","actor":"admin","reason":"first","labels":["production","staging"]}]}`,
			"VERSION  WHEN              BY     LABELS              REASON\n" +
				"v3       2026-06-02 09:30  admin  -                   back\n" +
				"v2       2026-06-01 09:00  agent  -                   gone (deleted)\n" +
				"v1       2026-06-01 08:00  admin  production,staging  first\n"},
		{"history page", printPromptHistory,
			`{"versions":[{"version":5,"created_at":"2026-06-02T09:30:00Z","actor":"admin","reason":"x","labels":["production"]}]}`,
			"VERSION  WHEN              BY     LABELS      REASON\n" +
				"v5       2026-06-02 09:30  admin  production  x\n" +
				"more: --before 5\n"},
		{"history empty", printPromptHistory, `{"name":"a/b","versions":[]}`, "no versions\n"},
		{"history no fields", printPromptHistory, `{"ok":true}`, "no versions\n"},

		{"diff", printPromptDiff,
			`{"diff":"--- v1\n+++ v2\n@@ -1 +1 @@\n-Hi {{a}}\n+Hello {{b}}\n","variables_added":["b"],"variables_removed":["a"]}`,
			"--- v1\n+++ v2\n@@ -1 +1 @@\n-Hi {{a}}\n+Hello {{b}}\nvariables added: b\nvariables removed: a\n"},
		{"diff two added", printPromptDiff,
			`{"diff":"--- v1\n+++ v2\n","variables_added":["b","c"],"variables_removed":[]}`,
			"--- v1\n+++ v2\nvariables added: b, c\n"},
		{"diff variables only", printPromptDiff, `{"diff":"","variables_added":["tone"],"variables_removed":[]}`,
			"variables added: tone\n"},
		{"diff empty", printPromptDiff, `{"diff":"","variables_added":[],"variables_removed":[]}`, "no difference\n"},
		{"diff no fields", printPromptDiff, `{"ok":true}`, "no difference\n"},

		{"stats", printPromptStats,
			`{"name":"a/b","since":"2026-06-01T00:00:00Z","versions":[` +
				`{"version":2,"calls":1,"refused":0,"errors":0,"cost_usd":0.001,"p50_ms":200,"p95_ms":200,"mean_input_tokens":5,"mean_output_tokens":2},` +
				`{"version":1,"calls":3,"refused":1,"errors":1,"cost_usd":0.006,"p50_ms":200,"p95_ms":290,"mean_input_tokens":20,"mean_output_tokens":6.25}]}`,
			"VERSION  CALLS  REFUSED  ERRORS  COST_USD  P50_MS  P95_MS  IN    OUT\n" +
				"v2       1      0        0       0.001000  200     200     5.0   2.0\n" +
				"v1       3      1        1       0.006000  200     290     20.0  6.2\n"},
		{"stats empty", printPromptStats, `{"name":"a/b","since":"2026-06-01T00:00:00Z","versions":[]}`,
			"no calls since 2026-06-01T00:00:00Z\n"},
		{"stats no fields", printPromptStats, `{"ok":true}`, "no calls\n"},
	} {
		var b bytes.Buffer
		if err := c.print(&b, []byte(c.body)); err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got := b.String(); got != c.want {
			t.Errorf("%s printed\n%s\nwant\n%s", c.name, got, c.want)
		}
	}
	if err := printPromptHistory(io.Discard, []byte("not json")); err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Errorf("history of a body that is not JSON: %v", err)
	}
}
