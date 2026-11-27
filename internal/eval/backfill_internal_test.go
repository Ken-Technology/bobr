// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestBackfillShareStable(t *testing.T) {
	id := core.NewID()
	first := callShare(id)
	if first < 0 || first >= 1 {
		t.Fatalf("callShare(%s) = %v, want it in [0, 1)", id, first)
	}
	for range 3 {
		if got := callShare(id); got != first {
			t.Fatalf("callShare(%s) = %v, then %v", id, first, got)
		}
	}
	// Fixed ids, so the count is the same on every run.
	kept, all := 0, 0
	for i := range 1000 {
		id := fmt.Sprintf("call-%04d", i)
		if keepShare(id, 0.25) {
			kept++
		}
		if keepShare(id, 1) {
			all++
		}
	}
	if kept < 200 || kept > 300 {
		t.Errorf("share 0.25 kept %d of 1000 calls, want 200 to 300", kept)
	}
	if all != 1000 {
		t.Errorf("share 1 kept %d of 1000 calls, want all", all)
	}
}

// variantCalls is n call ids of variant v.
func variantCalls(v string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%s-call-%04d", v, i)
	}
	return out
}

// keptOf answers the ids of calls that kept holds.
func keptOf(calls []string, kept map[string]bool) []string {
	var out []string
	for _, id := range calls {
		if kept[id] {
			out = append(out, id)
		}
	}
	return out
}

func TestOnlineKeepPerVariant(t *testing.T) {
	a, b := variantCalls("a", 100), variantCalls("b", 10)
	kept := keepPerVariant(map[string][]string{"a": a, "b": b}, 0.02)
	if got := len(keptOf(a, kept)); got != 20 {
		t.Errorf("variant a with 100 calls at share 0.02 kept %d, want the floor of 20", got)
	}
	if got := len(keptOf(b, kept)); got != 10 {
		t.Errorf("variant b with 10 calls kept %d, want all 10", got)
	}
	if len(kept) != 30 {
		t.Errorf("kept %d calls in all, want 30", len(kept))
	}

	big := variantCalls("a", 2000)
	if got := len(keepPerVariant(map[string][]string{"a": big}, 0.02)); got != 40 {
		t.Errorf("variant a with 2000 calls at share 0.02 kept %d, want 40", got)
	}
	if got := len(keepPerVariant(map[string][]string{"a": a, "b": b}, 1)); got != 110 {
		t.Errorf("share 1 kept %d of 110 calls, want all", got)
	}

	// The kept calls of a variant are those with the smallest share.
	byShare := slices.Clone(a)
	slices.SortFunc(byShare, func(x, y string) int {
		switch sx, sy := callShare(x), callShare(y); {
		case sx < sy:
			return -1
		case sx > sy:
			return 1
		}
		return 0
	})
	want := byShare[:20]
	slices.Sort(want)
	got := keptOf(a, kept)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("variant a kept %v, want the 20 with the smallest share %v", got, want)
	}
}

func TestOnlineDue(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	if _, _, ok := onlineWindow(now.Add(-90*time.Second), now, time.Minute); ok {
		t.Error("a watermark 90 s ago is due, want not due")
	}
	mark := now.Add(-2*time.Minute - time.Second)
	since, until, ok := onlineWindow(mark, now, time.Minute)
	if !ok || !since.Equal(mark) || !until.Equal(now.Add(-time.Minute)) {
		t.Errorf("a watermark 2m1s ago: due %v, window [%s, %s), want due with [%s, %s)", ok, since, until, mark, now.Add(-time.Minute))
	}

	updated := now.Add(-10 * time.Minute)
	last := &core.EvalRun{CallFilter: &core.RunCalls{Since: now.Add(-time.Hour), Until: now.Add(-5 * time.Minute)}}
	if got := watermark(last, updated); !got.Equal(last.CallFilter.Until) {
		t.Errorf("watermark = %s, want the last run's until %s, the later", got, last.CallFilter.Until)
	}
	last.CallFilter.Until = now.Add(-20 * time.Minute)
	if got := watermark(last, updated); !got.Equal(updated) {
		t.Errorf("watermark = %s, want the suite's last write %s, the later", got, updated)
	}
	if got := watermark(nil, updated); !got.Equal(updated) {
		t.Errorf("watermark with no run = %s, want the suite's last write %s", got, updated)
	}
}

func TestScorableCall(t *testing.T) {
	failed := core.CallRow{ID: "r1", CallID: "c1", Attempt: 1, Status: "error"}
	ok := core.CallRow{ID: "r2", CallID: "c1", Attempt: 2, Status: "ok", HasCapture: true}
	if row, yes := scorable([]core.CallRow{failed, ok}); !yes || row.ID != "r2" {
		t.Errorf("error then ok with a capture: scorable %v on row %q, want the ok row r2", yes, row.ID)
	}
	for name, row := range map[string]core.CallRow{
		"sensitive":                   {ID: "r3", CallID: "c2", Status: "ok", HasCapture: true, Sensitive: true},
		"no capture":                  {ID: "r4", CallID: "c3", Status: "ok"},
		"zero retention":              {ID: "r5", CallID: "c4", Status: "ok", HasCapture: true, Privacy: "zdr"},
		"zero retention and a region": {ID: "r6", CallID: "c5", Status: "ok", HasCapture: true, Privacy: "zdr, region=eu"},
		"failed":                      {ID: "r7", CallID: "c6", Status: "error", HasCapture: true},
	} {
		if _, yes := scorable([]core.CallRow{failed, row}); yes {
			t.Errorf("a call whose only ok row is %s is scorable, want not", name)
		}
	}
}
