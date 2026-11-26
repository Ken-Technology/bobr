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

func TestPrintExemptions(t *testing.T) {
	until := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC) // T
	budget := core.Object{Project: "demo", Kind: core.KindBudget, Name: "promo-cap", Version: 2,
		Spec: json.RawMessage(`{"limit":1,"exempt":[{"models":["promo-1","promo-2"],"until":"2026-12-21T01:00:00+01:00"},` +
			`{"models":["promo-3"],"until":"2099-01-01T00:00:00Z"}]}`)}
	for _, c := range []struct {
		at   time.Time
		want string
	}{
		{until.Add(-time.Second), "exempt: promo-1, promo-2 until 2026-12-21T00:00:00Z (live)\nexempt: promo-3 until 2099-01-01T00:00:00Z (live)\n"},
		{until.Add(time.Second), "exempt: promo-1, promo-2 until 2026-12-21T00:00:00Z (expired)\nexempt: promo-3 until 2099-01-01T00:00:00Z (live)\n"},
	} {
		var out bytes.Buffer
		if err := printExemptions(&out, budget, c.at); err != nil {
			t.Fatal(err)
		}
		if out.String() != c.want {
			t.Errorf("at %s:\n got %q\nwant %q", c.at.Format(time.RFC3339), out.String(), c.want)
		}
	}

	// Nothing for a budget with no entry, or another kind.
	for _, o := range []core.Object{
		{Kind: core.KindBudget, Name: "plain", Spec: json.RawMessage(`{"limit":1}`)},
		{Kind: core.KindModel, Name: "small-1", Spec: json.RawMessage(`{"exempt":[{"models":["x"],"until":"2099-01-01T00:00:00Z"}]}`)},
	} {
		var out bytes.Buffer
		if err := printExemptions(&out, o, until); err != nil || out.Len() != 0 {
			t.Errorf("%s %s printed %q %v, want nothing", o.Kind, o.Name, out.String(), err)
		}
	}

	// bobr get prints the spec, then the entries, live or expired now.
	budget.Spec = json.RawMessage(`{"limit":1,"exempt":[{"models":["promo-1"],"until":"2020-01-01T00:00:00Z"},{"models":["promo-3"],"until":"2099-01-01T00:00:00Z"}]}`)
	body, _ := json.Marshal(budget)
	var out bytes.Buffer
	if err := printGot(&out, body); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.HasPrefix(got, "budget promo-cap, version 2") ||
		!strings.HasSuffix(got, "}\nexempt: promo-1 until 2020-01-01T00:00:00Z (expired)\nexempt: promo-3 until 2099-01-01T00:00:00Z (live)\n") {
		t.Errorf("printGot:\n%s", got)
	}
}
