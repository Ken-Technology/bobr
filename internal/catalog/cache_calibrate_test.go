// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestCacheCalibrateCommand(t *testing.T) {
	c := mustFind(t, "cache", "calibrate")
	if !c.Write || c.NeedsReason || c.Print == nil {
		t.Fatalf("cache calibrate: write %v, needs reason %v, print %v", c.Write, c.NeedsReason, c.Print != nil)
	}
	req, err := c.Prepare(Values{"vendor": "fake-a", "since": "2026-11-01", "dry-run": true})
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(req.Body)
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "POST" || req.Path != "/admin/v1/cache/calibrate" || req.Query.Encode() != "dry_run=true" ||
		string(body) != `{"vendor":"fake-a","since":"2026-11-01T00:00:00Z"}` || req.Header[core.HeaderReason] != "bobr cache calibrate" {
		t.Fatalf("request %+v, body %s", req, body)
	}

	// No flags: an empty body, which the route reads as the 7 days before now.
	req, err = c.Prepare(Values{})
	if err != nil {
		t.Fatal(err)
	}
	if body, _ := json.Marshal(req.Body); string(body) != `{}` || req.Query.Has("dry_run") {
		t.Fatalf("no flags: body %s, query %s", body, req.Query.Encode())
	}
	if _, err := c.Prepare(Values{"since": "soon"}); err == nil || !strings.Contains(err.Error(), "--since") {
		t.Errorf("--since soon: %v, want an error naming --since", err)
	}
}

func TestCacheCalibratePrint(t *testing.T) {
	var buf bytes.Buffer
	if err := printCacheCalibrations(&buf, []byte(`{"calibrations":[]}`)); err != nil {
		t.Fatal(err)
	}
	if buf.String() != "No vendor model has 500 calls in the window.\n" {
		t.Errorf("empty: %q", buf.String())
	}
	for _, tc := range []struct {
		id   int
		last string
	}{{7, "fake-a  m1     4         0.5         1.3 pp  600"}, {0, "(dry run: nothing was stored)"}} {
		buf.Reset()
		body := `{"calibrations":[{"id":` + string(rune('0'+tc.id)) +
			`,"vendor":"fake-a","vendor_model":"m1","replicas":4,"stickiness":0.5,"error":0.0134,"calls":600}]}`
		if err := printCacheCalibrations(&buf, []byte(body)); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
		if lines[0] != "VENDOR  MODEL  REPLICAS  STICKINESS  ERROR   CALLS" || lines[len(lines)-1] != tc.last {
			t.Errorf("id %d: %q", tc.id, buf.String())
		}
	}
}
