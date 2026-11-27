// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"cmp"
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// fakeFloor answers false for (g1.op, m2), an error for (g1.op, m3), and true for every other pair, or
// for every pair with clearAll set. It records each pair asked.
type fakeFloor struct {
	mu       sync.Mutex
	asked    []floorKey
	clearAll bool
}

func (f *fakeFloor) Clears(_ context.Context, project, operation, model string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, floorKey{project, operation, model})
	switch {
	case f.clearAll:
	case operation == "g1.op" && model == "m2":
		return false, nil
	case operation == "g1.op" && model == "m3":
		return false, errors.New("the eval store is down")
	}
	return true, nil
}

// floorEnv is the switch env with three operations and five budgets: g1.op (budget_model m2), g1.other
// and g2.op; b1 on g1.op to m3, b2 on group g1 less g1.other to m4, b3 on everything to m5, b4 with no
// switch_to, and b5 on group g2 to m6.
func floorEnv(t *testing.T) *swEnv {
	t.Helper()
	e := newSwEnv(t, map[string]string{
		"b1": `{"match":{"operation":["g1.op"]},"limit":1,"switch_to":"m3"}`,
		"b2": `{"match":{"group":["g1"]},"exclude":{"operation":["g1.other"]},"limit":1,"switch_to":"m4"}`,
		"b3": `{"limit":1,"switch_to":"m5"}`,
		"b4": `{"limit":1}`,
		"b5": `{"match":{"group":["g2"]},"limit":1,"switch_to":"m6"}`,
	}, "m2")
	e.st.mu.Lock()
	e.st.snap.Groups["g2"] = core.GroupSpec{}
	e.st.snap.Operations["g1.other"] = core.OperationSpec{Group: "g1", Type: core.TypeChat, Settings: core.Settings{Model: "m1"}}
	e.st.snap.Operations["g2.op"] = core.OperationSpec{Group: "g2", Type: core.TypeChat, Settings: core.Settings{Model: "m1"}}
	e.st.mu.Unlock()
	if err := e.reg.Refresh(context.Background(), "demo"); err != nil {
		t.Fatal(err)
	}
	if err := e.s.refresh(context.Background()); err != nil { // the state cache now holds demo
		t.Fatal(err)
	}
	return e
}

// floorJob answers the budget.floor job.
func floorJob(t *testing.T, s *Service) api.Job {
	t.Helper()
	return jobNamed(t, s, "budget.floor")
}

// jobNamed answers the service's job of the name.
func jobNamed(t *testing.T, s *Service, name string) api.Job {
	t.Helper()
	for _, j := range s.Jobs() {
		if j.Name == name {
			return j
		}
	}
	t.Fatalf("no %s job", name)
	return api.Job{}
}

func TestFloorJob(t *testing.T) {
	e := floorEnv(t)
	e.s.setFloor(false, false, nil)
	j := floorJob(t, e.s)
	if j.Every != 60*time.Second || !j.PerProcess {
		t.Errorf("budget.floor: every %v, per process %v; want 1m, true", j.Every, j.PerProcess)
	}
	if e.s.floorClears("demo", "g1.op", "m4") {
		t.Fatal("a pair clears before the first round")
	}

	// No QualityFloor: every pair clears, asked or not.
	if err := j.Run(context.Background(), api.New(api.Parts{})); err != nil {
		t.Fatal(err)
	}
	for _, k := range []floorKey{{"demo", "g1.op", "m2"}, {"demo", "g1.other", "m4"}, {"other", "x.y", "z"}} {
		if !e.s.floorClears(k.project, k.operation, k.model) {
			t.Errorf("with no QualityFloor, %v does not clear", k)
		}
	}

	// A floor: the round asks every pair, and an error counts as not cleared.
	floor := &fakeFloor{}
	err := j.Run(context.Background(), api.New(api.Parts{QualityFloor: floor}))
	if err == nil {
		t.Error("a round with an error from the floor answered no error, for the job's log")
	}
	want := []floorKey{
		{"demo", "g1.op", "m2"}, {"demo", "g1.op", "m3"}, {"demo", "g1.op", "m4"}, {"demo", "g1.op", "m5"},
		{"demo", "g1.other", "m5"},
		{"demo", "g2.op", "m5"}, {"demo", "g2.op", "m6"},
	}
	got := slices.Clone(floor.asked)
	slices.SortFunc(got, compareFloorKeys)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the round asked\n%v\nwant\n%v", got, want)
	}
	for k, clears := range map[floorKey]bool{
		{"demo", "g1.op", "m2"}:    false, // the floor says no
		{"demo", "g1.op", "m3"}:    false, // the floor erred
		{"demo", "g1.op", "m4"}:    true,
		{"demo", "g2.op", "m6"}:    true,
		{"demo", "g1.other", "m4"}: false, // never asked
	} {
		if got := e.s.floorClears(k.project, k.operation, k.model); got != clears {
			t.Errorf("floorClears%v = %v, want %v", k, got, clears)
		}
	}
}

