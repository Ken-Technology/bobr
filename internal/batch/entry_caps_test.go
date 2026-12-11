// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"context"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// A vendor batch line takes its entry's max_tokens and reasoning as a live call at that entry does: the max tokens
// capped at the entry's, or the entry's when nothing set any, and the entry's level mapped with its capabilities.
func TestPrepareRowEntryCaps(t *testing.T) {
	tk := prepTick(t)
	job := &core.BatchJob{ID: core.NewID(), Project: "p1", Operation: "support.reply"}
	tg := prepTarget()
	tg.Route.MaxTokens, tg.Route.Reasoning = 128, core.ThinkingHigh
	for _, c := range []struct {
		name       string
		registry   int // the operation's max tokens
		caller     int // the row's
		want       int
		wantAsked  core.ThinkingLevel
		entryLevel core.ThinkingLevel
	}{
		{"registry over the cap", 256, 9999, 128, core.ThinkingHigh, core.ThinkingHigh},
		{"caller over the cap", 0, 9999, 128, core.ThinkingHigh, core.ThinkingHigh},
		{"caller under the cap", 0, 100, 100, core.ThinkingHigh, core.ThinkingHigh},
		{"nothing set", 0, 0, 128, core.ThinkingHigh, core.ThinkingHigh},
		{"no entry level", 0, 0, 128, core.ThinkingLow, core.ThinkingUnset},
	} {
		res := prepResolved()
		res.Settings.MaxTokens = c.registry
		tg.Route.Reasoning = c.entryLevel
		req := callerRequest("text of row 5")
		req.MaxTokens = c.caller
		p, fail, refused := prepareRow(context.Background(), tk, job, res, tg, sealedRow(t, tk, job.ID, 5, 0, req))
		if fail != nil || refused {
			t.Fatalf("%s: prepare failed: %+v %v", c.name, fail, refused)
		}
		got := p.Item.Request
		// The registry's low maps to medium with the entry's capabilities (medium, high); the entry's high is high.
		wantSent := core.ThinkingHigh
		if c.wantAsked == core.ThinkingLow {
			wantSent = core.ThinkingMedium
		}
		if got.MaxTokens != c.want || p.ThinkingAsked != c.wantAsked || p.ThinkingSent != wantSent || got.Thinking != wantSent {
			t.Fatalf("%s: max tokens %d (want %d), thinking asked %q sent %q (want %q, %q)", c.name, got.MaxTokens, c.want,
				p.ThinkingAsked, p.ThinkingSent, c.wantAsked, wantSent)
		}
		live := callerRequest("text of row 5")
		live.MaxTokens = c.caller
		if sent := callSends(t, res, tg, live); !reflect.DeepEqual(sent, got) {
			t.Fatalf("%s: the vendor batch item differs from what Call sends:\n item %+v\n call %+v", c.name, got, sent)
		}
	}
}

// A vendor batch line at an entry capped below the thinking budget of its level sends the highest level whose
// budget fits, as a live call there does, and records the level it ran with and the one it sent.
func TestPrepareRowEntryCapBelowThinkingBudget(t *testing.T) {
	tk := prepTick(t)
	job := &core.BatchJob{ID: core.NewID(), Project: "p1", Operation: "support.reply"}
	tg := prepTarget()
	tg.Route.MaxTokens = 3000
	tg.Route.Capabilities = &core.Capabilities{ThinkingLevels: []core.ThinkingLevel{core.ThinkingLow, core.ThinkingMedium, core.ThinkingHigh},
		ThinkingBudgets: map[core.ThinkingLevel]int{core.ThinkingLow: 1024, core.ThinkingMedium: 2048, core.ThinkingHigh: 4096}}
	res := prepResolved()
	res.Settings.MaxTokens, res.Settings.Thinking = 0, core.ThinkingHigh
	req := callerRequest("text of row 5")
	p, fail, refused := prepareRow(context.Background(), tk, job, res, tg, sealedRow(t, tk, job.ID, 5, 0, req))
	if fail != nil || refused {
		t.Fatalf("prepare failed: %+v %v", fail, refused)
	}
	got := p.Item.Request
	if got.MaxTokens != 3000 || got.Thinking != core.ThinkingMedium || p.ThinkingAsked != core.ThinkingHigh || p.ThinkingSent != core.ThinkingMedium {
		t.Fatalf("max tokens %d, thinking %q, asked %q, sent %q; want 3000, medium, high, medium", got.MaxTokens, got.Thinking,
			p.ThinkingAsked, p.ThinkingSent)
	}
	if sent := callSends(t, res, tg, callerRequest("text of row 5")); !reflect.DeepEqual(sent, got) {
		t.Fatalf("the vendor batch item differs from what Call sends:\n item %+v\n call %+v", got, sent)
	}
}

// A plan target carries its route entry's max_tokens bound, lowered to the max output of the capabilities that
// apply there, so the plan never prices a row's output above what the entry lets it ask.
func TestTargetEntryMaxTokens(t *testing.T) {
	b := targetBuilder{t: prepTick(t), job: &core.BatchJob{Project: "p1"}, snap: &core.Snapshot{}, conf: 0.95}
	res := prepResolved()
	res.Model.Capabilities.MaxOutputTokens = 4096
	for _, c := range []struct{ entry, want int }{{2000, 2000}, {32000, 4096}, {0, 0}} {
		rv := core.RouteVendor{Vendor: "fake-a", VendorModel: "small-1", MaxTokens: c.entry}
		if pt := b.target(context.Background(), res, offer{lane: core.LaneSync, rv: rv}); pt.MaxTokens != c.want {
			t.Errorf("entry max_tokens %d: target max tokens %d, want %d", c.entry, pt.MaxTokens, c.want)
		}
	}
}
