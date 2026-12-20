// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// excludedRows are rows of unit z9 in concise that a report never reads: untrusted, run-tagged and of a named
// variant. Each has model m-x, latency 999 ms and a streamed ttft.
func excludedRows() []core.CallRow {
	var out []core.CallRow
	for _, change := range []func(r *core.CallRow){
		func(r *core.CallRow) { r.Trusted = false },
		func(r *core.CallRow) { r.Run = "r1" },
		func(r *core.CallRow) { r.VariantForced = true },
	} {
		r := sumsRow(core.NewID(), 1, "concise", "z9", 30, 0.5)
		r.Model, r.LatencyMS, r.Stream, r.TTFTMS = "m-x", 999, true, 99
		change(&r)
		out = append(out, r)
	}
	return out
}

// TestArmModels: a call counts once, under the model of its last attempt; each arm has its own map; rows a
// report never reads count nowhere.
func TestArmModels(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	call := core.NewID()
	first := sumsRow(call, 1, "default", "a1", 1, 0.001)
	first.Model, first.Status = "m-a", "error"
	second := sumsRow(call, 2, "default", "a1", 1.5, 0.002)
	second.Model = "m-b"
	single := sumsRow(core.NewID(), 1, "default", "a2", 2, 0.003)
	single.Model = "m-a"
	c1 := sumsRow(core.NewID(), 1, "concise", "b1", 3, 0.0005)
	c2 := sumsRow(core.NewID(), 1, "concise", "b2", 4, 0.0005)
	c1.Model, c2.Model = "m-c", "m-c"
	insertRows(t, st, append([]core.CallRow{first, second, single, c1, c2}, excludedRows()...)...)

	got, err := st.ArmModels(ctx, "demo", sumsQuery(core.UnitUnit))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]int64{"default": {"m-a": 1, "m-b": 1}, "concise": {"m-c": 2}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("models = %v, want %v: the two-attempt call under m-b only", got, want)
	}

	// An unknown unit answers invalid before any query.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := st.ArmModels(cancelled, "demo", sumsQuery("household")); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("an unknown unit: %v, want invalid", err)
	}
}

// TestArmSent: a call counts once, under the model, thinking level and prompt version of its last attempt; an
// arm's groups come most calls first; ArmModels answers their sums by model; rows a report never reads count
// nowhere.
func TestArmSent(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	sent := func(r core.CallRow, model string, thinking core.ThinkingLevel, prompt string, version int64) core.CallRow {
		r.Model, r.ThinkingSent, r.PromptName, r.PromptVersion = model, thinking, prompt, version
		return r
	}
	call := core.NewID()
	first := sent(sumsRow(call, 1, "default", "a1", 1, 0.001), "m-a", "", "support-reply", 3)
	first.Status = "error"
	second := sent(sumsRow(call, 2, "default", "a1", 1.5, 0.002), "m-b", core.ThinkingLow, "support-reply", 4)
	same := sent(sumsRow(core.NewID(), 1, "default", "a2", 2, 0.003), "m-b", core.ThinkingLow, "support-reply", 4)
	plain := sent(sumsRow(core.NewID(), 1, "default", "a3", 2.5, 0.003), "m-a", "", "", 0)
	c1 := sent(sumsRow(core.NewID(), 1, "concise", "b1", 3, 0.0005), "m-c", core.ThinkingHigh, "support-reply", 5)
	c2 := sent(sumsRow(core.NewID(), 1, "concise", "b2", 4, 0.0005), "m-c", core.ThinkingHigh, "support-reply", 5)
	insertRows(t, st, append([]core.CallRow{first, second, same, plain, c1, c2}, excludedRows()...)...)

	got, err := st.ArmSent(ctx, "demo", sumsQuery(core.UnitUnit))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]core.ArmSent{
		"default": {{Model: "m-b", Thinking: core.ThinkingLow, Prompt: "support-reply", PromptVersion: version(4), Calls: 2}, {Model: "m-a", Calls: 1}},
		"concise": {{Model: "m-c", Thinking: core.ThinkingHigh, Prompt: "support-reply", PromptVersion: version(5), Calls: 2}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("sent = %+v, want %+v: the two-attempt call under its last attempt only", got, want)
	}
	models, err := st.ArmModels(ctx, "demo", sumsQuery(core.UnitUnit))
	if err != nil {
		t.Fatal(err)
	}
	if wantModels := map[string]map[string]int64{"default": {"m-a": 1, "m-b": 2}, "concise": {"m-c": 2}}; !reflect.DeepEqual(models, wantModels) {
		t.Errorf("models = %v, want %v: the sums of sent by model", models, wantModels)
	}

	// An unknown unit answers invalid before any query.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := st.ArmSent(cancelled, "demo", sumsQuery("household")); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("an unknown unit: %v, want invalid", err)
	}
}

