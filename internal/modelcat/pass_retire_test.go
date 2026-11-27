// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// retireClockAt sets the env's clock to 09:30 UTC daysBefore days before day.
func retireClockAt(e *dbEnv, day string, daysBefore int) {
	d, err := time.Parse(time.DateOnly, day)
	if err != nil {
		panic(err)
	}
	e.clock.mu.Lock()
	defer e.clock.mu.Unlock()
	e.clock.t = d.AddDate(0, 0, -daysBefore).Add(9*time.Hour + 30*time.Minute)
}

// retireRunPass runs pass 30 once.
func retireRunPass(t *testing.T, e *dbEnv) {
	t.Helper()
	if err := retirePass(context.Background(), e.s, "demo", &RunResult{}, RunOptions{}); err != nil {
		t.Fatal(err)
	}
}

// retireNotices is the project's model.retiring notices, oldest first, as their data.
func retireNotices(t *testing.T, e *dbEnv) []retiringData {
	t.Helper()
	ns, err := e.st.ListNotices(context.Background(), core.NoticeQuery{Project: "demo", Type: "model.retiring"})
	if err != nil {
		t.Fatal(err)
	}
	var out []retiringData
	for _, n := range slices.Backward(ns) {
		var d retiringData
		if err := json.Unmarshal(n.Data, &d); err != nil {
			t.Fatal(err)
		}
		if n.Subject != "model:"+d.Model {
			t.Errorf("subject %q for model %s", n.Subject, d.Model)
		}
		out = append(out, d)
	}
	return out
}

func retireThresholds(ds []retiringData) []int {
	var out []int
	for _, d := range ds {
		out = append(out, d.ThresholdDays)
	}
	return out
}

func TestRetirePassRegistered(t *testing.T) {
	var got []string
	for _, p := range passes {
		if p.name == "retire" || p.name == "gone" {
			got = append(got, p.name)
			if want := map[string]int{"retire": 30, "gone": 40}[p.name]; p.order != want {
				t.Errorf("pass %s has order %d, want %d", p.name, p.order, want)
			}
		}
	}
	if !slices.Equal(got, []string{"retire", "gone"}) {
		t.Errorf("passes %v, want retire then gone", got)
	}
}

func TestRetirePassSendsAtThirtySevenAndOneDays(t *testing.T) {
	e := retireEnv(t)
	for _, before := range []int{31, 30, 29, 8, 7, 2, 1, 0} {
		retireClockAt(e, retireOn, before)
		retireRunPass(t, e)
	}
	got := retireNotices(t, e)
	if th := retireThresholds(got); !slices.Equal(th, []int{30, 7, 1}) {
		t.Fatalf("thresholds %v, want 30, 7 and 1", th)
	}
	for i, days := range []int{30, 7, 1} {
		if got[i].Model != "swift-2" || got[i].RetiresAt != retireOn || got[i].DaysLeft != days || got[i].CatalogFamily != "acme/swift" ||
			len(got[i].NamedBy) == 0 {
			t.Errorf("notice %d = %+v", i, got[i])
		}
	}

	ns, err := e.st.ListNotices(context.Background(), core.NoticeQuery{Project: "demo", Type: "model.retiring", Limit: 1})
	if err != nil || len(ns) != 1 {
		t.Fatalf("notices %+v %v", ns, err)
	}
	if first, _, _ := strings.Cut(ns[0].Text, "\n"); first != "swift-2 retires in 1 day, on "+retireOn+" (acme/swift-2, offer demo-a/swift-2)." {
		t.Errorf("the 1-day notice's title %q", first)
	}
}

func TestRetirePassFirstSeenLate(t *testing.T) {
	e := retireEnv(t)
	retireClockAt(e, retireOn, 5)
	retireRunPass(t, e)
	retireRunPass(t, e)
	if th := retireThresholds(retireNotices(t, e)); !slices.Equal(th, []int{7}) {
		t.Errorf("thresholds %v, want one notice at 7", th)
	}
}

func TestRetirePassNewDateStartsOver(t *testing.T) {
	e := retireEnv(t)
	retireClockAt(e, retireOn, 20)
	retireRunPass(t, e)

	// The date moves 10 days later: the 30-day notice goes out again, for the new date.
	retireBatch(t, e, nil, []core.Offer{retireOffer("demo-a", "swift-2", "acme/swift-2", "2026-12-20")})
	retireRunPass(t, e)
	got := retireNotices(t, e)
	if len(got) != 2 || got[0].ThresholdDays != 30 || got[1].ThresholdDays != 30 || got[0].RetiresAt != retireOn ||
		got[1].RetiresAt != "2026-12-20" || got[1].DaysLeft != 30 {
		t.Fatalf("notices %+v, want a 30-day notice for each date", got)
	}
	retireRunPass(t, e)
	if n := len(retireNotices(t, e)); n != 2 {
		t.Errorf("%d notices after a third run, want 2", n)
	}
}

func TestRetirePassDryRun(t *testing.T) {
	e := retireEnv(t)
	retireClockAt(e, retireOn, 5)
	if err := retirePass(context.Background(), e.s, "demo", &RunResult{}, RunOptions{DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if n := len(retireNotices(t, e)); n != 0 {
		t.Errorf("%d notices from a dry run", n)
	}
}

// Two planners of one project can run at once: one holding the pass's lock makes the other skip the pass.
func TestRetirePassSkipsWhileLocked(t *testing.T) {
	e := retireEnv(t)
	retireClockAt(e, retireOn, 5)
	unlock, ok, err := e.st.TryLock(context.Background(), "catalog.pass.retire:demo")
	if err != nil || !ok {
		t.Fatalf("TryLock: %v %v", ok, err)
	}
	retireRunPass(t, e)
	if n := len(retireNotices(t, e)); n != 0 {
		t.Fatalf("%d notices while another planner holds the pass, want 0", n)
	}
	unlock()
	retireRunPass(t, e)
	if th := retireThresholds(retireNotices(t, e)); !slices.Equal(th, []int{7}) {
		t.Errorf("thresholds %v after the unlock, want one notice at 7", th)
	}
}

// retireSpendStore counts the Spend reads.
type retireSpendStore struct {
	core.Store
	spends *int
}

func (r retireSpendStore) Spend(ctx context.Context, project string, f core.SpendFilter) ([]core.SpendRow, error) {
	*r.spends++
	return r.Store.Spend(ctx, project, f)
}

// The spend and the successor are read only for models that still need a notice.
func TestRetirePassReadsSpendOnlyWhenDue(t *testing.T) {
	e := retireEnv(t)
	spends := 0
	e.s.store = retireSpendStore{Store: e.st, spends: &spends}
	retireClockAt(e, retireOn, 20)
	retireRunPass(t, e)
	if n := len(retireNotices(t, e)); n != 1 || spends == 0 {
		t.Fatalf("%d notices after %d spend reads, want the 30-day notice with its spend", n, spends)
	}
	spends = 0
	for _, before := range []int{20, 19, 10} {
		retireClockAt(e, retireOn, before)
		retireRunPass(t, e)
	}
	if n := len(retireNotices(t, e)); n != 1 || spends != 0 {
		t.Errorf("%d notices and %d spend reads after three runs with nothing due, want 1 and 0", n, spends)
	}
}

func TestRetireThreshold(t *testing.T) {
	for days, want := range map[int]int{31: 0, 30: 30, 8: 30, 7: 7, 2: 7, 1: 1, 0: 1, -3: 1} {
		if got := retireThreshold(days); got != want {
			t.Errorf("retireThreshold(%d) = %d, want %d", days, got, want)
		}
	}
}
