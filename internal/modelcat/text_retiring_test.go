// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// retireExample is the example model.retiring data of the spec.
func retireExample() retiringData {
	calls, spend, delta := int64(5), 0.0004, 0.0012
	return retiringData{RetiringModel: RetiringModel{Model: "swift-2", Catalog: "acme/swift-2", RetiresAt: "2026-12-13", DaysLeft: 20,
		Source: "offer demo-a/swift-2",
		NamedBy: []RetiringRef{{Kind: "operation", Name: "support.pinned", Calls: &calls, SpendUSD: &spend},
			{Kind: "family", Name: "swift"}},
		Calls: 25, SpendUSD: 0.0021,
		Successor: &RetiringSuccessor{Identity: "acme/swift-3", Model: "swift-3", DeltaMonthlyUSD: &delta}},
		ThresholdDays: 30, CatalogFamily: "acme/swift"}
}

func retireRender(t *testing.T, typ string, data any) string {
	t.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return texts[typ](core.Notice{Type: typ, Subject: "model:x", Data: raw})
}

func TestRetiringText(t *testing.T) {
	want := `swift-2 retires in 20 days, on 2026-12-13 (acme/swift-2, offer demo-a/swift-2).
Named by: operation support.pinned (5 calls, $0.0004 in 30 days), family swift.
Last 30 days on swift-2: 25 calls, $0.0021.
Move to: swift-3 (acme/swift-3), expected monthly change +$0.0012.`
	if got := retireRender(t, "model.retiring", retireExample()); got != want {
		t.Fatalf("text:\n%s\nwant:\n%s", got, want)
	}

	line := func(d retiringData, i int) string {
		t.Helper()
		lines := strings.Split(retireRender(t, "model.retiring", d), "\n")
		if len(lines) != 4 {
			t.Fatalf("%d lines: %q", len(lines), lines)
		}
		return lines[i]
	}
	for days, want := range map[int]string{
		1:  "swift-2 retires in 1 day, on 2026-12-13 (acme/swift-2, offer demo-a/swift-2).",
		0:  "swift-2 retires today, on 2026-12-13 (acme/swift-2, offer demo-a/swift-2).",
		-3: "swift-2 retired 3 days ago, on 2026-12-13 (acme/swift-2, offer demo-a/swift-2).",
		-1: "swift-2 retired 1 day ago, on 2026-12-13 (acme/swift-2, offer demo-a/swift-2).",
	} {
		d := retireExample()
		d.DaysLeft = days
		if got := line(d, 0); got != want {
			t.Errorf("%d days: %q, want %q", days, got, want)
		}
	}

	d := retireExample()
	d.NamedBy = nil
	if got := line(d, 1); got != "Named by: nothing in this project's registry." {
		t.Errorf("no reference: %q", got)
	}

	d = retireExample()
	d.Successor = nil
	if got := line(d, 3); got != "No newer member of acme/swift that keeps this model's capabilities is served by its vendors yet." {
		t.Errorf("no successor: %q", got)
	}

	d = retireExample()
	d.Successor = &RetiringSuccessor{Identity: "acme/swift-3", Unknown: "no model of this project is acme/swift-3 yet"}
	if got := line(d, 3); got != "Newest served member: acme/swift-3; no model of this project is it yet "+
		"(bobr model import <name> acme/swift-3 --tier <vendor>)." {
		t.Errorf("successor without a model: %q", got)
	}

	d = retireExample()
	d.Successor = &RetiringSuccessor{Identity: "acme/swift-3", Model: "swift-3", Unknown: "monthly change unknown: no calls in 30 days"}
	if got := line(d, 3); got != "Move to: swift-3 (acme/swift-3), expected monthly change unknown: no calls in 30 days." {
		t.Errorf("unknown change: %q", got)
	}
	d.Successor.Unknown = "monthly change unknown"
	if got := line(d, 3); got != "Move to: swift-3 (acme/swift-3), expected monthly change unknown." {
		t.Errorf("unknown change with no reason: %q", got)
	}

	// The rule that picked the successor, when the data names one.
	d = retireExample()
	d.SuccessorRule = "named"
	if got := line(d, 3); got != "Move to: swift-3 (acme/swift-3), the successor the catalog names; expected monthly change +$0.0012." {
		t.Errorf("named rule: %q", got)
	}
	d.SuccessorRule = "newest"
	if got := line(d, 3); got != "Move to: swift-3 (acme/swift-3), the newest served member that keeps swift-2's capabilities; "+
		"expected monthly change +$0.0012." {
		t.Errorf("newest rule: %q", got)
	}
	d.Successor = &RetiringSuccessor{Identity: "acme/swift-3", Unknown: "no model of this project is acme/swift-3 yet"}
	d.SuccessorRule = "named"
	if got := line(d, 3); got != "The successor the catalog names: acme/swift-3; no model of this project is it yet "+
		"(bobr model import <name> acme/swift-3 --tier <vendor>)." {
		t.Errorf("named rule without a model: %q", got)
	}

	if got := texts["model.retiring"](core.Notice{Type: "model.retiring", Subject: "model:swift-2", Data: json.RawMessage(`[]`)}); got != "model.retiring: model:swift-2" {
		t.Errorf("bad data: %q", got)
	}
}

func TestGoneText(t *testing.T) {
	first := time.Date(2026, 11, 23, 14, 5, 0, 0, time.UTC)
	d := goneData{Vendor: "fake-a", VendorModel: "swift-2", Attempts: 5, Calls: 5, FirstAt: first, LastAt: first.Add(11 * time.Minute),
		Models: []goneModel{{Model: "swift-2", Catalog: "acme/swift-2", NamedBy: []RetiringRef{{Kind: "operation", Name: "support.pinned"}}}}}
	want := `fake-a no longer serves swift-2: 5 attempts in a row answered unavailable, across 5 calls from 2026-11-23 14:05 to 14:16 UTC.
Routed to it: swift-2 (acme/swift-2), named by operation support.pinned.
Calls go on to the next vendor of each route; a model with no other vendor fails until its route changes.`
	if got := retireRender(t, "model.gone", d); got != want {
		t.Fatalf("text:\n%s\nwant:\n%s", got, want)
	}

	d.LastAt = first.Add(20 * time.Hour)
	d.Models = append(d.Models, goneModel{Model: "swift-2-raw", NamedBy: []RetiringRef{}})
	lines := strings.Split(retireRender(t, "model.gone", d), "\n")
	if !strings.HasSuffix(lines[0], "from 2026-11-23 14:05 to 2026-11-24 10:05 UTC.") {
		t.Errorf("across two days: %q", lines[0])
	}
	if lines[1] != "Routed to it: swift-2 (acme/swift-2), named by operation support.pinned; swift-2-raw, named by nothing." {
		t.Errorf("two models: %q", lines[1])
	}
	d.Models = nil
	if lines := strings.Split(retireRender(t, "model.gone", d), "\n"); lines[1] != "Routed to it: no model of this project." {
		t.Errorf("no model: %q", lines[1])
	}
}