// version is a prompt version as ArmSent answers it.
func version(v int64) *int64 { return &v }

// TestArmSentOrder: groups with as many calls come by model, then thinking level, prompt and version; a draft
// (version 0) is a group of its own beside a released version of the same prompt, and keeps its 0, while a group
// with no prompt has no version at all; a call's group is its last attempt's even when an earlier attempt sent
// another prompt version.
func TestArmSentOrder(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	sent := func(r core.CallRow, model string, thinking core.ThinkingLevel, prompt string, version int64) core.CallRow {
		r.Model, r.ThinkingSent, r.PromptName, r.PromptVersion = model, thinking, prompt, version
		return r
	}
	retried := core.NewID()
	first := sent(sumsRow(retried, 1, "default", "a5", 5, 0.001), "m-b", core.ThinkingHigh, "support-reply", 2)
	first.Status = "error"
	rows := []core.CallRow{
		sent(sumsRow(core.NewID(), 1, "default", "a1", 1, 0.001), "m-b", "", "support-reply", 0),
		sent(sumsRow(core.NewID(), 1, "default", "a2", 2, 0.001), "m-b", "", "support-reply", 1),
		sent(sumsRow(core.NewID(), 1, "default", "a3", 3, 0.001), "m-a", core.ThinkingLow, "", 0),
		sent(sumsRow(core.NewID(), 1, "default", "a4", 4, 0.001), "m-b", core.ThinkingLow, "", 0),
		first,
		sent(sumsRow(retried, 2, "default", "a5", 5.5, 0.001), "m-a", core.ThinkingLow, "", 0),
	}
	insertRows(t, st, rows...)

	got, err := st.ArmSent(ctx, "demo", sumsQuery(core.UnitUnit))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]core.ArmSent{"default": {
		{Model: "m-a", Thinking: core.ThinkingLow, Calls: 2},
		{Model: "m-b", Prompt: "support-reply", PromptVersion: version(0), Calls: 1},
		{Model: "m-b", Prompt: "support-reply", PromptVersion: version(1), Calls: 1},
		{Model: "m-b", Thinking: core.ThinkingLow, Calls: 1},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("sent = %+v,\nwant %+v", got, want)
	}
}

