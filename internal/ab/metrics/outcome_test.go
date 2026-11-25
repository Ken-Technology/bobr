// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package metrics_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/ab/metrics"
	"github.com/Ken-Technology/bobr/internal/ab/phase"
	"github.com/Ken-Technology/bobr/internal/ab/report"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/store"
)

// ocStore is a store whose OutcomeSums answers rows (or err) when fake is set, and the wrapped store's
// otherwise. It records what it was asked.
type ocStore struct {
	core.Store
	fake  bool
	rows  []core.UnitOutcome
	err   error
	asked []ocAsk
}

type ocAsk struct {
	project, name string
	q             core.SumsQuery
}

func (s *ocStore) OutcomeSums(ctx context.Context, project string, q core.SumsQuery, name string) ([]core.UnitOutcome, error) {
	s.asked = append(s.asked, ocAsk{project: project, name: name, q: q})
	if s.err != nil {
		return nil, s.err
	}
	if s.fake {
		return s.rows, nil
	}
	return s.Store.OutcomeSums(ctx, project, q, name)
}

// ocUnitMetric looks name up in the registry and answers it as a unit metric.
func ocUnitMetric(t *testing.T, name string) ab.UnitMetric {
	t.Helper()
	m, ok := metrics.Default.Lookup(name)
	if !ok {
		t.Fatalf("%s is not registered", name)
	}
	um, ok := m.(ab.UnitMetric)
	if !ok {
		t.Fatalf("%s is a %T, want a unit metric", name, m)
	}
	return um
}

func TestOutcomeMetricNames(t *testing.T) {
	for _, name := range []string{"outcome:reply", "outcome_value:reply", "outcome:deal.won", "outcome_value:deal_size"} {
		m := ocUnitMetric(t, name)
		if m.Name() != name || m.Better() != core.BetterHigher || m.Descriptive() {
			t.Errorf("%s = name %s, better %s, descriptive %v; want its own name, higher, deciding", name, m.Name(), m.Better(), m.Descriptive())
		}
		if !core.ValidMetricName(name) {
			t.Errorf("the experiment spec refuses %s", name)
		}
	}
	for _, name := range []string{"outcome:", "outcome_value:", "outcome:Reply", "outcome:a b", "outcome", "outcomes:reply"} {
		if m, ok := metrics.Default.Lookup(name); ok {
			t.Errorf("%q found as %s, want not found", name, m.Name())
		}
	}
	for _, c := range metrics.Default.Calls() {
		if c.Name() == "outcome:reply" {
			t.Error("Calls lists an outcome metric")
		}
	}
}

// TestOutcomeMetricQuery: the metric asks the store with the report's query unchanged and the outcome's name.
func TestOutcomeMetricQuery(t *testing.T) {
	since := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	q := core.SumsQuery{Experiment: "draft-concise", Unit: core.UnitTenant, Since: since, Until: since.Add(time.Hour),
		Window: 3 * time.Hour, Now: since.Add(2 * time.Hour), Metrics: []core.MetricPair{{Name: "cost_per_call"}}}
	for metric, outcome := range map[string]string{"outcome:reply": "reply", "outcome_value:deal": "deal"} {
		st := &ocStore{fake: true}
		if _, err := ocUnitMetric(t, metric).UnitValues(context.Background(), st, "demo", q); err != nil {
			t.Fatal(err)
		}
		if len(st.asked) != 1 {
			t.Fatalf("%s asked the store %d times, want once", metric, len(st.asked))
		}
		if a := st.asked[0]; a.project != "demo" || a.name != outcome || a.q.Experiment != q.Experiment || a.q.Unit != q.Unit ||
			!a.q.Since.Equal(q.Since) || !a.q.Until.Equal(q.Until) || a.q.Window != q.Window || !a.q.Now.Equal(q.Now) {
			t.Errorf("%s asked %+v, want project demo, outcome %s and %+v", metric, a, outcome, q)
		}
	}
}