// A budget with switch_to written between the minute's rounds: budget.floor-new, every 2 seconds like
// the state, asks the floor about the new pair only, and the first call on the budget's spent hard
// bucket after it switches. The resolver never waits on the floor: before that round, the pair not
// asked yet does not clear.
func TestFloorNewAsksNewPairs(t *testing.T) {
	ctx := context.Background()
	e := newSwEnv(t, map[string]string{"b1": `{"limit":100,"switch_to":"m3"}`}, "")
	e.spend(t, nil) // the state cache lists demo
	e.s.setFloor(false, false, nil)
	floor := &fakeFloor{clearAll: true}
	a := api.New(api.Parts{QualityFloor: floor})
	newJob := jobNamed(t, e.s, "budget.floor-new")
	if newJob.Every > 2*time.Second || !newJob.PerProcess {
		t.Errorf("budget.floor-new: every %v, per process %v; want at most 2s, true", newJob.Every, newJob.PerProcess)
	}
	if err := newJob.Run(ctx, a); err != nil || len(floor.asked) != 0 {
		t.Fatalf("before budget.floor's first round: asked %v, err %v; want nothing", floor.asked, err)
	}
	if err := floorJob(t, e.s).Run(ctx, a); err != nil {
		t.Fatal(err)
	}
	want := []floorKey{{"demo", "g1.op", "m3"}}
	if !slices.Equal(floor.asked, want) {
		t.Fatalf("the first round asked %v, want %v", floor.asked, want)
	}

	e.setBudgets(t, map[string]string{"b1": `{"limit":100,"switch_to":"m3"}`, "credits": creditsSpec("m2")}, "")
	e.spend(t, map[string]map[string]float64{"credits": {"tenant=t1": 1}})
	inner := &swStub{}
	wantFirst(t, e.resolve(t, inner, core.ResolveInput{Tenant: "t1"}), inner, 1)

	if err := newJob.Run(ctx, a); err != nil {
		t.Fatal(err)
	}
	if want = append(want, floorKey{"demo", "g1.op", "m2"}); !slices.Equal(floor.asked, want) {
		t.Fatalf("budget.floor-new asked %v in all, want %v: the new pair only", floor.asked, want)
	}
	if res := e.resolve(t, &swStub{}, core.ResolveInput{Tenant: "t1"}); res.ModelName != "m2" || res.BudgetSwitch == nil {
		t.Fatalf("the first call after budget.floor-new: on %s with switch %+v, want the switch to m2", res.ModelName, res.BudgetSwitch)
	}
	if err := newJob.Run(ctx, a); err != nil || len(floor.asked) != len(want) {
		t.Fatalf("a second run asked %v, err %v; want nothing more until budget.floor's next round", floor.asked, err)
	}
}

// budget.floor-new asks nothing after a round that found no QualityFloor, where every pair clears, nor
// past the cap, where budget.floor's rotation asks the pairs.
func TestFloorNewSkips(t *testing.T) {
	ctx := context.Background()
	e := floorEnv(t)
	floor := &fakeFloor{}
	if err := e.s.floorNew(ctx, floor); err != nil || len(floor.asked) != 0 {
		t.Fatalf("after a round with no QualityFloor: asked %v, err %v", floor.asked, err)
	}
	old := maxFloorPairs
	maxFloorPairs = 3
	t.Cleanup(func() { maxFloorPairs = old })
	e.s.setFloor(true, false, map[floorKey]bool{})
	if err := e.s.floorNew(ctx, floor); err != nil || len(floor.asked) != 0 {
		t.Fatalf("past the cap: asked %v, err %v", floor.asked, err)
	}
}

