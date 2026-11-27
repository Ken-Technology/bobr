// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/pricing"
)

func deltaPtr(v float64) *float64 { return &v }

// exampleMove is the move of the family.moved example.
func exampleMove() core.MoveMessage {
	return core.MoveMessage{
		MoveID: 1, Family: "swift", From: "swift-2", To: "swift-3", Identity: "acme/swift-3", Released: "2026-11-20",
		Trigger:  "catalog",
		ServedBy: []core.VendorSince{{Vendor: "fake-a", Since: time.Date(2026, 11, 23, 14, 5, 0, 0, time.UTC)}},
		NotYet:   []string{"fake-b"},
		Prices:   []core.PriceLine{{Vendor: "fake-a", Old: core.Price{Input: 2, Output: 8}, New: core.Price{Input: 3, Output: 12}}},
		Predicted: core.Estimate{From: "swift-2", To: "swift-3", DeltaMonthlyUSD: deltaPtr(0.0192), DeltaPercent: deltaPtr(50.0),
			OldMonthlyUSD: 0.0384, NewMonthlyUSD: 0.0576, Calls: 20, Days: 1, Operations: 1,
			Basis: "20 calls over 1 day on 1 operation"},
		Moved:  []string{"support.reply"},
		Pinned: map[string]string{"support.pinned": "swift-2"},
	}
}

const exampleText = `swift moved from swift-2 to swift-3 (acme/swift-3, released 2026-11-20).
Served by fake-a since 2026-11-23 14:05 UTC. fake-b does not serve it yet; it joins the route when it does.
Price per million tokens on fake-a: input $2 -> $3, output $8 -> $12.
Expected monthly change: +$0.0192 (+50%), from 20 calls over 1 day on 1 operation, assuming the same tokens per call.
Moved: support.reply. Pinned, not moved: support.pinned (swift-2).
Eval: support.reply has no test set.
Undo: bobr family revert swift --reason "<why>"`

// movedText renders m as the text of a family.moved notice.
func movedText(t *testing.T, m core.MoveMessage) string {
	t.Helper()
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return texts["family.moved"](core.Notice{Type: "family.moved", Subject: "family:" + m.Family, Data: data})
}

func TestMovedTextExample(t *testing.T) {
	if got := movedText(t, exampleMove()); got != exampleText {
		t.Fatalf("text:\n%s\nwant:\n%s", got, exampleText)
	}

	// Notify renders it too.
	s, st := newTestService(t)
	data, _ := json.Marshal(exampleMove())
	if _, err := s.Notify(t.Context(), core.Notice{Project: "demo", Type: "family.moved", Subject: "family:swift", Data: data}); err != nil {
		t.Fatal(err)
	}
	if got := st.notices[0].Text; got != exampleText {
		t.Errorf("Notify text:\n%s\nwant:\n%s", got, exampleText)
	}
}

// line returns line i (from 0) of text.
func movedLine(text string, i int) string {
	lines := strings.Split(text, "\n")
	if i >= len(lines) {
		return ""
	}
	return lines[i]
}

