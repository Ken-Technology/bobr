// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package testspend

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// now is the fake clock's time: 30 seconds before UTC midnight.
var now = time.Date(2026, 3, 10, 23, 59, 30, 0, time.UTC)

type fixedClock struct{}

func (fixedClock) Now() time.Time { return now }

// reserveCall and settleCall record what the admitter asked the store.
type reserveCall struct {
	project, run                 string
	day                          time.Time
	est, runCap, dailyCap, pgCap float64
}

type settleCall struct {
	project, run string
	day          time.Time
	est, cost    float64
}

// fakeStore answers Reserve with refused and err, and records every call. Any other store method panics.
type fakeStore struct {
	core.Store
	refused string
	err     error

	mu             sync.Mutex
	reserves       []reserveCall
	settles        []settleCall
	settleErr      error // the context's error as Settle ran
	settleDeadline bool  // the context had a deadline
}

func (f *fakeStore) Reserve(_ context.Context, project, run string, day time.Time, est, runCap, dailyCap, pgCap float64) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reserves = append(f.reserves, reserveCall{project, run, day, est, runCap, dailyCap, pgCap})
	return f.refused, f.err
}

func (f *fakeStore) Settle(ctx context.Context, project, run string, day time.Time, est, cost float64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.settles = append(f.settles, settleCall{project, run, day, est, cost})
	_, f.settleDeadline = ctx.Deadline()
	f.settleErr = ctx.Err()
	return nil
}

func (f *fakeStore) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.reserves) + len(f.settles)
}

// fakePricer prices 1 USD per million input tokens and 2 per million output tokens, and records the usage.
type fakePricer struct {
	mu    sync.Mutex
	usage []core.Usage
}

func (p *fakePricer) Cost(_ core.ModelSpec, _ core.RouteVendor, u core.Usage) (float64, core.CostSource) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.usage = append(p.usage, u)
	return float64(u.InputTokens)/1e6 + 2*float64(u.OutputTokens)/1e6, core.CostPriceTable
}

// newAdmitter answers an admitter on st whose settings source answers tests and err.
func newAdmitter(st *fakeStore, pr *fakePricer, tests *core.TestSettings, err error) *Admitter {
	a := New(Options{Store: st, Pricer: pr, Clock: fixedClock{}})
	a.settings = func(string) (*core.TestSettings, error) { return tests, err }
	return a
}

// attempt is an attempt of a run-tagged call with a resolved model.
func attempt(run string, inTokens, maxTokens int) core.AdmitInput {
	return core.AdmitInput{CallID: core.NewID(), Project: "demo", Run: run, Resolved: &core.Resolved{},
		Target: core.Target{Vendor: "fake-a"}, InputTokens: inTokens, MaxTokens: maxTokens}
}

func TestAdmitNoRunUntouched(t *testing.T) {
	st, pr := &fakeStore{}, &fakePricer{}
	a := newAdmitter(st, pr, nil, errors.New("never read"))
	adm := a.Admit(context.Background(), attempt("", 1000, 0))
	if adm.Refused != nil || adm.Budget != nil || adm.Settle != nil {
		t.Fatalf("an attempt with no run tag: %+v, want a zero Admission", adm)
	}
	if st.calls() != 0 || len(pr.usage) != 0 {
		t.Fatalf("the store got %d calls and the pricer %d, want none", st.calls(), len(pr.usage))
	}
}

func TestAdmitTenantPayerPasses(t *testing.T) {
	st, pr := &fakeStore{refused: "run:r1"}, &fakePricer{}
	a := newAdmitter(st, pr, nil, nil)
	a.payer = func(core.RouteVendor) (string, string) { return core.PayerTenant, "tk_1" }
	adm := a.Admit(context.Background(), attempt("r1", 1000, 0))
	if adm.Refused != nil || adm.Budget != nil || adm.Settle != nil {
		t.Fatalf("a tenant-paid attempt: %+v, want a zero Admission", adm)
	}
	if st.calls() != 0 {
		t.Fatalf("the store got %d calls, want none", st.calls())
	}
}

