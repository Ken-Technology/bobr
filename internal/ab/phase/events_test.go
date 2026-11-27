// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package phase

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

var (
	t0 = time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC) // phase 1 starts
	t1 = t0.Add(24 * time.Hour)                       // phase 2 starts
	t2 = t0.Add(48 * time.Hour)                       // the experiment ends, when a test ends it
)

// fixture is project demo with change rows written straight to the table, a hand-built snapshot and two phases:
// phase 1 [t0, t1) with default 50 and concise 50 on the operation's small-1, and phase 2 from t1 with the same
// weights and concise on its own small-2.
type fixture struct {
	t      *testing.T
	st     *store.PG
	snap   *core.Snapshot
	spec   core.ExperimentSpec
	phases []core.Phase
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	st := testdb.Store(t)
	for _, name := range []string{"demo", "other"} {
		admin := core.APIKey{ID: core.NewID(), Project: name, Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_" + name}
		if _, err := st.CreateProject(context.Background(), name, admin, "hash-"+name, false); err != nil {
			t.Fatal(err)
		}
	}
	started := t0
	spec := core.ExperimentSpec{Operation: "support.reply", Primary: core.MetricRef{Metric: "cost_per_call"},
		State: core.ExperimentRunning, StartedAt: &started}
	op := core.OperationSpec{Group: "support", Settings: core.Settings{Model: "small-1"},
		Variants: []core.Variant{{Name: "default", Weight: 50}, {Name: "concise", Weight: 50}}}
	snap := &core.Snapshot{Project: "demo", Groups: map[string]core.GroupSpec{"support": {}},
		Operations: map[string]core.OperationSpec{"support.reply": op}, Experiments: map[string]core.ExperimentSpec{"exp1": spec}}
	end1 := t1
	weights := map[string]int{"default": 50, "concise": 50}
	arms := []string{"concise", "default"}
	phases := []core.Phase{
		{Number: 1, Start: t0, End: &end1, ChangeID: 1, Weights: weights, Arms: arms,
			Variants: []core.Variant{{Name: "default", Weight: 50}, {Name: "concise", Weight: 50}}},
		{Number: 2, Start: t1, ChangeID: 2, Weights: weights, Arms: arms,
			Variants: []core.Variant{{Name: "default", Weight: 50}, {Name: "concise", Weight: 50, Settings: core.Settings{Model: "small-2"}}}},
	}
	return &fixture{t: t, st: st, snap: snap, spec: spec, phases: phases}
}

// end marks the experiment state at t2 with reason, and ends phase 2 there.
func (f *fixture) end(state core.ExperimentState, reason string) {
	ended := t2
	f.spec.State, f.spec.EndedAt, f.spec.EndReason = state, &ended, reason
	f.phases[1].End = &ended
	f.snap.Experiments["exp1"] = f.spec
}

// concise sets concise's settings in phase 2.
func (f *fixture) concise(s core.Settings) { f.phases[1].Variants[1].Settings = s }

// row writes one change row straight to the table and returns its id. An empty before or after is null.
func (f *fixture) row(project string, kind core.Kind, name string, at time.Time, before, after string) int64 {
	f.t.Helper()
	null := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	var id int64
	err := f.st.Pool().QueryRow(context.Background(), `INSERT INTO registry_changes
		(project, kind, name, version, before, after, reason, actor, actor_kind, created_at)
		VALUES ($1, $2, $3, 1, $4::text::jsonb, $5::text::jsonb, 'a free text reason', 'admin', 'key', $6) RETURNING id`,
		project, string(kind), name, null(before), null(after), at).Scan(&id)
	if err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *fixture) events() []core.PhaseEvent {
	f.t.Helper()
	got, err := events(context.Background(), f.st, f.snap, "exp1", f.spec, f.phases)
	if err != nil {
		f.t.Fatal(err)
	}
	return got
}

// wantEvents compares events by "<type> <phase> <kind> <name> [<detail>] #<change>", in order.
func wantEvents(t *testing.T, got []core.PhaseEvent, want ...string) {
	t.Helper()
	shown := []string{}
	for _, e := range got {
		shown = append(shown, fmt.Sprintf("%s %d %s %s [%s] #%d", e.Type, e.Phase, e.Kind, e.Name, e.Detail, e.ChangeID))
	}
	if want == nil {
		want = []string{}
	}
	if !reflect.DeepEqual(shown, want) {
		t.Fatalf("events:\n%s\nwant:\n%s", strings.Join(shown, "\n"), strings.Join(want, "\n"))
	}
}

const (
	model1 = `{"types":["chat"],"price":{"input":1,"output":2}}`
	model2 = `{"types":["chat"],"price":{"input":3,"output":4}}`
)

// opSpec is support.reply with concise at weight w, on small-2.
func opSpec(w int) string {
	return fmt.Sprintf(`{"group":"support","type":"chat","settings":{"model":"small-1"},"variants":[{"name":"default","weight":50},`+
		`{"name":"concise","weight":%d,"settings":{"model":"small-2"}}]}`, w)
}

// expSpec is exp1 in state with the rest of an ended one when ended is set.
func expSpec(state, endReason string) string {
	s := `{"operation":"support.reply","primary":{"metric":"cost_per_call"},"state":"` + state + `","started_at":"2026-11-02T09:00:00Z"`
	if endReason != "" {
		s += `,"ended_at":"2026-11-04T09:00:00Z","end_reason":"` + endReason + `"`
	}
	return s + "}"
}

func TestEventsModelChange(t *testing.T) {
	f := newFixture(t)
	inPhase2 := f.row("demo", core.KindModel, "small-2", t1.Add(time.Minute), model1, model2)
	f.row("demo", core.KindModel, "small-2", t0.Add(time.Minute), model1, model2) // no arm ran small-2 in phase 1
	f.row("demo", core.KindModel, "other-model", t0.Add(time.Minute), model1, model2)
	shared := f.row("demo", core.KindModel, "small-1", t0.Add(2*time.Minute), model1, model2)
	got := f.events()
	wantEvents(t, got,
		fmt.Sprintf("model 1 model small-1 [arm=concise] #%d", shared),
		fmt.Sprintf("model 1 model small-1 [arm=default] #%d", shared),
		fmt.Sprintf("model 2 model small-2 [arm=concise] #%d", inPhase2))
	if !got[2].At.Equal(t1.Add(time.Minute)) {
		t.Fatalf("the phase 2 event is at %s, want %s", got[2].At, t1.Add(time.Minute))
	}
}

func TestEventsFamilyMove(t *testing.T) {
	f := newFixture(t)
	f.concise(core.Settings{Model: "fam-small"})
	moved := f.row("demo", core.KindFamily, "fam-small", t1.Add(time.Minute),
		`{"catalog_family":"acme/swift","current":"small-1","follow":"latest"}`, `{"catalog_family":"acme/swift","current":"small-2","follow":"latest"}`)
	f.row("demo", core.KindFamily, "fam-small", t1.Add(2*time.Minute),
		`{"catalog_family":"acme/swift","current":"small-2","follow":"latest"}`, `{"catalog_family":"acme/swift","current":"small-2","follow":"latest","locked":true}`)
	// The arm runs the family's current model, so a change to that model is an event of the arm too.
	price := f.row("demo", core.KindModel, "small-2", t1.Add(3*time.Minute), model1, model2)
	wantEvents(t, f.events(),
		fmt.Sprintf("family 2 family fam-small [arm=concise from=small-1 to=small-2] #%d", moved),
		fmt.Sprintf("model 2 model small-2 [arm=concise] #%d", price))
}

// TestEventsModelAfterFamilyMove: an arm that follows a family runs the model the family points at, at the time. A
// change to small-1 after the family moved concise to small-2 is the control's event only.
func TestEventsModelAfterFamilyMove(t *testing.T) {
	f := newFixture(t)
	f.concise(core.Settings{Model: "fam-small"})
	f.row("demo", core.KindFamily, "fam-small", t0.Add(-time.Hour), "", `{"catalog_family":"acme/swift","current":"small-1","follow":"latest"}`)
	before := f.row("demo", core.KindModel, "small-1", t1.Add(time.Minute), model1, model2)
	moved := f.row("demo", core.KindFamily, "fam-small", t1.Add(2*time.Minute),
		`{"catalog_family":"acme/swift","current":"small-1","follow":"latest"}`, `{"catalog_family":"acme/swift","current":"small-2","follow":"latest"}`)
	after := f.row("demo", core.KindModel, "small-1", t1.Add(3*time.Minute), model2, model1)
	wantEvents(t, f.events(),
		fmt.Sprintf("model 2 model small-1 [arm=concise] #%d", before),
		fmt.Sprintf("model 2 model small-1 [arm=default] #%d", before),
		fmt.Sprintf("family 2 family fam-small [arm=concise from=small-1 to=small-2] #%d", moved),
		fmt.Sprintf("model 2 model small-1 [arm=default] #%d", after))
}

func TestEventsLabelMove(t *testing.T) {
	f := newFixture(t)
	f.concise(core.Settings{Model: "small-2", Prompt: &core.PromptRef{Name: "p1"}})
	production := f.row("demo", core.KindPromptLabels, "p1", t1.Add(time.Minute),
		`{"labels":{"production":3,"staging":5}}`, `{"labels":{"production":4,"staging":5}}`)
	staging := f.row("demo", core.KindPromptLabels, "p1", t1.Add(2*time.Minute),
		`{"labels":{"production":4,"staging":5}}`, `{"labels":{"production":4,"staging":6}}`)
	wantEvents(t, f.events(), fmt.Sprintf("label 2 prompt_labels p1 [arm=concise label=production from=3 to=4] #%d", production))

	f.concise(core.Settings{Model: "small-2", Prompt: &core.PromptRef{Name: "p1", Label: "staging"}})
	wantEvents(t, f.events(), fmt.Sprintf("label 2 prompt_labels p1 [arm=concise label=staging from=5 to=6] #%d", staging))

	// An arm pinned to a version follows no label.
	f.concise(core.Settings{Model: "small-2", Prompt: &core.PromptRef{Name: "p1", Version: 3}})
	wantEvents(t, f.events())
}

// TestEventsLabelAddedRemoved: a label that is new has no from, and one that is removed has no to, never a version 0.
func TestEventsLabelAddedRemoved(t *testing.T) {
	f := newFixture(t)
	f.concise(core.Settings{Model: "small-2", Prompt: &core.PromptRef{Name: "p1", Label: "canary"}})
	added := f.row("demo", core.KindPromptLabels, "p1", t1.Add(time.Minute), `{"labels":{"production":3}}`, `{"labels":{"production":3,"canary":4}}`)
	removed := f.row("demo", core.KindPromptLabels, "p1", t1.Add(2*time.Minute), `{"labels":{"production":3,"canary":4}}`, `{"labels":{"production":3}}`)
	wantEvents(t, f.events(),
		fmt.Sprintf("label 2 prompt_labels p1 [arm=concise label=canary to=4] #%d", added),
		fmt.Sprintf("label 2 prompt_labels p1 [arm=concise label=canary from=4] #%d", removed))
}

func TestEventsDrain(t *testing.T) {
	f := newFixture(t)
	drain := f.row("demo", core.KindOperation, "support.reply", t1.Add(5*time.Minute), opSpec(50), opSpec(0))
	f.row("demo", core.KindOperation, "support.reply", t1.Add(6*time.Minute), opSpec(0), opSpec(50))
	wantEvents(t, f.events(), fmt.Sprintf("drain 2 operation support.reply [arm=concise] #%d", drain))

	// Auto-stop drains in the stop's write, which comes after ended_at.
	f.end(core.ExperimentStopped, "guardrail error_rate")
	stopWrite := t2.Add(time.Second)
	inStop := f.row("demo", core.KindOperation, "support.reply", stopWrite, opSpec(50), opSpec(0))
	stop := f.row("demo", core.KindExperiment, "exp1", stopWrite, expSpec("running", ""), expSpec("stopped", "guardrail error_rate"))
	wantEvents(t, f.events(),
		fmt.Sprintf("drain 2 operation support.reply [arm=concise] #%d", drain),
		fmt.Sprintf("drain 2 operation support.reply [arm=concise guardrail=error_rate] #%d", inStop),
		fmt.Sprintf("stop 2 experiment exp1 [] #%d", stop))
}

func TestEventsStopConclude(t *testing.T) {
	f := newFixture(t)
	f.end(core.ExperimentConcluded, "stopped by agent")
	f.row("demo", core.KindExperiment, "exp1", t0, expSpec("draft", ""), expSpec("running", ""))
	stop := f.row("demo", core.KindExperiment, "exp1", t2, expSpec("running", ""), expSpec("stopped", "stopped by agent"))
	conclude := f.row("demo", core.KindExperiment, "exp1", t2.Add(time.Hour), expSpec("stopped", "stopped by agent"),
		strings.TrimSuffix(expSpec("concluded", "stopped by agent"), "}")+`,"shipped":"default"}`)
	got := f.events()
	wantEvents(t, got, fmt.Sprintf("stop 2 experiment exp1 [] #%d", stop), fmt.Sprintf("conclude 2 experiment exp1 [] #%d", conclude))
	if !got[1].At.Equal(t2.Add(time.Hour)) {
		t.Fatalf("the conclude is at %s, want %s", got[1].At, t2.Add(time.Hour))
	}
}

// TestEventsConcludeWrite: the operation's rows in a conclude's write drain no arm, even when the app's clock, which
// set ended_at, ran ahead of the database's, which stamped the write.
func TestEventsConcludeWrite(t *testing.T) {
	f := newFixture(t)
	f.end(core.ExperimentConcluded, "concluded")
	write := t2.Add(-time.Millisecond)
	f.row("demo", core.KindOperation, "support.reply", write, opSpec(50), opSpec(0))
	conclude := f.row("demo", core.KindExperiment, "exp1", write, expSpec("running", ""),
		strings.TrimSuffix(expSpec("concluded", "concluded"), "}")+`,"shipped":"default"}`)
	wantEvents(t, f.events(), fmt.Sprintf("conclude 2 experiment exp1 [] #%d", conclude))
}

func TestEventsNotInForce(t *testing.T) {
	f := newFixture(t)
	earlier := t0.Add(-time.Hour)
	f.snap.Experiments["exp0"] = core.ExperimentSpec{Operation: "support.reply", State: core.ExperimentRunning, StartedAt: &earlier}
	got := f.events()
	wantEvents(t, got, "not_in_force 1 experiment exp0 [] #0")
	if !got[0].At.Equal(earlier) {
		t.Fatalf("not_in_force at %s, want exp0's start %s", got[0].At, earlier)
	}

	later := t0.Add(time.Hour)
	f.snap.Experiments["exp0"] = core.ExperimentSpec{Operation: "support.reply", State: core.ExperimentRunning, StartedAt: &later}
	wantEvents(t, f.events())

	// A stopped experiment's report says nothing about force.
	f.snap.Experiments["exp0"] = core.ExperimentSpec{Operation: "support.reply", State: core.ExperimentRunning, StartedAt: &earlier}
	f.end(core.ExperimentStopped, "stopped by agent")
	wantEvents(t, f.events())
}

func TestEventsOutsideTime(t *testing.T) {
	f := newFixture(t)
	f.end(core.ExperimentStopped, "stopped by agent")
	f.row("demo", core.KindModel, "small-1", t0.Add(-time.Minute), model1, model2)
	f.row("demo", core.KindModel, "small-1", t2.Add(time.Minute), model1, model2)
	f.row("demo", core.KindOperation, "support.reply", t2.Add(2*time.Minute), opSpec(50), opSpec(0))
	f.row("demo", core.KindExperiment, "exp1", t0.Add(-time.Hour), expSpec("running", ""), expSpec("stopped", "stopped by agent"))
	f.row("other", core.KindModel, "small-1", t0.Add(time.Minute), model1, model2)
	f.row("other", core.KindExperiment, "exp1", t2, expSpec("running", ""), expSpec("stopped", "stopped by agent"))
	stop := f.row("demo", core.KindExperiment, "exp1", t2.Add(5*time.Second), expSpec("running", ""), expSpec("stopped", "stopped by agent"))
	wantEvents(t, f.events(), fmt.Sprintf("stop 2 experiment exp1 [] #%d", stop))
}

func TestEventsOrder(t *testing.T) {
	f := newFixture(t)
	late := f.row("demo", core.KindModel, "small-2", t1.Add(time.Minute), model1, model2)
	tenMin := f.row("demo", core.KindModel, "small-1", t0.Add(10*time.Minute), model1, model2)
	fiveMin := f.row("demo", core.KindModel, "small-1", t0.Add(5*time.Minute), model1, model2)
	drain := f.row("demo", core.KindOperation, "support.reply", t0.Add(10*time.Minute), opSpec(50), opSpec(0))
	wantEvents(t, f.events(),
		fmt.Sprintf("model 1 model small-1 [arm=concise] #%d", fiveMin),
		fmt.Sprintf("model 1 model small-1 [arm=default] #%d", fiveMin),
		fmt.Sprintf("model 1 model small-1 [arm=concise] #%d", tenMin),
		fmt.Sprintf("model 1 model small-1 [arm=default] #%d", tenMin),
		fmt.Sprintf("drain 1 operation support.reply [arm=concise] #%d", drain),
		fmt.Sprintf("model 2 model small-2 [arm=concise] #%d", late))

	// No phases: an empty list, not nil, with nothing read.
	if got, err := Events(context.Background(), nil, "demo", "exp1", f.spec, nil); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("Events with no phases = %v, %v; want an empty list", got, err)
	}
}