// TestLatencySample: per unit, the call latencies (first start to last end) and the ttft of streamed ok calls
// only; with a cap, the units of smallest SHA-256, the same ones every time, sorted by name.
func TestLatencySample(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	// a1: a call of 300 ms at 1 s, and a streamed call of 400 ms with ttft 120 at 4 s.
	a1 := sumsRow(core.NewID(), 1, "default", "a1", 1, 0.001)
	a1s := sumsRow(core.NewID(), 1, "default", "a1", 4, 0.001)
	a1s.Stream, a1s.TTFTMS, a1s.LatencyMS = true, 120, 400
	// a2: a streamed call whose first attempt failed (2.0 s, 200 ms) and whose second answered (2.5 s, 300 ms,
	// ttft 90): 800 ms; then a streamed call that failed at 3 s, 200 ms, whose ttft does not count.
	call := core.NewID()
	a2e := sumsRow(call, 1, "default", "a2", 2, 0.001)
	a2e.Status, a2e.LatencyMS, a2e.Stream, a2e.TTFTMS = "error", 200, true, 30
	a2ok := sumsRow(call, 2, "default", "a2", 2.5, 0.002)
	a2ok.Stream, a2ok.TTFTMS = true, 90
	a2f := sumsRow(core.NewID(), 1, "default", "a2", 3, 0.001)
	a2f.Status, a2f.LatencyMS, a2f.Stream, a2f.TTFTMS = "error", 200, true, 50
	var concise []core.CallRow
	for i, u := range []string{"b1", "b2", "b3"} {
		r := sumsRow(core.NewID(), 1, "concise", u, 5+float64(i), 0.0005)
		r.LatencyMS = int64(100 + 10*i)
		concise = append(concise, r)
	}
	insertRows(t, st, append(append([]core.CallRow{a1, a1s, a2e, a2ok, a2f}, concise...), excludedRows()...)...)

	got, err := st.LatencySample(ctx, "demo", sumsQuery(core.UnitUnit), 100)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]core.UnitSample{
		"default": {
			{Unit: "a1", LatencyMS: []float64{300, 400}, TTFTMS: []float64{120}},
			{Unit: "a2", LatencyMS: []float64{800, 200}, TTFTMS: []float64{90}},
		},
		"concise": {
			{Unit: "b1", LatencyMS: []float64{100}, TTFTMS: []float64{}},
			{Unit: "b2", LatencyMS: []float64{110}, TTFTMS: []float64{}},
			{Unit: "b3", LatencyMS: []float64{120}, TTFTMS: []float64{}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("sample =\n%+v\nwant\n%+v", got, want)
	}

	// At most 2 units per arm: in concise, the two of smallest SHA-256, sorted by name, the same on every read.
	units := []string{"b1", "b2", "b3"}
	bySHA256(units)
	kept := units[:2]
	slices.Sort(kept)
	for range 2 {
		got, err := st.LatencySample(ctx, "demo", sumsQuery(core.UnitUnit), 2)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, u := range got["concise"] {
			names = append(names, u.Unit)
		}
		if !slices.Equal(names, kept) || len(got["default"]) != 2 {
			t.Errorf("with a cap of 2: concise %v, want %v; default %d units, want 2", names, kept, len(got["default"]))
		}
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := st.LatencySample(cancelled, "demo", sumsQuery(core.UnitUnit), 0); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("a cap of 0: %v, want invalid", err)
	}
	if _, err := st.LatencySample(cancelled, "demo", sumsQuery("household"), 10); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("an unknown unit: %v, want invalid", err)
	}
}

// bySHA256 sorts xs by the SHA-256 of each.
func bySHA256(xs []string) {
	slices.SortFunc(xs, func(a, b string) int {
		ha, hb := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
		return bytes.Compare(ha[:], hb[:])
	})
}

// TestLatencySampleCallBudget: an arm stops adding units once the calls of the units before them reach the call
// budget, and a unit keeps at most the budget's calls, the ones of smallest SHA-256 of the call id. Both are the
// same on every read.
func TestLatencySampleCallBudget(t *testing.T) {
	store.SetLatencySampleCalls(t, 5)
	ctx := context.Background()
	st := testdb.Store(t)
	var rows []core.CallRow

	// default: four units of three calls each. The first two in SHA-256 order are kept, with 0 and 3 calls
	// before them; the third has 6 before it, past the budget of 5.
	units := []string{"a1", "a2", "a3", "a4"}
	lat := map[string][]float64{}
	for i, u := range units {
		for j := range 3 {
			r := sumsRow(core.NewID(), 1, "default", u, float64(10*i+j), 0.001)
			r.LatencyMS = int64(100*(i+1) + j)
			rows = append(rows, r)
			lat[u] = append(lat[u], float64(r.LatencyMS))
		}
	}
	bySHA256(units)
	var def []core.UnitSample
	for _, u := range slices.Sorted(slices.Values(units[:2])) {
		def = append(def, core.UnitSample{Unit: u, LatencyMS: lat[u], TTFTMS: []float64{}})
	}

	// concise: one unit of eight calls, kept with the five calls of smallest SHA-256 of the call id, oldest first.
	var ids []string
	latOf := map[string]float64{}
	for j := range 8 {
		r := sumsRow(core.NewID(), 1, "concise", "b1", float64(50+j), 0.0005)
		r.LatencyMS = int64(500 + j) // grows with the start
		rows = append(rows, r)
		ids = append(ids, r.CallID)
		latOf[r.CallID] = float64(r.LatencyMS)
	}
	bySHA256(ids)
	var b1 []float64
	for _, id := range ids[:5] {
		b1 = append(b1, latOf[id])
	}
	slices.Sort(b1)
	insertRows(t, st, rows...)

	want := map[string][]core.UnitSample{"default": def, "concise": {{Unit: "b1", LatencyMS: b1, TTFTMS: []float64{}}}}
	for range 2 {
		got, err := st.LatencySample(ctx, "demo", sumsQuery(core.UnitUnit), 100)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("with a call budget of 5:\n%+v\nwant\n%+v", got, want)
		}
	}
}