func TestAdmitEstimate(t *testing.T) {
	st, pr := &fakeStore{}, &fakePricer{}
	a := newAdmitter(st, pr, nil, nil)
	a.Admit(context.Background(), attempt("r1", 1000, 0))
	a.Admit(context.Background(), attempt("r1", 1000, 200))
	if len(pr.usage) != 2 || !reflect.DeepEqual(pr.usage[0], core.Usage{InputTokens: 1000, OutputTokens: 4096}) ||
		!reflect.DeepEqual(pr.usage[1], core.Usage{InputTokens: 1000, OutputTokens: 200}) {
		t.Fatalf("the pricer got %+v, want 1000 in with 4096 out, then 200 out", pr.usage)
	}
	day := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	want := []reserveCall{
		{"demo", "r1", day, 0.001 + 2*0.004096, 5, 50, 5},
		{"demo", "r1", day, 0.001 + 2*0.0002, 5, 50, 5},
	}
	if len(st.reserves) != 2 {
		t.Fatalf("%d reserves, want 2", len(st.reserves))
	}
	for i, got := range st.reserves {
		w := want[i]
		if got.project != w.project || got.run != w.run || !got.day.Equal(w.day) || got.runCap != w.runCap ||
			got.dailyCap != w.dailyCap || got.pgCap != w.pgCap || got.est-w.est > 1e-12 || w.est-got.est > 1e-12 {
			t.Errorf("reserve %d: %+v, want %+v", i, got, w)
		}
	}

	// The project's own caps, and no resolved model: the estimate is 0.
	st2, pr2 := &fakeStore{}, &fakePricer{}
	a = newAdmitter(st2, pr2, &core.TestSettings{RunCapUSD: 1, DailyCapUSD: 2, PlaygroundDailyCapUSD: 3}, nil)
	in := attempt("playground-1", 1000, 0)
	in.Resolved = nil
	a.Admit(context.Background(), in)
	if len(pr2.usage) != 0 || len(st2.reserves) != 1 || st2.reserves[0].est != 0 ||
		st2.reserves[0].runCap != 1 || st2.reserves[0].dailyCap != 2 || st2.reserves[0].pgCap != 3 {
		t.Fatalf("no model: pricer %+v, reserves %+v; want no pricing, est 0 and caps 1, 2, 3", pr2.usage, st2.reserves)
	}
}

func TestAdmitRunRefusal(t *testing.T) {
	st := &fakeStore{refused: "run:r1"}
	adm := newAdmitter(st, &fakePricer{}, nil, nil).Admit(context.Background(), attempt("r1", 10, 0))
	if adm.Refused == nil || adm.Refused.Kind != core.ErrBudget || adm.Refused.RetryAfter != 0 ||
		adm.Refused.Message != "test spend cap run:r1 reached" {
		t.Fatalf("refused %+v, want kind budget with no retry", adm.Refused)
	}
	if m := adm.Budget; m == nil || m.Action != core.BudgetBlocked || m.Budget != "run:r1" || m.ResetsAt != nil ||
		m.Used != 0 || m.Remaining != 0 || m.Bucket != "" {
		t.Fatalf("mark %+v, want blocked by run:r1 with no reset", adm.Budget)
	}
	if adm.Settle != nil {
		t.Fatal("a refusal holds nothing, so it has no Settle")
	}
}

func TestAdmitDailyRefusal(t *testing.T) {
	midnight := time.Date(2026, 3, 11, 0, 0, 0, 0, time.UTC)
	for _, name := range []string{core.TestDailyBudget, core.TestPlaygroundBudget} {
		st := &fakeStore{refused: name}
		adm := newAdmitter(st, &fakePricer{}, nil, nil).Admit(context.Background(), attempt("playground-1", 10, 0))
		if adm.Refused == nil || adm.Refused.Kind != core.ErrBudget || adm.Refused.RetryAfter != 30*time.Second ||
			adm.Refused.Message != "test spend cap "+name+" reached" {
			t.Fatalf("%s: refused %+v, want kind budget retrying after 30s", name, adm.Refused)
		}
		if m := adm.Budget; m == nil || m.Action != core.BudgetBlocked || m.Budget != name || m.ResetsAt == nil || !m.ResetsAt.Equal(midnight) {
			t.Fatalf("%s: mark %+v, want blocked resetting at %s", name, adm.Budget, midnight)
		}
	}
}