// counting counts the ListChanges calls per kind and name.
type counting struct {
	core.Store
	calls map[string]int
}

func (c *counting) ListChanges(ctx context.Context, project string, kind core.Kind, name string, beforeID int64, limit int) ([]core.Change, error) {
	c.calls[string(kind)+" "+name]++
	return c.Store.ListChanges(ctx, project, kind, name, beforeID, limit)
}

func TestEventsCap(t *testing.T) {
	f := newFixture(t)
	// 2,100 rows of small-1 in phase 1, a millisecond apart: only the newest 2,000 are read.
	if _, err := f.st.Pool().Exec(context.Background(), `INSERT INTO registry_changes
		(project, kind, name, version, before, after, reason, actor, actor_kind, created_at)
		SELECT 'demo', 'model', 'small-1', i, '{}', '{}', 'test', 'admin', 'key', $1::timestamptz + i * interval '1 millisecond'
		FROM generate_series(1, 2100) AS i`, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	// 1,200 rows of small-2 before the start and one in phase 2: one page is enough.
	if _, err := f.st.Pool().Exec(context.Background(), `INSERT INTO registry_changes
		(project, kind, name, version, before, after, reason, actor, actor_kind, created_at)
		SELECT 'demo', 'model', 'small-2', i, '{}', '{}', 'test', 'admin', 'key', $1::timestamptz + i * interval '1 millisecond'
		FROM generate_series(1, 1200) AS i`, t0.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	f.row("demo", core.KindModel, "small-2", t1.Add(time.Minute), model1, model2)

	st := &counting{Store: f.st, calls: map[string]int{}}
	got, err := events(context.Background(), st, f.snap, "exp1", f.spec, f.phases)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2*2000+1 {
		t.Fatalf("%d events, want 4001: two arms for each of the newest 2,000 small-1 rows, and the small-2 one", len(got))
	}
	if oldest := t0.Add(time.Minute + 101*time.Millisecond); !got[0].At.Equal(oldest) {
		t.Fatalf("the oldest event is at %s, want %s: the 100 oldest rows are past the cap", got[0].At, oldest)
	}
	if st.calls["model small-1"] != 4 || st.calls["model small-2"] != 1 {
		t.Fatalf("ListChanges calls %v, want 4 pages of small-1 and 1 of small-2", st.calls)
	}
}