func TestFloorRoundCap(t *testing.T) {
	old := maxFloorPairs
	maxFloorPairs = 3
	t.Cleanup(func() { maxFloorPairs = old })
	e := floorEnv(t)
	// The answers of a round before: every pair cleared.
	e.s.setFloor(true, false, map[floorKey]bool{{"demo", "g2.op", "m6"}: true, {"demo", "g2.op", "m5"}: true})
	floor := &fakeFloor{}
	_ = e.s.floorRound(context.Background(), floor)
	if len(floor.asked) != 3 {
		t.Fatalf("the round asked %d pairs, want the cap, 3", len(floor.asked))
	}
	if !e.s.floorClears("demo", "g2.op", "m6") || !e.s.floorClears("demo", "g2.op", "m5") {
		t.Error("the pairs past the cap lost their old answers")
	}
	if !strings.Contains(e.logs.String(), "budget: quality floor pairs past the cap") {
		t.Errorf("no Warn for the cap:\n%s", e.logs.String())
	}
}

// Past the cap, each round starts where the last one stopped, so every pair is asked within a few rounds.
func TestFloorRoundCapRotates(t *testing.T) {
	old := maxFloorPairs
	maxFloorPairs = 3
	t.Cleanup(func() { maxFloorPairs = old })
	e := floorEnv(t)
	floor := &fakeFloor{}
	for range 3 {
		_ = e.s.floorRound(context.Background(), floor)
	}
	asked := map[floorKey]bool{}
	for _, k := range floor.asked {
		asked[k] = true
	}
	if pairs := e.s.floorPairs(context.Background()); len(asked) != len(pairs) {
		t.Errorf("3 rounds of 3 asked %d of the %d pairs: %v", len(asked), len(pairs), floor.asked)
	}
	if !e.s.floorClears("demo", "g2.op", "m6") {
		t.Error("the last pair, asked in the third round, does not clear")
	}
}

// The floor's first round runs with the state's first refresh: before the state cache has listed the
// projects, the round lists them itself, so a switch need not wait a minute after every start.
func TestFloorFirstRoundListsProjects(t *testing.T) {
	e := newSwEnv(t, map[string]string{"credits": creditsSpec("m4")}, "")
	floor := &fakeFloor{}
	if err := e.s.floorRound(context.Background(), floor); err != nil {
		t.Fatal(err)
	}
	if want := []floorKey{{"demo", "g1.op", "m4"}}; !slices.Equal(floor.asked, want) {
		t.Errorf("the first round asked %v, want %v", floor.asked, want)
	}
	if !e.s.floorClears("demo", "g1.op", "m4") {
		t.Error("(g1.op, m4) does not clear after the first round")
	}
}

func TestFloorRoundStops(t *testing.T) {
	e := floorEnv(t)
	e.s.setFloor(true, false, map[floorKey]bool{{"demo", "g1.op", "m4"}: true})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := e.s.floorRound(ctx, &fakeFloor{}); !errors.Is(err, context.Canceled) {
		t.Errorf("a round on a done context answered %v", err)
	}
	if !e.s.floorClears("demo", "g1.op", "m4") {
		t.Error("a round that stopped replaced the old answers")
	}
}

func TestFloorAskRecovers(t *testing.T) {
	e := floorEnv(t)
	_ = e.s.floorRound(context.Background(), panicFloor{})
	if e.s.floorClears("demo", "g1.op", "m4") {
		t.Error("a pair whose floor panicked clears")
	}
}

type panicFloor struct{}

func (panicFloor) Clears(context.Context, string, string, string) (bool, error) { panic("boom") }

func compareFloorKeys(a, b floorKey) int {
	return cmp.Or(cmp.Compare(a.project, b.project), cmp.Compare(a.operation, b.operation), cmp.Compare(a.model, b.model))
}