func TestAdmitStoreDown(t *testing.T) {
	for name, a := range map[string]*Admitter{
		"reserve fails":  newAdmitter(&fakeStore{err: errors.New("connection refused")}, &fakePricer{}, nil, nil),
		"settings fails": newAdmitter(&fakeStore{}, &fakePricer{}, nil, errors.New("project demo does not load")),
	} {
		adm := a.Admit(context.Background(), attempt("r1", 10, 0))
		if adm.Refused == nil || adm.Refused.Kind != core.ErrLimited || adm.Refused.RetryAfter != time.Second ||
			adm.Refused.Message != "the test spend store cannot be reached" {
			t.Errorf("%s: refused %+v, want kind limited retrying after 1s", name, adm.Refused)
		}
		if adm.Budget != nil || adm.Settle != nil {
			t.Errorf("%s: mark %+v, settle set %t; want neither", name, adm.Budget, adm.Settle != nil)
		}
	}
}

func TestAdmitSettle(t *testing.T) {
	st := &fakeStore{}
	a := newAdmitter(st, &fakePricer{}, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	adm := a.Admit(ctx, attempt("r1", 1000, 200))
	if adm.Refused != nil || adm.Budget != nil || adm.Settle == nil {
		t.Fatalf("admitted: %+v, want no refusal, no mark and a Settle", adm)
	}
	cancel() // the call's context is done when the attempt settles
	adm.Settle(0.002)
	if len(st.settles) != 1 {
		t.Fatalf("%d settles, want 1", len(st.settles))
	}
	got, est := st.settles[0], st.reserves[0].est
	if got.project != "demo" || got.run != "r1" || !got.day.Equal(st.reserves[0].day) || got.est != est || got.cost != 0.002 {
		t.Fatalf("settle %+v, want r1 on the reserve's day with est %v and cost 0.002", got, est)
	}
	if st.settleErr != nil {
		t.Fatalf("Settle ran with a done context: %v", st.settleErr)
	}
	if !st.settleDeadline {
		t.Fatal("Settle ran with no deadline")
	}
}

func TestNextMidnight(t *testing.T) {
	for _, tc := range []struct{ at, want time.Time }{
		{now, time.Date(2026, 3, 11, 0, 0, 0, 0, time.UTC)},
		{time.Date(2026, 3, 11, 0, 0, 0, 0, time.UTC), time.Date(2026, 3, 12, 0, 0, 0, 0, time.UTC)},
		{time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)},
		// 01:00 in UTC+2 is 23:00 UTC of the day before.
		{time.Date(2026, 3, 11, 1, 0, 0, 0, time.FixedZone("east", 2*3600)), time.Date(2026, 3, 11, 0, 0, 0, 0, time.UTC)},
	} {
		if got := NextMidnight(tc.at); !got.Equal(tc.want) || got.Location() != time.UTC {
			t.Errorf("NextMidnight(%s) = %s, want %s", tc.at, got, tc.want)
		}
	}
}

func TestCaps(t *testing.T) {
	if r, d, p := Caps(nil); r != 5 || d != 50 || p != 5 {
		t.Errorf("Caps(nil) = %v, %v, %v, want 5, 50, 5", r, d, p)
	}
	if r, d, p := Caps(&core.TestSettings{RunCapUSD: 0.5, DailyCapUSD: 7, PlaygroundDailyCapUSD: 0.25}); r != 0.5 || d != 7 || p != 0.25 {
		t.Errorf("Caps = %v, %v, %v, want 0.5, 7, 0.25", r, d, p)
	}
}
