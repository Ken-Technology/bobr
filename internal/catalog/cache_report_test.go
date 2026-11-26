// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestCacheReportCommands(t *testing.T) {
	report := mustFind(t, "cache", "report")
	refresh := mustFind(t, "cache", "refresh")
	if report.Write || refresh.Write || report.Print == nil || refresh.Print == nil {
		t.Fatalf("write %v / %v: want neither a Write command", report.Write, refresh.Write)
	}
	if report.Mutates || !refresh.Mutates {
		t.Errorf("mutates %v / %v: refresh writes prediction rows, report reads", report.Mutates, refresh.Mutates)
	}

	req, err := report.Prepare(Values{"op": "support.reply", "since": "2026-11-01"})
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "GET" || req.Path != "/admin/v1/cache/report" || req.Body != nil ||
		req.Query.Encode() != "operation=support.reply&since=2026-11-01T00%3A00%3A00Z" {
		t.Fatalf("report request %+v, query %s", req, req.Query.Encode())
	}
	req, err = report.Prepare(Values{"since": "10m", "until": "2026-11-02T10:00:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	since, err := time.Parse(time.RFC3339, req.Query.Get("since"))
	if want := time.Now().Add(-10 * time.Minute); err != nil || since.Sub(want).Abs() > time.Minute ||
		req.Query.Get("until") != "2026-11-02T10:00:00Z" {
		t.Fatalf("since 10m: %s", req.Query.Encode())
	}
	if _, err := report.Prepare(Values{"until": "soon"}); err == nil || !strings.Contains(err.Error(), "--until") {
		t.Errorf("--until soon: %v, want an error naming --until", err)
	}

	req, err = refresh.Prepare(Values{"op": "support.reply"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(req.Body)
	if req.Method != "POST" || req.Path != "/admin/v1/cache/refresh" || string(b) != `{"operation":"support.reply"}` ||
		len(req.Header) != 0 || len(req.Query) != 0 {
		t.Fatalf("refresh request %+v, body %s", req, b)
	}
	req, err = refresh.Prepare(Values{"since": "2026-11-01"})
	if b, _ = json.Marshal(req.Body); err != nil || string(b) != `{"since":"2026-11-01T00:00:00Z"}` {
		t.Fatalf("refresh --since: %s %v", b, err)
	}
	if _, err := refresh.Prepare(Values{"since": "soon"}); err == nil || !strings.Contains(err.Error(), "--since") {
		t.Errorf("--since soon: %v, want an error naming --since", err)
	}

	var out bytes.Buffer
	if err := refresh.Print(&out, []byte(`{"rows":3,"alerts":1}`)); err != nil || out.String() != "Wrote 3 prediction rows; raised 1 alerts.\n" {
		t.Errorf("refresh print %q %v", out.String(), err)
	}
	out.Reset()
	body := `{"rows":[{"operation":"support.reply","variant":"default","vendor":"fake-a","vendor_model":"small-1","calls":600,` +
		`"predicted_read":0.8512,"predicted_write":0.1,"modeled_read":0.79,"achieved_read":0.8,"achieved_write":null,"tier":"hot",` +
		`"error_30d":null,"plan_id":0,"calibration_id":0,"computed_at":"2026-11-02T10:00:00Z"}]}`
	if err := report.Print(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 || strings.Join(strings.Fields(lines[0]), " ") != "OPERATION VARIANT VENDOR CALLS PREDICTED MODELED ACHIEVED TIER ERROR 30D" ||
		strings.Join(strings.Fields(lines[1]), " ") != "support.reply default fake-a 600 85.1% 79.0% 80.0% hot -" {
		t.Errorf("report print:\n%s", out.String())
	}
	out.Reset()
	if err := report.Print(&out, []byte(`{"rows":[]}`)); err != nil || out.String() != "no prediction rows in this period\n" {
		t.Errorf("empty report print %q %v", out.String(), err)
	}
}