// TestOutcomeMetricValues: every unit is answered with Y 1 and its matured flag; X is 1 or 0 for outcome: and
// the sum of values for outcome_value:. The note counts matured units per arm, by arm name.
func TestOutcomeMetricValues(t *testing.T) {
	st := &ocStore{fake: true, rows: []core.UnitOutcome{
		{Unit: "u1", Variant: "default", Has: true, Value: 3, Matured: true},
		{Unit: "u2", Variant: "default", Matured: true},
		{Unit: "u3", Variant: "default", Has: true, Value: 2.5},
		{Unit: "u4", Variant: "concise", Has: true, Value: 1, Matured: true},
	}}
	want := map[string][]ab.UnitValue{
		"outcome:deal": {
			{Unit: "u1", Variant: "default", X: 1, Y: 1, Matured: true}, {Unit: "u2", Variant: "default", X: 0, Y: 1, Matured: true},
			{Unit: "u3", Variant: "default", X: 1, Y: 1}, {Unit: "u4", Variant: "concise", X: 1, Y: 1, Matured: true},
		},
		"outcome_value:deal": {
			{Unit: "u1", Variant: "default", X: 3, Y: 1, Matured: true}, {Unit: "u2", Variant: "default", X: 0, Y: 1, Matured: true},
			{Unit: "u3", Variant: "default", X: 2.5, Y: 1}, {Unit: "u4", Variant: "concise", X: 1, Y: 1, Matured: true},
		},
	}
	for metric, values := range want {
		res, err := ocUnitMetric(t, metric).UnitValues(context.Background(), st, "demo", core.SumsQuery{})
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(res.Values) != fmt.Sprint(values) || res.Advisory || res.Note != "matured units concise 1 of 1, default 2 of 3" {
			t.Errorf("%s = %+v, want %+v, not advisory, note matured units concise 1 of 1, default 2 of 3", metric, res, values)
		}
	}
}

// TestOutcomeMetricErrors: a store that has not built outcome sums means no units; any other error is returned.
func TestOutcomeMetricErrors(t *testing.T) {
	m := ocUnitMetric(t, "outcome:reply")
	res, err := m.UnitValues(context.Background(), &ocStore{err: store.ErrNotBuilt}, "demo", core.SumsQuery{})
	if err != nil || len(res.Values) != 0 || res.Note != "matured units 0 of 0" {
		t.Errorf("not built: %+v, %v; want no units, note matured units 0 of 0", res, err)
	}
	if _, err := m.UnitValues(context.Background(), &ocStore{err: core.ErrReportTimeout}, "demo", core.SumsQuery{}); !errors.Is(err, core.ErrReportTimeout) {
		t.Errorf("a timeout: %v, want it returned", err)
	}
}

// ocDemo is bobr with operation support.draft (variants default and concise) and the experiment draft-concise
// running at 50/50 on spec, whose units u0001 to u2000 were called once each from the phase's start: 1,010
// units draw default and 990 concise.
type ocDemo struct {
	t     *testing.T
	srv   *servertest.Server
	st    *ocStore // the server's store, with OutcomeSums to fake or pass through
	start time.Time
	calls []core.CallRow
}

func newOCDemo(t *testing.T, spec string) *ocDemo {
	t.Helper()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	d := &ocDemo{t: t, srv: srv, st: &ocStore{Store: srv.Parts.Store}}
	var running map[string]any
	if err := json.Unmarshal([]byte(spec), &running); err != nil {
		t.Fatal(err)
	}
	running["state"], running["started_at"] = core.ExperimentRunning, time.Now().UTC()
	runningSpec, _ := json.Marshal(running)
	d.write(d.put(core.KindOperation, "support.draft", ocOperation(100, 0)), d.put(core.KindExperiment, "draft-concise", spec))
	d.start = d.write(d.put(core.KindOperation, "support.draft", ocOperation(50, 50)),
		d.put(core.KindExperiment, "draft-concise", string(runningSpec))).CreatedAt

	vs := []core.Variant{{Name: "default", Weight: 50}, {Name: "concise", Weight: 50}}
	for i := 1; i <= 2000; i++ {
		unit := fmt.Sprintf("u%04d", i)
		id := core.NewID()
		d.calls = append(d.calls, core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo",
			StartedAt: d.start.Add(time.Duration(i) * time.Microsecond), Operation: "support.draft", Group: "support",
			Variant: registry.PickVariant("draft-concise", vs, unit).Name, Type: core.TypeChat, Model: "small-1",
			Vendor: "fake-a", VendorModel: "a-small", Status: "ok", CostSource: core.CostPriceTable, CacheStatus: core.CacheOff,
			UnitKey: unit, Trusted: true, Source: "gateway", Experiment: "draft-concise"})
	}
	if n, err := srv.Store.InsertCalls(context.Background(), d.calls); err != nil || n != 2000 {
		t.Fatalf("insert 2000 calls: %d, %v", n, err)
	}
	return d
}