func TestMovedTextVariants(t *testing.T) {
	m := exampleMove()
	m.Prices = append(m.Prices, core.PriceLine{Vendor: "fake-c", Old: core.Price{Input: 2.4, Output: 0.15}, New: core.Price{Input: 2.4, Output: 0.15}, Unknown: true},
		core.PriceLine{Vendor: "fake-d", Old: core.Price{Input: 1, Output: 2, CacheRead: 0.1, Reasoning: 3},
			New: core.Price{Input: 1, Output: 2, CacheRead: 0.2, CacheWrite: 1.25, CacheWriteLong: 2}},
		core.PriceLine{Vendor: "fake-e", Old: core.Price{Input: 1, Output: 4}, New: core.Price{Input: 1, Output: 4, Source: "carried"}},
		core.PriceLine{Vendor: "fake-f", Old: core.Price{Input: 3, Output: 15, CacheWrite: 3.75}, New: core.Price{Input: 3, Output: 15, CacheWriteLong: 6}})
	got := movedText(t, m)
	if want := "Price per million tokens on fake-c: new price unknown, carried from swift-2 (input $2.4, output $0.15)."; movedLine(got, 3) != want {
		t.Errorf("unknown price line %q, want %q", movedLine(got, 3), want)
	}
	// A class at 0 shows the rate it bills at: cache classes at input, a long cache write at the cache write rate,
	// reasoning at output.
	if want := "Price per million tokens on fake-d: input $1 -> $1, output $2 -> $2, cache read $0.1 -> $0.2, cache write $1 -> $1.25, long cache write $1 -> $2, reasoning $3 -> $2."; movedLine(got, 4) != want {
		t.Errorf("price line with cache classes %q, want %q", movedLine(got, 4), want)
	}
	// A new price carried from the old model is not known either.
	if want := "Price per million tokens on fake-e: new price unknown, carried from swift-2 (input $1, output $4)."; movedLine(got, 5) != want {
		t.Errorf("carried price line %q, want %q", movedLine(got, 5), want)
	}
	if want := "Price per million tokens on fake-f: input $3 -> $3, output $15 -> $15, cache write $3.75 -> $3, long cache write $3.75 -> $6."; movedLine(got, 6) != want {
		t.Errorf("price line with a long cache write %q, want %q", movedLine(got, 6), want)
	}

	m = exampleMove()
	m.NotYet = []string{"fake-b", "fake-c", "fake-d"}
	m.ServedBy = append(m.ServedBy, core.VendorSince{Vendor: "fake-e", Since: time.Date(2026, 11, 24, 8, 0, 0, 0, time.FixedZone("x", 3600))})
	if want := "Served by fake-a since 2026-11-23 14:05 UTC, fake-e since 2026-11-24 07:00 UTC. fake-b, fake-c and fake-d do not serve it yet; each joins the route when it does."; movedLine(movedText(t, m), 1) != want {
		t.Errorf("served line %q, want %q", movedLine(movedText(t, m), 1), want)
	}
	m.NotYet = []string{"fake-b", "fake-c"}
	if want := "fake-b and fake-c do not serve it yet; each joins the route when it does."; !strings.HasSuffix(movedLine(movedText(t, m), 1), want) {
		t.Errorf("served line %q, want it to end %q", movedLine(movedText(t, m), 1), want)
	}
	m.NotYet = nil
	if want := "Served by fake-a since 2026-11-23 14:05 UTC, fake-e since 2026-11-24 07:00 UTC."; movedLine(movedText(t, m), 1) != want {
		t.Errorf("served line %q, want %q", movedLine(movedText(t, m), 1), want)
	}
	// A move to a model no route vendor serves yet.
	m.ServedBy, m.NotYet = nil, []string{"fake-b"}
	if want := "No route vendor serves it yet. fake-b does not serve it yet; it joins the route when it does."; movedLine(movedText(t, m), 1) != want {
		t.Errorf("served line %q, want %q", movedLine(movedText(t, m), 1), want)
	}
	m.NotYet = nil
	if want := "No route vendor serves it yet."; movedLine(movedText(t, m), 1) != want {
		t.Errorf("served line %q, want %q", movedLine(movedText(t, m), 1), want)
	}

	m = exampleMove()
	m.Predicted = core.Estimate{From: "swift-2", To: "swift-3", Unknown: "monthly change unknown: no calls in 30 days"}
	if want := "Monthly change unknown: no calls in 30 days."; movedLine(movedText(t, m), 3) != want {
		t.Errorf("unknown estimate %q, want %q", movedLine(movedText(t, m), 3), want)
	}
	m.Predicted = exampleMove().Predicted
	m.Predicted.Notes = []string{"fake-b does not serve swift-3; its calls are priced at fake-a's price"}
	if want := "Note: fake-b does not serve swift-3; its calls are priced at fake-a's price."; movedLine(movedText(t, m), 4) != want {
		t.Errorf("note line %q, want %q", movedLine(movedText(t, m), 4), want)
	}

	m = exampleMove()
	m.Moved = []string{"support.reply", "support.triage"}
	m.Pinned = map[string]string{"support.z": "swift-1", "support.a": "swift-2"}
	m.Evals = []string{"running on support.reply (3 cases, cap $5.00)", "support.triage has no test set."}
	got = movedText(t, m)
	want := "Moved: support.reply, support.triage. Pinned, not moved: support.a (swift-2), support.z (swift-1).\n" +
		"Eval: running on support.reply (3 cases, cap $5.00).\nEval: support.triage has no test set.\nUndo:"
	if !strings.Contains(got, want) {
		t.Errorf("text:\n%s\nwant it to hold:\n%s", got, want)
	}

	// The eval hook's lines carry no period; the text ends each one with one, as with no hook.
	m = exampleMove()
	m.Evals = []string{"support.reply has no test set"}
	if got := movedText(t, m); got != exampleText {
		t.Errorf("text with the hook's line:\n%s\nwant:\n%s", got, exampleText)
	}

	m = exampleMove()
	m.Moved, m.Pinned = nil, nil
	got = movedText(t, m)
	if !strings.Contains(got, "\nMoved: none.\nUndo:") {
		t.Errorf("nothing moved:\n%s", got)
	}

	m = exampleMove()
	m.Released = ""
	if want := "swift moved from swift-2 to swift-3 (acme/swift-3)."; movedLine(movedText(t, m), 0) != want {
		t.Errorf("no release date %q, want %q", movedLine(movedText(t, m), 0), want)
	}

	for _, data := range []string{`not json`, `[1, 2]`, `{}`, ``} {
		n := core.Notice{Type: "family.moved", Subject: "family:swift", Data: json.RawMessage(data)}
		if got := texts["family.moved"](n); got != "family.moved: family:swift" {
			t.Errorf("data %q: text %q, want the plain text", data, got)
		}
	}
}

