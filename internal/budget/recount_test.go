// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// lockedBuffer is a bytes.Buffer safe for a logger and a test to share.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

// take returns what was written and empties the buffer.
func (l *lockedBuffer) take() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.b.String()
	l.b.Reset()
	return s
}

// recountEnv is a Service on a fresh database with project demo, logging at Info into logs. Its clock
// stays at now, so the windows a test computes are the ones the jobs read, even at a month's end.
type recountEnv struct {
	st   *store.PG
	s    *Service
	logs *lockedBuffer
	now  time.Time
}

func newRecountEnv(t *testing.T) *recountEnv {
	t.Helper()
	st := testdb.Store(t)
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_demo"}
	if _, err := st.CreateProject(context.Background(), "demo", admin, "hash-demo", false); err != nil {
		t.Fatal(err)
	}
	e := &recountEnv{st: st, logs: &lockedBuffer{}, now: time.Now().UTC()}
	e.s = e.service(st)
	return e
}

// service is a Service on st, its clock at e.now, logging into e.logs.
func (e *recountEnv) service(st core.Store) *Service {
	reg := registry.New(st, time.Hour, slog.New(slog.DiscardHandler))
	return New(Options{Store: st, Registry: reg, Clock: &fakeClock{t: e.now},
		Log: slog.New(slog.NewTextHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelInfo})), Node: "n1"})
}

// put writes budget name with spec, and answers the spec with its defaults.
func (e *recountEnv) put(t *testing.T, name, spec string) core.BudgetSpec {
	t.Helper()
	in := core.PutObject{Project: "demo", Kind: core.KindBudget, Name: name, Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}
	if _, _, err := e.st.Put(context.Background(), in); err != nil {
		t.Fatalf("put budget %s: %v", name, err)
	}
	var s core.BudgetSpec
	if err := json.Unmarshal([]byte(spec), &s); err != nil {
		t.Fatal(err)
	}
	return s.Defaults()
}

// insert stores one trusted row per tenant, each costing cost, started at at.
func (e *recountEnv) insert(t *testing.T, cost float64, at time.Time, tenants ...string) {
	t.Helper()
	rows := make([]core.CallRow, len(tenants))
	for i, tenant := range tenants {
		id := core.NewID()
		rows[i] = core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: at, Operation: "support.reply", Group: "support",
			Variant: "default", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", VendorModel: "small-1", Status: "ok",
			Tenant: tenant, CostUSD: cost, CostSource: core.CostPriceTable, Trusted: true, Source: core.SourceGateway}
	}
	if _, err := e.st.InsertCalls(context.Background(), rows); err != nil {
		t.Fatal(err)
	}
}

// run runs one round of the job named name.
func (e *recountEnv) run(t *testing.T, name string) {
	t.Helper()
	for _, j := range e.s.Jobs() {
		if j.Name == name {
			if err := j.Run(context.Background(), nil); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			return
		}
	}
	t.Fatalf("no job %s", name)
}

// countedAt reads the counted_at of budget name's definition spec; nil when it has none or no row.
func (e *recountEnv) countedAt(t *testing.T, name string, spec core.BudgetSpec) *time.Time {
	t.Helper()
	for _, d := range e.mustDefs(t) {
		if d.Budget == name && d.DefHash == spec.CountHash() {
			return d.CountedAt
		}
	}
	return nil
}

