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

func TestQueryTime(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.FixedZone("plus2", 2*3600)) // 10:00 UTC
	for _, c := range []struct{ in, want string }{
		{"2026-11-24T10:00:00Z", "2026-11-24T10:00:00Z"},
		{"2026-11-24T10:00:00+02:00", "2026-11-24T10:00:00+02:00"},
		{"90m", "2026-11-24T08:30:00Z"},
		{"2h", "2026-11-24T08:00:00Z"},
		{"7d", "2026-11-17T10:00:00Z"},
		{"0h", "2026-11-24T10:00:00Z"},
	} {
		if got, err := queryTime("since", c.in, now); err != nil || got != c.want {
			t.Errorf("queryTime(since, %q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	for _, flag := range []string{"since", "until"} {
		want := "--" + flag + " takes an RFC 3339 time or a duration like 1h or 7d"
		for _, in := range []string{"1w", "-1h", "+1h", "soon", "", "h", "1.5h", " 1h", "2026-11-24", "99999999999999999d"} {
			if got, err := queryTime(flag, in, now); err == nil || err.Error() != want {
				t.Errorf("queryTime(%s, %q) = %q, %v; want the error %q", flag, in, got, err, want)
			}
		}
	}
}

func TestQueryCommand(t *testing.T) {
	c, _, ok := Find([]string{"query"})
	if !ok || c.Write || c.Print == nil {
		t.Fatalf("query command: found %v, write %v", ok, c.Write)
	}
	if _, err := c.Prepare(Values{}); err == nil || err.Error() != "give --measure, or --view to run a saved view" {
		t.Fatalf("no --measure and no --view: %v", err)
	}
	body := func(v Values) string {
		t.Helper()
		req, err := c.Prepare(v)
		if err != nil {
			t.Fatalf("%v: %v", v, err)
		}
		if req.Method != "POST" || req.Path != "/admin/v1/query" || req.Query != nil {
			t.Fatalf("%v: request %+v", v, req)
		}
		b, err := json.Marshal(req.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	// Only what was given is sent; commas split, blanks dropped.
	if got, want := body(Values{"measure": "calls, errors,,cost_usd,"}), `{"measures":["calls","errors","cost_usd"]}`; got != want {
		t.Errorf("--measure only: %s, want %s", got, want)
	}
	if got, want := body(Values{"view": "daily"}), `{"saved":"daily"}`; got != want {
		t.Errorf("--view only: %s, want %s", got, want)
	}
	got := body(Values{"measure": "calls", "by": "operation,vendor", "where": "vendor:fake-a", "since": "2026-11-24T08:00:00Z",
		"until": "2026-11-24T10:00:00+02:00", "interval": "hour", "compare": "previous", "order": "-calls", "limit": 5,
		"view": "daily", "calls": true, "raw": true})
	want := `{"grain":"calls","measures":["calls"],"by":["operation","vendor"],"where":"vendor:fake-a","since":"2026-11-24T08:00:00Z",` +
		`"until":"2026-11-24T10:00:00+02:00","interval":"hour","compare":"previous","order":"-calls","limit":5,"raw":true,"saved":"daily"}`
	if got != want {
		t.Errorf("every flag:\ngot  %s\nwant %s", got, want)
	}
	// A duration is now minus that.
	before := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	req, err := c.Prepare(Values{"measure": "calls", "since": "2h"})
	if err != nil {
		t.Fatal(err)
	}
	if q := req.Body.(core.QuerySpec); q.Since.Before(before) || q.Since.After(time.Now().Add(-2*time.Hour)) || !q.Until.IsZero() {
		t.Errorf("--since 2h: since %v until %v", q.Since, q.Until)
	}
	if _, err := c.Prepare(Values{"measure": "calls", "until": "soon"}); err == nil || !strings.Contains(err.Error(), "--until") {
		t.Errorf("--until soon: %v", err)
	}
}

func TestPrintQuery(t *testing.T) {
	show := func(res string) string {
		t.Helper()
		var b bytes.Buffer
		if err := printQuery(&b, []byte(res)); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	columns := `[{"name":"vendor","kind":"key"},{"name":"calls","kind":"measure","unit":"count","additive":true},` +
		`{"name":"cost_usd","kind":"measure","unit":"usd","additive":true},{"name":"error_rate","kind":"measure","unit":"ratio"}]`
	got := show(`{"columns":` + columns + `,"rows":[{"keys":["fake-a"],"values":[2,0.000003008,0.5]},` +
		`{"keys":["_other"],"values":[1,0.00000001,null]}],"totals":{"keys":[],"values":[3,0.000003018,0.25]},` +
		`"filters":[],"source":"raw","approximate":false}`)
	want := "VENDOR  CALLS  COST_USD     ERROR_RATE\n" +
		"fake-a  2      0.000003008  0.5\n" +
		"_other  1      0.00000001   -\n" +
		"TOTAL   3      0.000003018  0.25\n"
	if got != want {
		t.Errorf("by vendor:\n%s\nwant\n%s", got, want)
	}

	got = show(`{"columns":[{"name":"cost_usd","kind":"measure","unit":"usd","additive":true}],"rows":[{"keys":[],"values":[1.5]}],` +
		`"totals":{"keys":[],"values":[1.5]},"filters":[],"source":"raw","approximate":false}`)
	if want := "       COST_USD\n       1.5\nTOTAL  1.5\n"; got != want {
		t.Errorf("no keys:\n%q\nwant\n%q", got, want)
	}

	got = show(`{"columns":[{"name":"vendor","kind":"key"},{"name":"hour","kind":"time"},{"name":"calls","kind":"measure","unit":"count"}],` +
		`"rows":[{"keys":["fake-a","2026-11-24T10:00:00Z"],"values":[4]}],"totals":{"keys":[],"values":[4]},"filters":[],"source":"raw"}`)
	if want := "VENDOR  HOUR                  CALLS\nfake-a  2026-11-24T10:00:00Z  4\nTOTAL                         4\n"; got != want {
		t.Errorf("with time:\n%q\nwant\n%q", got, want)
	}

	if got := show(`{"columns":[],"rows":[],"totals":{"keys":[],"values":[]},"filters":[],"source":"raw"}`); got != "no calls in this window\n" {
		t.Errorf("no rows: %q", got)
	}
}