// TestBilledRatesMatchPricer checks that the rates a price line shows are the rates pricing.Pricer bills: a million
// tokens of one class cost its rate.
func TestBilledRatesMatchPricer(t *testing.T) {
	for _, p := range []core.Price{
		{Input: 3, Output: 15},
		{Input: 3, Output: 15, CacheWrite: 3.75},
		{Input: 1, Output: 2, CacheRead: 0.1, CacheWrite: 1.25, CacheWriteLong: 2, Reasoning: 3},
	} {
		rates := billedRates(p)
		for _, c := range []struct {
			name  string
			usage core.Usage
			rate  float64
		}{
			{"cache read", core.Usage{CacheReadTokens: 1e6}, rates.CacheRead},
			{"cache write", core.Usage{CacheWriteTokens: 1e6}, rates.CacheWrite},
			{"long cache write", core.Usage{CacheWriteLongTokens: 1e6}, rates.CacheWriteLong},
			{"reasoning", core.Usage{ReasoningTokens: 1e6}, rates.Reasoning},
		} {
			if usd, _ := (pricing.Pricer{}).Cost(core.ModelSpec{Price: p}, core.RouteVendor{}, c.usage); math.Abs(usd-c.rate) > 1e-9 {
				t.Errorf("price %+v: %s shows %v, pricer bills %v", p, c.name, c.rate, usd)
			}
		}
	}
}

func TestAmountFormats(t *testing.T) {
	for _, c := range []struct {
		name, got, want string
	}{
		{"formatUSD(0.0192)", formatUSD(0.0192), "$0.0192"},
		{"formatUSD(1)", formatUSD(1), "$1.00"},
		{"formatUSD(12.5)", formatUSD(12.5), "$12.50"},
		{"formatUSD(-3.1)", formatUSD(-3.1), "-$3.10"},
		{"formatUSD(0)", formatUSD(0), "$0.0000"},
		{"formatUSD(0.99999)", formatUSD(0.99999), "$1.00"},
		{"formatUSD(-0.00001)", formatUSD(-0.00001), "$0.0000"},
		{"formatDelta(0)", formatDelta(0), "+$0.0000"},
		{"formatDelta(0.0192)", formatDelta(0.0192), "+$0.0192"},
		{"formatDelta(-0.0192)", formatDelta(-0.0192), "-$0.0192"},
		{"formatDelta(-0.00001)", formatDelta(-0.00001), "+$0.0000"},
		{"formatDelta(1234.5)", formatDelta(1234.5), "+$1234.50"},
		{"formatPrice(2)", formatPrice(2), "$2"},
		{"formatPrice(2.4)", formatPrice(2.4), "$2.4"},
		{"formatPrice(0.15)", formatPrice(0.15), "$0.15"},
		{"formatPercent(50)", formatPercent(50), "+50%"},
		{"formatPercent(-2.5)", formatPercent(-2.5), "-2.5%"},
		{"formatPercent(33.333)", formatPercent(33.333), "+33.3%"},
		{"formatPercent(-0.01)", formatPercent(-0.01), "+0%"},
		{"formatPercent(50.00000000001)", formatPercent(50.00000000001), "+50%"},
	} {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}

	e := exampleMove().Predicted
	if got, want := changeSentence(e), "Expected monthly change: +$0.0192 (+50%), from 20 calls over 1 day on 1 operation, assuming the same tokens per call."; got != want {
		t.Errorf("changeSentence = %q, want %q", got, want)
	}
	e.DeltaPercent = nil
	if got, want := changeSentence(e), "Expected monthly change: +$0.0192, from 20 calls over 1 day on 1 operation, assuming the same tokens per call."; got != want {
		t.Errorf("changeSentence without a percent = %q, want %q", got, want)
	}
	if got, want := changeSentence(core.Estimate{Unknown: "monthly change unknown: no calls in 30 days"}), "Monthly change unknown: no calls in 30 days."; got != want {
		t.Errorf("changeSentence of an unknown = %q, want %q", got, want)
	}
}
