// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"strings"
	"testing"
)

// retiringExample is an answer of GET /admin/v1/catalog/retiring with one model.
const retiringExample = `{"within_days": 90, "models": [{"model": "swift-2", "catalog": "acme/swift-2", "retires_at": "2026-12-13",
	"days_left": 20, "source": "offer demo-a/swift-2",
	"named_by": [{"kind": "operation", "name": "support.pinned", "calls": 5, "spend_usd": 0.0004}, {"kind": "family", "name": "swift"}],
	"calls": 25, "spend_usd": 0.0021,
	"successor": {"identity": "acme/swift-3", "model": "swift-3", "delta_monthly_usd": 0.0012}}]}`

func TestCatalogRetiringCommand(t *testing.T) {
	c, rest, ok := Find([]string{"catalog", "retiring"})
	if !ok || len(rest) != 0 {
		t.Fatalf("no command catalog retiring: %v %v", rest, ok)
	}
	req, err := c.Prepare(Values{})
	if err != nil || req.Method != "GET" || req.Path != "/admin/v1/catalog/retiring" || len(req.Query) != 0 || req.Body != nil {
		t.Errorf("no flag: %+v %v", req, err)
	}
	req, err = c.Prepare(Values{"within-days": 30})
	if err != nil || req.Path != "/admin/v1/catalog/retiring" || req.Query.Encode() != "within_days=30" {
		t.Errorf("--within-days 30: %+v %v", req, err)
	}
	if c.Write {
		t.Error("catalog retiring is a write command; it reads")
	}

	var out bytes.Buffer
	if err := printRetiring(&out, []byte(retiringExample)); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("output:\n%s\nwant a header and one row", out.String())
	}
	if got := strings.Fields(lines[0]); strings.Join(got, " ") != "MODEL CATALOG RETIRES DAYS CALLS SPEND NAMED BY SUCCESSOR" {
		t.Errorf("header %q", lines[0])
	}
	for _, want := range []string{"swift-2", "acme/swift-2", "2026-12-13", "20", "25", "$0.0021",
		"operation support.pinned, family swift", "swift-3 (+$0.0012/month)"} {
		if !strings.Contains(lines[1], want) {
			t.Errorf("row %q lacks %q", lines[1], want)
		}
	}

	out.Reset()
	unknown := strings.Replace(retiringExample, `"model": "swift-3", "delta_monthly_usd": 0.0012`, `"model": "", "delta_monthly_usd": null`, 1)
	if err := printRetiring(&out, []byte(unknown)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "acme/swift-3 (unknown)") {
		t.Errorf("successor without a model:\n%s", out.String())
	}

	out.Reset()
	none := strings.Replace(retiringExample, `"successor": {"identity": "acme/swift-3", "model": "swift-3", "delta_monthly_usd": 0.0012}`,
		`"successor": null`, 1)
	if err := printRetiring(&out, []byte(none)); err != nil {
		t.Fatal(err)
	}
	if fields := strings.Fields(strings.Split(out.String(), "\n")[1]); fields[len(fields)-1] != "-" {
		t.Errorf("no successor:\n%s", out.String())
	}

	out.Reset()
	if err := printRetiring(&out, []byte(`{"within_days": 90, "models": []}`)); err != nil {
		t.Fatal(err)
	}
	if out.String() != "no model retires within 90 days\n" {
		t.Errorf("empty answer: %q", out.String())
	}
}