func (e *recountEnv) mustDefs(t *testing.T) []core.BudgetDef {
	t.Helper()
	defs, err := e.st.BudgetDefs(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	return defs
}

// agree reads budget name in the window starting at start, wants counter and ledger equal, and returns the counter.
func (e *recountEnv) agree(t *testing.T, name string, spec core.BudgetSpec, start time.Time) float64 {
	t.Helper()
	r, err := store.ReadBudget(context.Background(), e.st, "demo", name, spec, start)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Stable || drifted(r) {
		t.Errorf("%s at %v: counter %v, ledger %v (stable %v)", name, start, r.CounterBuckets, r.LedgerBuckets, r.Stable)
	}
	return r.Counter
}

func TestRecountJobIsRegistered(t *testing.T) {
	jobs := map[string]api.Job{}
	for _, j := range New(Options{Store: &fakeStore{}}).Jobs() {
		jobs[j.Name] = j
	}
	if j, ok := jobs["budget.recount"]; !ok || j.Every != 2*time.Second || j.PerProcess {
		t.Errorf("budget.recount %+v (found %v), want every 2s in one process at a time", j, ok)
	}
	if j, ok := jobs["budget.drift"]; !ok || j.Every != 24*time.Hour || j.PerProcess {
		t.Errorf("budget.drift %+v (found %v), want every 24h in one process at a time", j, ok)
	}
}

func TestRecountJobCountsANewBudget(t *testing.T) {
	e := newRecountEnv(t)
	now := e.now
	e.insert(t, 1.5, now, "t1", "t2")
	spec := e.put(t, "b", `{"limit":10}`)
	start, _ := spec.WindowAt(now)
	if e.countedAt(t, "b", spec) != nil {
		t.Fatal("a new budget has a counted definition before any recount")
	}

	e.run(t, "budget.recount")
	first := e.countedAt(t, "b", spec)
	if first == nil {
		t.Fatal("one round left the new budget's definition uncounted")
	}
	if got := e.agree(t, "b", spec, start); got != 3 {
		t.Errorf("counter %g after the recount, want 3: the rows stored before the budget", got)
	}
	if out := e.logs.take(); !strings.Contains(out, `msg="budget recounted" project=demo budget=b def_hash=`+spec.CountHash()) {
		t.Errorf("logs:\n%s\nwant a budget recounted line", out)
	}

	e.run(t, "budget.recount")
	if again := e.countedAt(t, "b", spec); again == nil || !again.Equal(*first) {
		t.Errorf("a second round recounted: counted_at %v, was %v", again, first)
	}
	if out := e.logs.take(); out != "" {
		t.Errorf("a second round logged:\n%s", out)
	}
}

func TestRecountJobAfterAnEdit(t *testing.T) {
	e := newRecountEnv(t)
	now := e.now
	const first = `{"split_by":["tenant"],"limit":10}`
	spec := e.put(t, "b", first)
	start, _ := spec.WindowAt(now)
	e.insert(t, 1, now, "t1", "t2", "t2")
	e.run(t, "budget.recount")
	t1 := e.countedAt(t, "b", spec)
	if t1 == nil {
		t.Fatal("not counted")
	}
	e.logs.take()

	// A limit or bucket_limits edit keeps the definition and is not recounted: the same counted_at, no
	// recount logged, the same counter.
	for _, js := range []string{`{"split_by":["tenant"],"limit":20}`, `{"split_by":["tenant"],"limit":20,"bucket_limits":{"t2":50}}`} {
		if edited := e.put(t, "b", js); edited.CountHash() != spec.CountHash() {
			t.Fatalf("%s changed the def hash", js)
		}
		e.run(t, "budget.recount")
		if again := e.countedAt(t, "b", spec); again == nil || !again.Equal(*t1) {
			t.Errorf("after the edit to %s counted_at %v, want %v: it was recounted", js, again, t1)
		}
		if out := e.logs.take(); strings.Contains(out, "budget recounted") {
			t.Errorf("after the edit to %s logs:\n%s\nwant no recount", js, out)
		}
	}
	if got := e.agree(t, "b", spec, start); got != 3 {
		t.Errorf("counter %g after the limit edits, want 3", got)
	}

	// A new match is a new definition, counted; while it holds, rows the first definition never sees
	// come in; going back recounts the first definition too.
	narrow := e.put(t, "b", `{"match":{"tenant":["t1"]},"split_by":["tenant"],"limit":20}`)
	e.run(t, "budget.recount")
	if e.countedAt(t, "b", narrow) == nil {
		t.Error("the new definition was not counted")
	}
	if got := e.agree(t, "b", narrow, start); got != 1 {
		t.Errorf("counter of the narrow definition %g, want 1", got)
	}
	e.insert(t, 1, now, "t2")
	e.put(t, "b", first)
	e.run(t, "budget.recount")
	if t3 := e.countedAt(t, "b", spec); t3 == nil || !t3.After(*t1) {
		t.Errorf("going back to the first definition: counted_at %v, want after %v", t3, t1)
	}
	if got := e.agree(t, "b", spec, start); got != 4 {
		t.Errorf("counter %g after going back, want 4: the row stored in between counts", got)
	}
	if n := len(e.mustDefs(t)); n != 2 {
		t.Errorf("%d definitions, want 2", n)
	}
}

func TestRecountJobAfterDeleteAndCreate(t *testing.T) {
	e := newRecountEnv(t)
	now := e.now
	spec := e.put(t, "b", `{"limit":10}`)
	start, _ := spec.WindowAt(now)
	e.insert(t, 1, now, "t1")
	e.run(t, "budget.recount")
	if e.countedAt(t, "b", spec) == nil {
		t.Fatal("not counted")
	}

	// While the budget is deleted, rows count toward nothing; created again with the same definition, it
	// is recounted with them.
	if _, _, err := e.st.Put(context.Background(), core.PutObject{Project: "demo", Kind: core.KindBudget, Name: "b", Delete: true,
		Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	if n := len(e.mustDefs(t)); n != 0 {
		t.Errorf("%d definitions after the delete, want 0", n)
	}
	e.insert(t, 2, now, "t2")
	e.put(t, "b", `{"limit":10}`)
	e.logs.take()
	e.run(t, "budget.recount")
	if e.countedAt(t, "b", spec) == nil {
		t.Error("the budget created again was not counted")
	}
	if out := e.logs.take(); !strings.Contains(out, "budget recounted") {
		t.Errorf("logs:\n%s\nwant a budget recounted line", out)
	}
	if got := e.agree(t, "b", spec, start); got != 3 {
		t.Errorf("counter %g after creating the budget again, want 3: the row stored while it was deleted counts", got)
	}
}

func TestDriftJobFindsAndFixes(t *testing.T) {
	e := newRecountEnv(t)
	ctx := context.Background()
	now := e.now
	spec := e.put(t, "b", `{"limit":100}`)
	okSpec := e.put(t, "fine", `{"split_by":["tenant"],"limit":100}`)
	cur, _ := spec.WindowAt(now)
	prev, _ := spec.WindowAt(cur.Add(-time.Nanosecond))
	e.insert(t, 2, now, "t1", "t2")
	e.insert(t, 3, cur.Add(-time.Hour), "t1")
	e.run(t, "budget.recount")
	e.logs.take()

	// Nothing drifted: nothing is logged.
	e.run(t, "budget.drift")
	if out := e.logs.take(); out != "" {
		t.Errorf("a drift check with no drift logged:\n%s", out)
	}

	// A corrupted counter in the current window: one Warn line with both numbers, then fixed.
	if _, err := e.st.Pool().Exec(ctx, `UPDATE budget_spend SET spent = spent + 5 WHERE budget = 'b' AND window_start = $1`, cur); err != nil {
		t.Fatal(err)
	}
	e.run(t, "budget.drift")
	out := e.logs.take()
	var warns []string
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.HasPrefix(l, "time=") && strings.Contains(l, "level=WARN") {
			warns = append(warns, l)
		}
	}
	if len(warns) != 1 || !strings.Contains(warns[0], "project=demo budget=b ") || !strings.Contains(warns[0], "counter=9 ledger=4 drift=5") {
		t.Errorf("logs:\n%s\nwant one Warn line naming demo, b, counter 9 and ledger 4", out)
	}
	if strings.Contains(out, "budget=fine") || strings.Contains(out, "support.reply") {
		t.Errorf("logs name the budget with no drift, or row text:\n%s", out)
	}
	if got := e.agree(t, "b", spec, cur); got != 4 {
		t.Errorf("counter %g after the drift check, want 4", got)
	}
	e.agree(t, "fine", okSpec, cur)

	// The last closed window is checked too.
	corruptPrev := func() {
		t.Helper()
		if _, err := e.st.Pool().Exec(ctx, `UPDATE budget_spend SET spent = 1 WHERE budget = 'b' AND window_start = $1`, prev); err != nil {
			t.Fatal(err)
		}
	}
	// Counted under this definition since before it ended, it drifted: Warn.
	if _, err := e.st.Pool().Exec(ctx, `UPDATE budget_defs SET created_at = $1 WHERE budget = 'b'`, prev); err != nil {
		t.Fatal(err)
	}
	corruptPrev()
	e.run(t, "budget.drift")
	if out := e.logs.take(); strings.Count(out, "level=WARN") != 1 || !strings.Contains(out, "counter=1 ledger=3") {
		t.Errorf("logs:\n%s\nwant one Warn line for the last closed window", out)
	}
	if got := e.agree(t, "b", spec, prev); got != 3 {
		t.Errorf("last window's counter %g after the drift check, want 3", got)
	}
	// First seen after it ended, it was never counted under this definition: filled, at Info.
	if _, err := e.st.Pool().Exec(ctx, `UPDATE budget_defs SET created_at = now() WHERE budget = 'b'`); err != nil {
		t.Fatal(err)
	}
	corruptPrev()
	e.run(t, "budget.drift")
	if out := e.logs.take(); strings.Contains(out, "level=WARN") || !strings.Contains(out, "budget window filled from the ledger") {
		t.Errorf("logs:\n%s\nwant one Info line and no Warn", out)
	}
	if got := e.agree(t, "b", spec, prev); got != 3 {
		t.Errorf("last window's counter %g after the fill, want 3", got)
	}

	// A limit edit keeps the definition, and the recount job owes it nothing: the drift check still checks it.
	e.put(t, "b", `{"limit":200}`)
	corruptPrev()
	e.run(t, "budget.drift")
	if out := e.logs.take(); !strings.Contains(out, "budget window filled from the ledger") {
		t.Errorf("logs:\n%s\nwant the drift check to fix the window after a limit edit", out)
	}
	if got := e.agree(t, "b", spec, prev); got != 3 {
		t.Errorf("last window's counter %g after a limit edit and the drift check, want 3", got)
	}

	// A definition the recount job has not counted is left to it.
	if _, err := e.st.Pool().Exec(ctx, `UPDATE budget_defs SET counted_at = NULL WHERE budget = 'b'`); err != nil {
		t.Fatal(err)
	}
	corruptPrev()
	e.run(t, "budget.drift")
	if out := e.logs.take(); out != "" {
		t.Errorf("a drift check of a definition being counted logged:\n%s", out)
	}
	if r, err := store.ReadBudget(ctx, e.st, "demo", "b", spec, prev); err != nil || math.Abs(r.Counter-1) > 1e-9 {
		t.Errorf("a definition being counted was recounted: %+v %v", r, err)
	}
}

// movingStore is the store with a counter that reads one more at each read, as when ledger batches keep
// coming between the reads.
type movingStore struct {
	*store.PG
	reads float64
}

func (m *movingStore) BudgetState(ctx context.Context, project string, keys []core.BudgetKey) ([]core.BudgetCount, uint64, error) {
	counts, seq, err := m.PG.BudgetState(ctx, project, keys)
	m.reads++
	for i := range counts {
		counts[i].Buckets = map[string]float64{"": m.reads}
	}
	return counts, seq, err
}

func TestDriftJobSkipsAMovingCounter(t *testing.T) {
	e := newRecountEnv(t)
	spec := e.put(t, "b", `{"limit":100}`)
	e.insert(t, 2, e.now, "t1")
	e.run(t, "budget.recount")
	counted := e.countedAt(t, "b", spec)
	e.logs.take()

	// Neither window gives a stable reading: each is skipped with one Info line, and nothing is recounted.
	e.s = e.service(&movingStore{PG: e.st})
	e.run(t, "budget.drift")
	out := e.logs.take()
	if strings.Count(out, `msg="budget drift check skipped: the counter moved while it was read" project=demo budget=b `) != 2 ||
		strings.Contains(out, "level=WARN") {
		t.Errorf("logs:\n%s\nwant one Info line per window and no Warn", out)
	}
	if again := e.countedAt(t, "b", spec); counted == nil || again == nil || !again.Equal(*counted) {
		t.Errorf("counted_at %v, was %v: a reading that never settled was recounted", again, counted)
	}
}

// panicStore lists two projects; listing p1's objects panics.
type panicStore struct {
	fakeStore
	listErr error
	listed  []string
}

func (p *panicStore) ListProjects(ctx context.Context) ([]string, error) {
	return []string{"p1", "p2"}, p.listErr
}

func (p *panicStore) ListObjects(ctx context.Context, project string, kind core.Kind) ([]core.Object, error) {
	if project == "p1" {
		panic("boom")
	}
	p.listed = append(p.listed, project)
	return []core.Object{{Project: project, Kind: core.KindBudget, Name: "bad", Spec: json.RawMessage(`{"limit":0}`)}}, nil
}

func (p *panicStore) BudgetDefs(ctx context.Context, project string) ([]core.BudgetDef, error) {
	return []core.BudgetDef{}, nil
}

func TestRecountRoundsKeepGoing(t *testing.T) {
	for _, job := range []string{"budget.recount", "budget.drift"} {
		st := &panicStore{}
		logs := &lockedBuffer{}
		e := &recountEnv{s: New(Options{Store: st, Log: slog.New(slog.NewTextHandler(logs, nil))}), logs: logs}
		e.run(t, job)
		out := logs.take()
		if len(st.listed) != 1 || st.listed[0] != "p2" || !strings.Contains(out, "project=p1") || !strings.Contains(out, "panic: boom") ||
			!strings.Contains(out, "budget=bad") {
			t.Errorf("%s: listed %v, logs:\n%s\nwant p1's panic and p2's bad spec logged, and p2 read", job, st.listed, out)
		}
		st.listErr = context.DeadlineExceeded
		for _, j := range e.s.Jobs() {
			if j.Name == job {
				if err := j.Run(context.Background(), nil); err == nil {
					t.Errorf("%s: a round whose projects cannot be listed answered nil", job)
				}
			}
		}
	}
}