func ocOperation(def, concise int) string {
	return fmt.Sprintf(`{"group":"support","type":"chat","settings":{"model":"small-1"},"variants":[`+
		`{"name":"default","weight":%d},{"name":"concise","weight":%d,"settings":{"max_tokens":256}}]}`, def, concise)
}

func (d *ocDemo) put(kind core.Kind, name, spec string) core.PutObject {
	return core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}
}

// write writes puts in one transaction marked as a state change and returns the last change.
func (d *ocDemo) write(puts ...core.PutObject) core.Change {
	d.t.Helper()
	_, changes, err := d.srv.Parts.Store.PutMany(ab.StateChange(context.Background()), puts)
	if err != nil || len(changes) != len(puts) {
		d.t.Fatalf("put many: %d changes, %v", len(changes), err)
	}
	return changes[len(changes)-1]
}

// report computes the current phase's report at now.
func (d *ocDemo) report(now time.Time) *core.Report {
	d.t.Helper()
	ctx := context.Background()
	snap, err := d.srv.Store.LoadSnapshot(ctx, "demo")
	if err != nil {
		d.t.Fatal(err)
	}
	env := report.Env{Store: d.st, Phases: phase.New(d.st), Metrics: metrics.Default, Now: func() time.Time { return now }}
	r, err := report.Compute(ctx, env, snap, "draft-concise", 0)
	if err != nil {
		d.t.Fatalf("compute: %v", err)
	}
	return r
}

// ocMetric is metric name of r, with its arms by variant.
func ocMetric(t *testing.T, r *core.Report, name string) (core.MetricResult, map[string]core.ArmValue) {
	t.Helper()
	for _, m := range r.Metrics {
		if m.Metric == name {
			arms := map[string]core.ArmValue{}
			for _, a := range m.Arms {
				arms[a.Variant] = a
			}
			return m, arms
		}
	}
	t.Fatalf("the report has no metric %s: %+v", name, r.Metrics)
	return core.MetricResult{}, nil
}

// ocF is v to places decimals, signed; "nil" for none.
func ocF(v *float64, places int) string {
	if v == nil {
		return "nil"
	}
	s := strconv.FormatFloat(*v, 'f', places, 64)
	if *v >= 0 {
		s = "+" + s
	}
	return s
}

