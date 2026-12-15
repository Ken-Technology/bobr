// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestExplainSentence(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct {
		spec  string
		start time.Time
		want  string
	}{
		{`{"match":{"vendor":["fake-a"]},"limit":5}`, at("2026-11-01T00:00:00Z"),
			"dollars of trusted attempts sent to vendor fake-a, month of November 2026, UTC"},
		{`{"metric":"tokens","match":{"model":["m"],"group":["g"],"operation":["o"],"tenant":["t1","t2"],"payer":["tenant"]},
			"split_by":["vendor","tenant"],"window":"day","timezone":"Europe/Berlin","limit":5}`, at("2026-11-23T23:00:00Z"),
			"tokens of trusted attempts on model m in group g of operation o for tenant t1 or t2 paid by a tenant's own key, " +
				"split by tenant and vendor, day of 24 November 2026, Europe/Berlin"},
		{`{"metric":"calls","match":{"payer":["operator","tenant"]},"exclude":{"vendor":["x"]},"window":"week","limit":5}`, at("2026-11-23T00:00:00Z"),
			"calls sent to a vendor of trusted attempts paid by the operator's key or a tenant's own key except vendor x, week from Monday 23 November 2026, UTC"},
		{`{"exclude":{"vendor":["x"],"tenant":["t"]},"window":"total","starts_at":"2026-11-01T00:00:00Z","limit":5}`, at("2026-11-01T00:00:00Z"),
			"dollars of trusted attempts except attempts with vendor x and tenant t, since 1 November 2026, UTC"},
		{`{"match":{"caller":["ci-bot","nightly-job"]},"exclude":{"caller":["ops@acme.example"]},"limit":5}`, at("2026-11-01T00:00:00Z"),
			"dollars of trusted attempts made by ci-bot or nightly-job except caller ops@acme.example, month of November 2026, UTC"},
		{`{"exclude":{"caller":["ci-bot"]},"limit":5}`, at("2026-11-01T00:00:00Z"),
			"dollars of trusted attempts except caller ci-bot, month of November 2026, UTC"},
		{`{"window":"total","starts_at":"2026-11-01T14:30:00Z","limit":5}`, at("2026-11-01T14:30:00Z"),
			"dollars of trusted attempts, since 1 November 2026 14:30:00, UTC"},
	} {
		var spec core.BudgetSpec
		if err := json.Unmarshal([]byte(c.spec), &spec); err != nil {
			t.Fatal(err)
		}
		if got := explainSentence(spec, c.start); got != c.want {
			t.Errorf("sentence of %s:\n got %q\nwant %q", c.spec, got, c.want)
		}
	}
}
