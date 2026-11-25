// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"strings"
	"testing"
)

func TestCatalogDriftCommand(t *testing.T) {
	c, _, ok := Find([]string{"catalog", "drift"})
	if !ok || c.Write || c.Print == nil {
		t.Fatalf("catalog drift: found %v, write %v", ok, c.Write)
	}
	req, err := c.Prepare(Values{})
	if err != nil || req.Method != "GET" || req.Path != "/admin/v1/catalog/drift" || len(req.Query) != 0 || req.Body != nil {
		t.Fatalf("no flags: %+v %v", req, err)
	}
	req, err = c.Prepare(Values{"days": 30})
	if err != nil || req.Query.Encode() != "days=30" {
		t.Fatalf("--days 30: %+v %v", req, err)
	}

	printed := func(body string) []string {
		t.Helper()
		var b bytes.Buffer
		if err := printDrift(&b, []byte(body)); err != nil {
			t.Fatal(err)
		}
		var lines []string
		for _, l := range strings.Split(strings.TrimRight(b.String(), "\n"), "\n") {
			lines = append(lines, strings.Join(strings.Fields(l), " "))
		}
		return lines
	}
	got := printed(`{"days":7,"rows":[{"vendor":"fake-a","model":"swift-3","model_version":2,"calls":10,"reported_usd":0.001776,
		"list_usd":0.000888,"ratio":2,"drifting":true},{"vendor":"fake-b","model":"swift-3","model_version":2,"calls":12,
		"reported_usd":1.5,"list_usd":1.5,"ratio":1,"drifting":false}],"unpriced_calls":4}`)
	want := []string{
		"VENDOR MODEL VERSION CALLS REPORTED LIST RATIO DRIFT",
		"fake-a swift-3 2 10 $0.0018 $0.0009 2.00 yes",
		"fake-b swift-3 2 12 $1.50 $1.50 1.00 no",
		"4 calls had no price",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("table:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	note := "no vendor reported a cost in the last 7 days; drift needs a vendor that reports the cost of each call"
	if got := printed(`{"days":7,"rows":[],"unpriced_calls":0,"note":"` + note + `"}`); len(got) != 1 || got[0] != note {
		t.Errorf("empty answer: %q", got)
	}
	if got := printed(`{"days":7,"rows":[],"unpriced_calls":1,"note":"n"}`); strings.Join(got, "\n") != "n\n1 call had no price" {
		t.Errorf("only unpriced: %q", got)
	}
}