// ocRows is def units in default of which the first defHas had the outcome, and con units in concise of
// which the first conHas did, each matured when matured says so.
func ocRows(def, defHas, con, conHas int, matured func(arm string, i int) bool) []core.UnitOutcome {
	var rows []core.UnitOutcome
	for _, a := range []struct {
		arm    string
		n, has int
	}{{"default", def, defHas}, {"concise", con, conHas}} {
		for i := range a.n {
			rows = append(rows, core.UnitOutcome{Unit: fmt.Sprintf("%s-%04d", a.arm, i), Variant: a.arm,
				Has: i < a.has, Value: float64(btoi(i < a.has)), Matured: matured(a.arm, i)})
		}
	}
	return rows
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// wantStep8 checks outcome:reply against the acceptance numbers (spec section 17, step 8): 0.2030 of 1,010
// units in default, 0.3404 of 990 in concise, change +0.1374 in [+0.076, +0.199], better.
func wantStep8(t *testing.T, r *core.Report) {
	t.Helper()
	m, arms := ocMetric(t, r, "outcome:reply")
	def, con := arms["default"], arms["concise"]
	if m.Better != core.BetterHigher || m.Role != core.MetricDecides || def.N != 1010 || con.N != 990 ||
		ocF(def.Value, 4) != "+0.2030" || ocF(con.Value, 4) != "+0.3404" {
		t.Fatalf("outcome:reply = %+v, want default 0.2030 of 1010 and concise 0.3404 of 990, higher, deciding", m)
	}
	if m.Note != "matured units concise 990 of 990, default 1010 of 1010" {
		t.Errorf("note %q", m.Note)
	}
	if len(m.Comparisons) != 1 {
		t.Fatalf("comparisons %+v, want concise against default", m.Comparisons)
	}
	c := m.Comparisons[0]
	if c.Variant != "concise" || ocF(c.Change, 4) != "+0.1374" || c.Low == nil || c.High == nil ||
		math.Abs(*c.Low-0.076) > 0.002 || math.Abs(*c.High-0.199) > 0.002 || c.Alpha != 0.05 || c.Verdict != core.VerdictBetter {
		t.Fatalf("concise = change %s [%s, %s], alpha %v, %s; want +0.1374 [+0.076, +0.199], better",
			ocF(c.Change, 4), ocF(c.Low, 4), ocF(c.High, 4), c.Alpha, c.Verdict)
	}
	t.Logf("outcome:reply: default %s (n %d), concise %s (n %d), change %s [%s, %s], %s",
		ocF(def.Value, 4), def.N, ocF(con.Value, 4), con.N, ocF(c.Change, 4), ocF(c.Low, 4), ocF(c.High, 4), c.Verdict)
}

// The specs of the demos: outcome:reply decides, or watches with cost_per_call deciding as in step 8.
const (
	ocReplyDecides = `{"operation":"support.draft","primary":{"metric":"outcome:reply"},"metrics":["outcome_value:deal"],"outcome_window_seconds":60}`
	ocStep8        = `{"operation":"support.draft","primary":{"metric":"cost_per_call"},"metrics":["outcome:reply"],"outcome_window_seconds":60}`
)

// TestOutcomeMetricAcceptanceNumbers: per-unit data with the step 8 counts give the step 8 numbers through
// the report, and outcome:reply as the primary metric makes concise the winner.
func TestOutcomeMetricAcceptanceNumbers(t *testing.T) {
	d := newOCDemo(t, ocReplyDecides)
	d.st.fake, d.st.rows = true, ocRows(1010, 205, 990, 337, func(string, int) bool { return true })
	r := d.report(time.Now())
	wantStep8(t, r)
	if v := r.Verdict; v.Status != core.StatusBetter || v.Winner != "concise" || !v.Decided {
		t.Errorf("verdict %+v, want better, winner concise", v)
	}
}

// TestOutcomeMetricOnlyMatured: units whose window has not passed count nowhere, and with none matured the
// metric has no value and no interval, never a zero-width one.
func TestOutcomeMetricOnlyMatured(t *testing.T) {
	d := newOCDemo(t, ocReplyDecides)
	d.st.fake, d.st.rows = true, ocRows(1010, 205, 990, 337, func(string, int) bool { return false })
	r := d.report(time.Now())
	m, arms := ocMetric(t, r, "outcome:reply")
	if m.Note != "matured units concise 0 of 990, default 0 of 1010" {
		t.Errorf("note %q", m.Note)
	}
	for _, a := range []string{"default", "concise"} {
		if v := arms[a]; v.N != 0 || v.Value != nil || v.Low != nil || v.High != nil {
			t.Errorf("%s = %+v, want n 0 with no value and no interval", a, v)
		}
	}
	if len(m.Comparisons) != 1 || m.Comparisons[0].Change != nil || m.Comparisons[0].Low != nil ||
		m.Comparisons[0].Verdict != core.VerdictUndecided {
		t.Errorf("comparisons %+v, want concise undecided with no interval", m.Comparisons)
	}
	if r.Verdict.Status != core.StatusUndecided || r.Verdict.Decided {
		t.Errorf("verdict %+v, want undecided", r.Verdict)
	}

	// Every other unit matured: only those count. default: 505 matured, 101 with the outcome (every tenth);
	// concise: 495 matured, 165 with it (every sixth).
	d.st.rows = nil
	for _, a := range []struct {
		arm      string
		n, every int
	}{{"default", 1010, 5}, {"concise", 990, 3}} {
		for i := range a.n {
			d.st.rows = append(d.st.rows, core.UnitOutcome{Unit: fmt.Sprintf("%s-%04d", a.arm, i), Variant: a.arm,
				Has: i%a.every == 0, Matured: i%2 == 0})
		}
	}
	m, arms = ocMetric(t, d.report(time.Now()), "outcome:reply")
	if def, con := arms["default"], arms["concise"]; def.N != 505 || ocF(def.Value, 4) != "+0.2000" || def.Low == nil ||
		con.N != 495 || ocF(con.Value, 4) != "+0.3333" || con.Low == nil {
		t.Errorf("half matured: default %+v, concise %+v; want 101 of 505 and 165 of 495", def, con)
	}
	if m.Note != "matured units concise 495 of 990, default 505 of 1010" {
		t.Errorf("half matured: note %q", m.Note)
	}
}

// TestOutcomeValueMetric: outcome_value:deal is the mean of the values per matured unit, a unit with no
// outcome counting 0.
func TestOutcomeValueMetric(t *testing.T) {
	d := newOCDemo(t, ocReplyDecides)
	d.st.fake, d.st.rows = true, []core.UnitOutcome{
		{Unit: "a1", Variant: "default", Has: true, Value: 3, Matured: true},
		{Unit: "a2", Variant: "default", Matured: true},
		{Unit: "a3", Variant: "default", Has: true, Value: 5, Matured: true},
		{Unit: "a4", Variant: "default", Matured: true},
		{Unit: "a5", Variant: "default", Has: true, Value: 100}, // not matured
		{Unit: "b1", Variant: "concise", Has: true, Value: 1, Matured: true},
		{Unit: "b2", Variant: "concise", Has: true, Value: 2, Matured: true},
		{Unit: "b3", Variant: "concise", Matured: true},
	}
	m, arms := ocMetric(t, d.report(time.Now()), "outcome_value:deal")
	if def, con := arms["default"], arms["concise"]; def.N != 4 || ocF(def.Value, 4) != "+2.0000" || con.N != 3 || ocF(con.Value, 4) != "+1.0000" {
		t.Errorf("outcome_value:deal: default %+v, concise %+v; want 2 over 4 units and 1 over 3", def, con)
	}
	if m.Better != core.BetterHigher || m.Role != core.MetricDecides || m.Note != "matured units concise 3 of 3, default 4 of 5" {
		t.Errorf("outcome_value:deal = %+v", m)
	}
	if len(d.st.asked) != 2 || d.st.asked[0].name != "reply" || d.st.asked[1].name != "deal" {
		t.Errorf("the store was asked %+v, want reply then deal", d.st.asked)
	}
}

// TestOutcomeMetricStep8: the acceptance step from the ledger and outcome rows. Outcome reply comes one second
// after the call of each default unit whose number divides by 5 and each concise unit whose number divides by
// 3, as an outcome posted by call id is stored (with the call's unit). Right away nothing has matured; 60
// seconds after the last call, the step 8 numbers.
func TestOutcomeMetricStep8(t *testing.T) {
	d := newOCDemo(t, ocStep8)
	ctx := context.Background()
	counts := map[string]int{}
	for _, c := range d.calls {
		n, _ := strconv.Atoi(c.UnitKey[1:])
		if every := map[string]int{"default": 5, "concise": 3}[c.Variant]; n%every != 0 {
			continue
		}
		counts[c.Variant]++
		if _, err := d.srv.Store.Pool().Exec(ctx, `INSERT INTO ab_outcomes (id, project, name, unit_key, call_id, value, occurred_at)
			VALUES ($1, 'demo', 'reply', $2, $3, 1, $4)`, core.NewID(), c.UnitKey, c.CallID, c.StartedAt.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if counts["default"] != 205 || counts["concise"] != 337 {
		t.Fatalf("outcomes %v, want 205 in default and 337 in concise", counts)
	}

	// Right away: a second after the last call, however long the setup took.
	last := d.calls[len(d.calls)-1].StartedAt
	r := d.report(last.Add(time.Second))
	m, arms := ocMetric(t, r, "outcome:reply")
	if m.Note != "matured units concise 0 of 990, default 0 of 1010" || arms["default"].N != 0 || arms["concise"].N != 0 ||
		arms["default"].Value != nil || m.Comparisons[0].Low != nil {
		t.Fatalf("right away: outcome:reply = %+v, want matured units 0 and no interval", m)
	}

	r = d.report(last.Add(time.Minute))
	wantStep8(t, r)
	if a := d.st.asked[len(d.st.asked)-1]; a.name != "reply" || a.q.Unit != core.UnitUnit || a.q.Window != time.Minute ||
		!a.q.Since.Equal(d.start) || !a.q.Now.Equal(last.Add(time.Minute)) {
		t.Errorf("the store was asked %+v, want reply by unit, window 60 s, from the phase's start, at the report's time", a)
	}
}
