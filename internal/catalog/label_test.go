// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

// labelBody answers the JSON body bobr label enqueue sends for v.
func labelBody(t *testing.T, v Values) map[string]any {
	t.Helper()
	req, err := mustFind(t, "label", "enqueue").Prepare(v)
	if err != nil {
		t.Fatalf("Prepare(%v): %v", v, err)
	}
	if req.Method != "POST" || req.Path != "/admin/v1/eval/labels/enqueue" {
		t.Fatalf("Prepare(%v) = %s %s", v, req.Method, req.Path)
	}
	b, err := json.Marshal(req.Body)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(b, &body); err != nil {
		t.Fatal(err)
	}
	return body
}

func TestLabelEnqueueBuild(t *testing.T) {
	run := "0193b3a0-0000-7000-8000-000000000001"
	body := labelBody(t, Values{"rubric": "helpful", "from-run": run})
	if len(body) != 2 || body["rubric"] != "helpful" || body["run"] != run {
		t.Fatalf("--from-run sends %v", body)
	}
	body = labelBody(t, Values{"rubric": "helpful", "from-run": run, "case": []string{"c01", "c02"}})
	if cs, _ := body["cases"].([]any); len(cs) != 2 || cs[0] != "c01" || cs[1] != "c02" || body["run"] != run {
		t.Fatalf("--from-run --case sends %v", body)
	}
	if _, err := mustFind(t, "label", "enqueue").Prepare(Values{"rubric": "helpful", "from-calls": true, "op": "support.reply",
		"since": "7d", "case": []string{"c01"}}); err == nil || err.Error() != "--case goes with --from-run" {
		t.Errorf("--case with --from-calls: %v, want --case goes with --from-run", err)
	}

	body = labelBody(t, Values{"rubric": "helpful", "from-calls": true, "op": "support.reply", "since": "7d", "n": 10})
	calls, _ := body["calls"].(map[string]any)
	if body["run"] != nil || calls == nil || calls["operation"] != "support.reply" || calls["n"] != 10.0 || calls["until"] != nil {
		t.Fatalf("--from-calls sends %v", body)
	}
	since, err := time.Parse(time.RFC3339, calls["since"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(since) - 7*24*time.Hour; d < -time.Minute || d > time.Minute {
		t.Fatalf("since %s is not 7 days back", since)
	}

	for _, v := range []Values{
		{"rubric": "helpful", "from-run": run, "from-calls": true, "op": "support.reply", "since": "7d"},
		{"rubric": "helpful"},
		{"rubric": "helpful", "from-calls": true, "op": "support.reply"},
		{"rubric": "helpful", "from-calls": true, "since": "7d"},
		{"rubric": "helpful", "from-calls": true, "op": "support.reply", "since": "last week"},
	} {
		if _, err := mustFind(t, "label", "enqueue").Prepare(v); err == nil {
			t.Errorf("Prepare(%v) built a request, want a usage error", v)
		}
	}

	// --n 0 is refused, not sent: the server reads n 0 as its default of 50.
	for _, v := range []Values{
		{"rubric": "helpful", "from-calls": true, "op": "support.reply", "since": "7d", "n": 0},
		{"rubric": "helpful", "from-calls": true, "op": "support.reply", "since": "7d", "n": 1001},
		{"rubric": "r", "from-traces": true, "where": "tag:vip", "since": "7d", "n": 0},
	} {
		if _, err := mustFind(t, "label", "enqueue").Prepare(v); err == nil || err.Error() != "--n must be 1 to 1000" {
			t.Errorf("Prepare(%v): %v, want --n must be 1 to 1000", v, err)
		}
	}
}

func TestLabelTime(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct{ in, want string }{
		{"7d", "2026-11-19T12:00:00Z"},
		{"24h", "2026-11-25T12:00:00Z"},
		{"90m", "2026-11-26T10:30:00Z"},
		{"2026-11-01T08:00:00+02:00", "2026-11-01T06:00:00Z"},
	} {
		if got, err := labelTime("since", c.in, now); err != nil || got != c.want {
			t.Errorf("labelTime(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	if _, err := labelTime("until", "-1h", now); err == nil || !strings.Contains(err.Error(), "--until") {
		t.Errorf("labelTime(-1h): %v, want an error naming --until", err)
	}
}

func TestLabelPrint(t *testing.T) {
	var b bytes.Buffer
	if err := mustFind(t, "label", "enqueue").Print(&b, []byte(`{"added":34,"duplicates":0,"skipped":0}`)); err != nil {
		t.Fatal(err)
	}
	if b.String() != "added 34, duplicates 0, skipped 0\nnext: bobr label queues\n" {
		t.Fatalf("enqueue printed %q", b.String())
	}

	queues := mustFind(t, "label", "queues")
	for _, c := range []struct{ body, want string }{
		{`{"queues":[{"rubric":"helpful","pending":0,"done":34,"skipped":0,"locked":0}]}`,
			"helpful: 0 pending, 34 done\nnext: bobr judge calibrate <judge>\n"},
		{`{"queues":[{"rubric":"accurate","pending":3,"done":1,"skipped":2,"locked":1},{"rubric":"helpful","pending":2,"done":0,"skipped":0,"locked":0}]}`,
			"accurate: 3 pending, 1 done, 2 skipped, 1 locked\nhelpful: 2 pending, 0 done\nnext: open Labels in the app to label 5 pending items\n"},
		{`{"queues":[{"rubric":"tone","pending":3,"done":0,"skipped":0,"locked":0,"judges":[{"judge":"tone","to_go":18},{"judge":"warm","to_go":1}]}]}`,
			"tone: 3 pending, 0 done\n  judge tone needs 18 more held-out labels\n  judge warm needs 1 more held-out label\n" +
				"next: open Labels in the app to label 3 pending items\n"},
		{`{"queues":[]}`, "no label queues\nnext: bobr label enqueue --rubric <rubric> --from-run <run>\n"},
	} {
		b.Reset()
		if err := queues.Print(&b, []byte(c.body)); err != nil {
			t.Fatal(err)
		}
		if b.String() != c.want {
			t.Errorf("queues printed %q, want %q", b.String(), c.want)
		}
	}
	req, err := queues.Prepare(Values{})
	if err != nil || req.Method != "GET" || req.Path != "/admin/v1/eval/labels" {
		t.Fatalf("queues builds %+v, %v", req, err)
	}
}

// Observability task 76: label enqueue --from-traces sends the traces source; every misuse is a usage error.
func TestLabelEnqueueFromTraces(t *testing.T) {
	const a, b = "0af7651916cd43dd8448eb211c80319c", "7a1b2c3d4e5f60718293a4b5c6d7e8f9"
	body := labelBody(t, Values{"rubric": "r", "from-traces": true, "trace": []string{a, b}})
	src, _ := body["traces"].(map[string]any)
	if len(body) != 2 || body["rubric"] != "r" || len(src) != 1 || !reflect.DeepEqual(src["trace_ids"], []any{a, b}) {
		t.Fatalf("--trace A --trace B sends %v", body)
	}

	body = labelBody(t, Values{"rubric": "r", "from-traces": true, "where": "tag:vip", "since": "7d", "n": 10})
	src, _ = body["traces"].(map[string]any)
	if src == nil || src["where"] != "tag:vip" || src["n"] != 10.0 || src["until"] != nil || src["trace_ids"] != nil {
		t.Fatalf("--where --since --n sends %v", body)
	}
	since, err := time.Parse(time.RFC3339, src["since"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(since) - 7*24*time.Hour; d < -time.Minute || d > time.Minute {
		t.Fatalf("since %s is not 7 days back", since)
	}
	body = labelBody(t, Values{"rubric": "r", "from-traces": true, "where": "tag:vip", "since": "7d", "until": "1h"})
	if src, _ = body["traces"].(map[string]any); src["until"] == nil {
		t.Fatalf("--until sends %v", body)
	}

	for _, c := range []struct {
		v    Values
		want string
	}{
		{Values{"rubric": "r"}, "name one source: --from-run, --from-calls or --from-traces"},
		{Values{"rubric": "r", "from-run": "x", "from-traces": true, "trace": []string{a}}, "name one source: --from-run, --from-calls or --from-traces"},
		{Values{"rubric": "r", "from-calls": true, "from-traces": true, "trace": []string{a}}, "name one source: --from-run, --from-calls or --from-traces"},
		{Values{"rubric": "r", "from-run": "x", "trace": []string{a}}, "--trace and --where go with --from-traces"},
		{Values{"rubric": "r", "from-calls": true, "op": "support.reply", "since": "7d", "where": "tag:vip"}, "--trace and --where go with --from-traces"},
		{Values{"rubric": "r", "from-traces": true}, "--from-traces needs --trace or --where"},
		{Values{"rubric": "r", "from-traces": true, "where": "tag:vip"}, "--since is required with --where"},
		{Values{"rubric": "r", "from-traces": true, "trace": []string{a}, "op": "support.reply"}, "--op goes with --from-calls"},
	} {
		if _, err := mustFind(t, "label", "enqueue").Prepare(c.v); err == nil || err.Error() != c.want {
			t.Errorf("Prepare(%v): %v, want %q", c.v, err, c.want)
		}
	}
}
