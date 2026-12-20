// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package report_test

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"reflect"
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
)

// demoDraft is the acceptance demo's experiment: cost per call decides, error rate guards.
const demoDraft = `{"operation":"support.draft","primary":{"metric":"cost_per_call"},"guardrails":[{"metric":"error_rate","max_worse":0.02}]}`

// demo is bobr with operation support.draft (default on small-1, concise with max_tokens 256) and a draft experiment.
type demo struct {
	t   *testing.T
	srv *servertest.Server
}

func newDemo(t *testing.T, experiment string) demo {
	t.Helper()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	d := demo{t: t, srv: srv}
	d.write(d.put(core.KindOperation, "support.draft", operation(100, 0)))
	d.write(d.put(core.KindExperiment, "draft-concise", experiment))
	return d
}

func operation(def, concise int) string {
	return fmt.Sprintf(`{"group":"support","type":"chat","settings":{"model":"small-1"},"variants":[`+
		`{"name":"default","weight":%d},{"name":"concise","weight":%d,"settings":{"max_tokens":256}}]}`, def, concise)
}

func (d demo) put(kind core.Kind, name, spec string) core.PutObject {
	return core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}
}

// write writes puts in one transaction marked as a state change and returns the last change.
func (d demo) write(puts ...core.PutObject) core.Change {
	d.t.Helper()
	_, changes, err := d.srv.Parts.Store.PutMany(ab.StateChange(context.Background()), puts)
	if err != nil || len(changes) != len(puts) {
		d.t.Fatalf("put many: %d changes, %v", len(changes), err)
	}
	return changes[len(changes)-1]
}

// start sets the weights and starts the experiment (whose spec is experiment, now running) in one write.
// Phase 1 starts at the returned change.
func (d demo) start(experiment string, def, concise int) core.Change {
	var spec map[string]any
	if err := json.Unmarshal([]byte(experiment), &spec); err != nil {
		d.t.Fatal(err)
	}
	spec["state"], spec["started_at"] = core.ExperimentRunning, time.Now().UTC()
	running, _ := json.Marshal(spec)
	return d.write(d.put(core.KindOperation, "support.draft", operation(def, concise)), d.put(core.KindExperiment, "draft-concise", string(running)))
}

// demoCost is what the fake vendor's call for unit costs in arm: h is the first 4 bytes of SHA-256 of
// "Draft for <unit>", big-endian.
func demoCost(arm, unit string) float64 {
	sum := sha256.Sum256([]byte("Draft for " + unit))
	h := binary.BigEndian.Uint32(sum[:4])
	if arm == "default" {
		return 400*3e-6 + float64(150+h%100)*15e-6
	}
	return 400*0.5e-6 + float64(60+h%40)*2e-6
}

// row is one call of unit in arm, as the gateway writes it: 300 ms in default, 100 ms in concise.
func row(arm, unit string, at time.Time) core.CallRow {
	id := core.NewID()
	latency := int64(300)
	if arm == "concise" {
		latency = 100
	}
	return core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: at, Operation: "support.draft", Group: "support",
		Variant: arm, Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", VendorModel: "a-small", Status: "ok",
		CostUSD: demoCost(arm, unit), CostSource: core.CostPriceTable, LatencyMS: latency, CacheStatus: core.CacheOff,
		UnitKey: unit, Trusted: true, Source: "gateway", Experiment: "draft-concise"}
}

// calls writes one call for each unit u<from> to u<to> that keep picks, in the arm the experiment draws at
// weights def and concise, the i-th at from plus i microseconds. It returns the time of the last.
func (d demo) calls(from, to, def, concise int, at time.Time, keep func(arm string) bool) time.Time {
	d.t.Helper()
	vs := []core.Variant{{Name: "default", Weight: def}, {Name: "concise", Weight: concise}}
	var rows []core.CallRow
	last := at
	for i := from; i <= to; i++ {
		unit := fmt.Sprintf("u%04d", i)
		arm := registry.PickVariant("draft-concise", vs, unit).Name
		if keep != nil && !keep(arm) {
			continue
		}
		last = at.Add(time.Duration(i) * time.Microsecond)
		rows = append(rows, row(arm, unit, last))
	}
	if n, err := d.srv.Store.InsertCalls(context.Background(), rows); err != nil || n != int64(len(rows)) {
		d.t.Fatalf("insert %d rows: %d, %v", len(rows), n, err)
	}
	return last
}

func (d demo) report(set *ab.MetricSet, n int) *core.Report {
	d.t.Helper()
	ctx := context.Background()
	snap, err := d.srv.Store.LoadSnapshot(ctx, "demo")
	if err != nil {
		d.t.Fatal(err)
	}
	st := d.srv.Parts.Store
	r, err := report.Compute(ctx, report.Env{Store: st, Phases: phase.New(st), Metrics: set, Now: time.Now}, snap, "draft-concise", n)
	if err != nil {
		d.t.Fatalf("compute phase %d: %v", n, err)
	}
	return r
}

func metricOf(t *testing.T, r *core.Report, name string) core.MetricResult {
	t.Helper()
	for _, m := range r.Metrics {
		if m.Metric == name {
			return m
		}
	}
	t.Fatalf("the report has no metric %s: %+v", name, r.Metrics)
	return core.MetricResult{}
}

func armOf(t *testing.T, m core.MetricResult, variant string) core.ArmValue {
	t.Helper()
	for _, a := range m.Arms {
		if a.Variant == variant {
			return a
		}
	}
	t.Fatalf("metric %s has no arm %s: %+v", m.Metric, variant, m.Arms)
	return core.ArmValue{}
}

// digits is v with n significant digits; "nil" for none.
func digits(v *float64, n int) string {
	if v == nil {
		return "nil"
	}
	return strconv.FormatFloat(*v, 'g', n, 64)
}

// wantUnits checks the arms' order (control first) and units.
func wantUnits(t *testing.T, r *core.Report, def, concise int64) {
	t.Helper()
	if len(r.Arms) != 2 || r.Arms[0].Variant != "default" || !r.Arms[0].Control || r.Arms[1].Variant != "concise" ||
		r.Arms[0].Units != def || r.Arms[1].Units != concise || r.Arms[0].Calls != def || r.Arms[1].Calls != concise {
		t.Fatalf("phase %d arms = %+v, want default %d units then concise %d", r.Phase, r.Arms, def, concise)
	}
}

// wantCost checks cost_per_call per arm to seven significant digits.
func wantCost(t *testing.T, r *core.Report, def, concise string) {
	t.Helper()
	m := metricOf(t, r, "cost_per_call")
	if got := digits(armOf(t, m, "default").Value, 7); got != def {
		t.Errorf("phase %d cost_per_call default = %s, want %s", r.Phase, got, def)
	}
	if got := digits(armOf(t, m, "concise").Value, 7); got != concise {
		t.Errorf("phase %d cost_per_call concise = %s, want %s", r.Phase, got, concise)
	}
}

// demoPhase1 starts the demo at 90/10 and calls once for each of u0001 to u2000.
func demoPhase1(t *testing.T) (demo, core.Change, time.Time) {
	d := newDemo(t, demoDraft)
	start := d.start(demoDraft, 90, 10)
	last := d.calls(1, 2000, 90, 10, start.CreatedAt, nil)
	return d, start, last
}

func TestReportDemoPhase1(t *testing.T) {
	d, start, _ := demoPhase1(t)
	r := d.report(metrics.Default, 0)
	if r.Phase != 1 || r.Phases != 1 || !r.Start.Equal(start.CreatedAt) || r.End != nil || r.State != core.ExperimentRunning ||
		r.Mode != core.ExperimentModeSequential || r.Alpha != 0.05 || r.Control != "default" || r.Unit != core.UnitUnit ||
		r.Project != "demo" || r.Operation != "support.draft" || r.NoControl || r.NotInForce {
		t.Fatalf("report header = %+v", r)
	}
	wantUnits(t, r, 1791, 209)
	sc := r.SplitCheck
	if sc.Status != core.SplitOK || digits(sc.Evidence, 4) != "0.2626" || sc.Crossovers != 0 || sc.LeakUnits != 0 ||
		sc.Units["default"] != 1791 || sc.Expected["default"] != 0.9 || sc.Expected["concise"] != 0.1 {
		t.Fatalf("split check = %+v (evidence %s), want ok with evidence 0.2626", sc, digits(sc.Evidence, 4))
	}
	// The acceptance numbers: 0.0042248 and 0.00035946.
	wantCost(t, r, "0.004224799", "0.0003594641")
	if m := metricOf(t, r, "cost_per_call"); digits(armOf(t, m, "default").Value, 5) != "0.0042248" ||
		digits(armOf(t, m, "concise").Value, 5) != "0.00035946" {
		t.Errorf("cost_per_call = %+v", m.Arms)
	}

	// error_rate guards: 0 in both arms, so the guardrail is not broken. TestReportPercentiles covers a guardrail
	// on a metric that is not built yet.
	if m := metricOf(t, r, "error_rate"); m.Note != "" || len(m.Arms) != 2 || m.Role != core.MetricDecides ||
		digits(armOf(t, m, "default").Value, 3) != "0" || digits(armOf(t, m, "concise").Value, 3) != "0" {
		t.Errorf("error_rate = %+v, want 0 in both arms", m)
	}
	if len(r.Guardrails) != 1 || r.Guardrails[0].Variant != "concise" || r.Guardrails[0].Broken || r.Guardrails[0].Bound == nil {
		t.Errorf("guardrails = %+v, want error_rate on concise, with a bound, not broken", r.Guardrails)
	}
	if len(r.Metrics) < 2 || r.Metrics[0].Metric != "cost_per_call" || r.Metrics[1].Metric != "error_rate" {
		t.Errorf("metrics %+v, want cost_per_call then error_rate first", r.Metrics)
	}

	// What each arm sent: every call on small-1 with no thinking level and no prompt; its models are the sums.
	for _, a := range r.Arms {
		want := []core.ArmSent{{Model: "small-1", Calls: a.Calls}}
		if !reflect.DeepEqual(a.Sent, want) || len(a.Models) != 1 || a.Models["small-1"] != a.Calls {
			t.Errorf("%s sent %+v, models %v; want %+v", a.Variant, a.Sent, a.Models, want)
		}
	}
}

func TestReportDemoPhase2(t *testing.T) {
	d, _, last := demoPhase1(t)
	ramp := d.write(d.put(core.KindOperation, "support.draft", operation(50, 50)))
	if !ramp.CreatedAt.After(last) {
		t.Fatalf("the ramp at %s is not after phase 1's last call at %s", ramp.CreatedAt, last)
	}
	d.calls(1, 2000, 50, 50, ramp.CreatedAt, nil)

	r := d.report(metrics.Default, 0)
	if r.Phase != 2 || r.Phases != 2 || !r.Start.Equal(ramp.CreatedAt) {
		t.Fatalf("phase %d of %d from %s, want phase 2 of 2 from the ramp", r.Phase, r.Phases, r.Start)
	}
	wantUnits(t, r, 1010, 990)
	if sc := r.SplitCheck; sc.Status != core.SplitOK || digits(sc.Evidence, 4) != "0.2395" {
		t.Fatalf("split check = %+v (evidence %s), want ok with evidence 0.2395", sc, digits(sc.Evidence, 4))
	}
	wantCost(t, r, "0.004217733", "0.0003587091")

	m := metricOf(t, r, "cost_per_call")
	if m.Better != core.BetterLower || m.Role != core.MetricDecides || len(m.Comparisons) != 1 {
		t.Fatalf("cost_per_call = %+v", m)
	}
	c := m.Comparisons[0]
	if c.Variant != "concise" || c.Change == nil || strconv.FormatFloat(*c.Change, 'f', 7, 64) != "-0.0038590" ||
		c.Relative == nil || strconv.FormatFloat(*c.Relative, 'f', 3, 64) != "-0.915" || c.Alpha != 0.05 {
		t.Fatalf("concise against default = %+v (change %s, relative %s), want -0.0038590 and -0.915", c, digits(c.Change, 6), digits(c.Relative, 4))
	}
	if *c.Low >= *c.Change || *c.High <= *c.Change || *c.High >= 0 || *c.RelativeHigh >= 0 || c.Verdict != core.VerdictBetter {
		t.Fatalf("concise interval [%v, %v], verdict %s: want it below 0, better", *c.Low, *c.High, c.Verdict)
	}
	t.Logf("phase 2: units %d and %d, evidence %s, cost_per_call %s and %s, change %s [%s, %s], relative %s [%s, %s], %s",
		r.Arms[0].Units, r.Arms[1].Units, digits(r.SplitCheck.Evidence, 4), digits(armOf(t, m, "default").Value, 8),
		digits(armOf(t, m, "concise").Value, 8), digits(c.Change, 8), digits(c.Low, 6), digits(c.High, 6),
		digits(c.Relative, 5), digits(c.RelativeLow, 5), digits(c.RelativeHigh, 5), c.Verdict)
	if v := r.Verdict; v.Status != core.StatusBetter || v.Winner != "concise" || !v.Decided || v.Arms["concise"] != core.VerdictBetter {
		t.Fatalf("verdict = %+v, want better, winner concise", v)
	}

	// Phase 1 still reads as it did.
	p1 := d.report(metrics.Default, 1)
	if p1.Phase != 1 || p1.End == nil || !p1.End.Equal(ramp.CreatedAt) {
		t.Fatalf("phase 1 = phase %d ending %v, want phase 1 ending at the ramp", p1.Phase, p1.End)
	}
	wantUnits(t, p1, 1791, 209)
	wantCost(t, p1, "0.004224799", "0.0003594641")

	// 184 more units in default: u2001 to u2400 that draw default.
	extra := 0
	d.calls(2001, 2400, 50, 50, ramp.CreatedAt.Add(time.Millisecond), func(arm string) bool {
		if arm != "default" {
			return false
		}
		extra++
		return true
	})
	if extra != 184 {
		t.Fatalf("%d of u2001 to u2400 draw default, want 184", extra)
	}
	r = d.report(metrics.Default, 0)
	wantUnits(t, r, 1194, 990)
	if sc := r.SplitCheck; sc.Status != core.SplitMismatch || sc.Evidence == nil || strconv.FormatFloat(*sc.Evidence, 'f', 1, 64) != "1919.5" {
		t.Fatalf("split check = %+v (evidence %s), want mismatch with evidence 1919.5", sc, digits(sc.Evidence, 6))
	}
	if v := r.Verdict; v.Status != core.StatusUntrustworthy || v.Decided || v.Winner != "" {
		t.Fatalf("verdict = %+v, want untrustworthy", v)
	}

	// A phase that does not exist.
	snap, _ := d.srv.Store.LoadSnapshot(context.Background(), "demo")
	st := d.srv.Parts.Store
	env := report.Env{Store: st, Phases: phase.New(st), Metrics: metrics.Default, Now: time.Now}
	if _, err := report.Compute(context.Background(), env, snap, "draft-concise", 3); err == nil ||
		err.Error() != "experiment draft-concise has no phase 3" {
		t.Errorf("phase 3: %v", err)
	}
	if _, err := report.Compute(context.Background(), env, snap, "nope", 0); err == nil || err.Error() != "experiment nope does not exist" {
		t.Errorf("a missing experiment: %v", err)
	}
}

// A split far off (1,000 and 1,000 units at 90/10, log BF about 984) still gives a report that can be written
// as JSON: an evidence of +Inf would make the route answer 200 with an empty body.
func TestReportStrongMismatch(t *testing.T) {
	d := newDemo(t, demoDraft)
	start := d.start(demoDraft, 90, 10)
	kept := map[string]int{}
	d.calls(1, 15000, 90, 10, start.CreatedAt, func(arm string) bool {
		if kept[arm] == 1000 {
			return false
		}
		kept[arm]++
		return true
	})
	r := d.report(metrics.Default, 0)
	wantUnits(t, r, 1000, 1000)
	if sc := r.SplitCheck; sc.Status != core.SplitMismatch || sc.Evidence == nil || *sc.Evidence < 1000 {
		t.Fatalf("split check = %+v (evidence %s), want mismatch", sc, digits(sc.Evidence, 4))
	}
	if r.Verdict.Status != core.StatusUntrustworthy {
		t.Errorf("verdict = %+v, want untrustworthy", r.Verdict)
	}
	if _, err := json.Marshal(r); err != nil {
		t.Fatalf("the report cannot be written as JSON: %v", err)
	}
}

// unitMetric is a test unit metric that answers res and records the query it was asked.
type unitMetric struct {
	res ab.UnitResult
	got *core.SumsQuery
}

func (u *unitMetric) Name() string      { return "outcome:reply" }
func (u *unitMetric) Better() string    { return core.BetterHigher }
func (u *unitMetric) Descriptive() bool { return false }
func (u *unitMetric) UnitValues(_ context.Context, _ core.Store, project string, q core.SumsQuery) (ab.UnitResult, error) {
	if project != "demo" {
		return ab.UnitResult{}, fmt.Errorf("project %s", project)
	}
	u.got = &q
	return u.res, nil
}

func TestReportUnitMetricJoin(t *testing.T) {
	spec := `{"operation":"support.draft","primary":{"metric":"cost_per_call"},"metrics":["outcome:reply"]}`
	d := newDemo(t, spec)
	start := d.start(spec, 50, 50)
	d.calls(1, 12, 50, 50, start.CreatedAt, nil)

	um := &unitMetric{res: ab.UnitResult{Advisory: true, Note: "matured units 5 of 7", Values: []ab.UnitValue{
		{Unit: "u1", Variant: "default", X: 1, Y: 1, Matured: true},
		{Unit: "u2", Variant: "default", X: 0, Y: 1, Matured: true},
		{Unit: "u3", Variant: "default", X: 1, Y: 1}, // not matured
		{Unit: "u4", Variant: "concise", X: 1, Y: 1, Matured: true},
		{Unit: "u5", Variant: "concise", X: 2, Y: 1, Matured: true},
		{Unit: "u6", Variant: "concise", X: 0, Y: 1, Matured: true},
		{Unit: "u7", Variant: "ghost", X: 5, Y: 1, Matured: true}, // not an arm
	}}}
	set := &ab.MetricSet{}
	set.Register(metrics.Call("cost_per_call", core.BetterLower, core.UnitColCost, core.UnitColCalls))
	set.Register(um)

	r := d.report(set, 0)
	m := metricOf(t, r, "outcome:reply")
	if m.Role != core.MetricAdvisory || m.Note != "matured units 5 of 7" || m.Better != core.BetterHigher || len(m.Arms) != 2 {
		t.Fatalf("outcome:reply = %+v, want advisory with the note copied and two arms", m)
	}
	if a := armOf(t, m, "default"); a.N != 2 || digits(a.Value, 6) != "0.5" {
		t.Errorf("default = n %d, value %s; want the two matured units, 0.5", a.N, digits(a.Value, 6))
	}
	if a := armOf(t, m, "concise"); a.N != 3 || digits(a.Value, 6) != "1" || a.Low == nil {
		t.Errorf("concise = n %d, value %s; want 3 units, 1, with an interval", a.N, digits(a.Value, 6))
	}
	if len(m.Comparisons) != 1 || m.Comparisons[0].Variant != "concise" || m.Comparisons[0].Change == nil || *m.Comparisons[0].Change != 0.5 {
		t.Errorf("comparisons = %+v, want concise 0.5 above default", m.Comparisons)
	}
	if q := um.got; q == nil || q.Experiment != "draft-concise" || !q.Since.Equal(start.CreatedAt) || q.Unit != core.UnitUnit ||
		q.Window != 7*24*time.Hour || q.Until.Before(q.Since) {
		t.Errorf("UnitValues was asked %+v", um.got)
	}

	// Without Advisory, the same metric decides.
	um.res.Advisory = false
	if m := metricOf(t, d.report(set, 0), "outcome:reply"); m.Role != core.MetricDecides {
		t.Errorf("role %s without Advisory, want decides", m.Role)
	}
	// In fixed mode before the planned size, fixed mode's note comes after the metric's own.
	r = d.reportWith(set, func(sp *core.ExperimentSpec) { sp.Mode, sp.PlannedUnits = core.ExperimentModeFixed, 100 })
	if m := metricOf(t, r, "outcome:reply"); m.Note != "matured units 5 of 7; fixed mode reads once, at 100 units per arm" {
		t.Errorf("note in fixed mode %q, want the metric's note, then fixed mode's", m.Note)
	}
}

// An advisory metric is shown with its interval, but never decides: its comparisons read undecided and a
// guardrail on it is never broken, even when concise is clearly worse on it.
func TestReportAdvisoryNeverDecides(t *testing.T) {
	spec := `{"operation":"support.draft","primary":{"metric":"cost_per_call"},"guardrails":[{"metric":"outcome:reply","max_worse":0.1}]}`
	d := newDemo(t, spec)
	start := d.start(spec, 50, 50)
	d.calls(1, 12, 50, 50, start.CreatedAt, nil)

	// 200 matured units a side: 90% reply in default, 10% in concise.
	um := &unitMetric{res: ab.UnitResult{Advisory: true}}
	for i := range 200 {
		arm, hit := "default", i%10 != 0
		if i >= 100 {
			arm, hit = "concise", i%10 == 0
		}
		v := ab.UnitValue{Unit: fmt.Sprintf("v%03d", i), Variant: arm, Y: 1, Matured: true}
		if hit {
			v.X = 1
		}
		um.res.Values = append(um.res.Values, v)
	}
	set := &ab.MetricSet{}
	set.Register(metrics.Call("cost_per_call", core.BetterLower, core.UnitColCost, core.UnitColCalls))
	set.Register(um)

	r := d.report(set, 0)
	m := metricOf(t, r, "outcome:reply")
	if m.Role != core.MetricAdvisory || len(m.Comparisons) != 1 || m.Comparisons[0].High == nil || *m.Comparisons[0].High >= 0 {
		t.Fatalf("outcome:reply = %+v, want advisory with concise's interval below 0", m)
	}
	if v := m.Comparisons[0].Verdict; v != core.VerdictUndecided {
		t.Errorf("advisory comparison verdict %s, want undecided", v)
	}
	if len(r.Guardrails) != 1 || r.Guardrails[0].Broken || r.Guardrails[0].Bound != nil {
		t.Errorf("guardrails = %+v, want outcome:reply not broken, no numbers", r.Guardrails)
	}
	if r.Verdict.Status == core.StatusGuardrail {
		t.Errorf("verdict %+v: an advisory metric broke a guardrail", r.Verdict)
	}

	// The same values from a metric that decides: concise is worse, and the guardrail breaks.
	um.res.Advisory = false
	r = d.report(set, 0)
	if m := metricOf(t, r, "outcome:reply"); m.Role != core.MetricDecides || m.Comparisons[0].Verdict != core.VerdictWorse {
		t.Errorf("outcome:reply = %+v, want decides and worse", m)
	}
	if len(r.Guardrails) != 1 || !r.Guardrails[0].Broken || r.Verdict.Status != core.StatusGuardrail {
		t.Errorf("guardrails = %+v, verdict %+v; want outcome:reply broken", r.Guardrails, r.Verdict)
	}
}

// A second experiment running on the same operation that started later is not in force: its report says so.
func TestReportNotInForce(t *testing.T) {
	d := newDemo(t, demoDraft)
	early := `{"operation":"support.draft","primary":{"metric":"cost_per_call"},"state":"running","started_at":"` +
		time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano) + `"}`
	d.write(d.put(core.KindExperiment, "draft-early", early))
	start := d.start(demoDraft, 50, 50)
	d.calls(1, 12, 50, 50, start.CreatedAt, nil)

	if r := d.report(metrics.Default, 0); !r.NotInForce {
		t.Errorf("draft-concise started after draft-early: not_in_force %v, want true", r.NotInForce)
	}
	snap, err := d.srv.Store.LoadSnapshot(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	st := d.srv.Parts.Store
	r, err := report.Compute(context.Background(), report.Env{Store: st, Phases: phase.New(st), Metrics: metrics.Default, Now: time.Now}, snap, "draft-early", 0)
	if err != nil || r.NotInForce {
		t.Errorf("draft-early, the one in force: %v, not_in_force %v; want false", err, r != nil && r.NotInForce)
	}
}

func TestReportNoControl(t *testing.T) {
	d := newDemo(t, demoDraft)
	start := d.start(demoDraft, 50, 50)
	// Phase 1: only concise has calls, so the control has no units.
	last := d.calls(1, 40, 50, 50, start.CreatedAt, func(arm string) bool { return arm == "concise" })
	r := d.report(metrics.Default, 0)
	if !r.NoControl || r.Verdict.Status != core.StatusNoControl || r.Verdict.Decided {
		t.Fatalf("a control with no units: no_control %v, verdict %+v", r.NoControl, r.Verdict)
	}

	// Phase 2: the control ramped to 0.
	ramp := d.write(d.put(core.KindOperation, "support.draft", operation(0, 100)))
	if !ramp.CreatedAt.After(last) {
		t.Fatalf("the ramp at %s is not after phase 1's last call at %s", ramp.CreatedAt, last)
	}
	d.calls(1, 30, 0, 100, ramp.CreatedAt, nil)
	r = d.report(metrics.Default, 0)
	if r.Phase != 2 || !r.NoControl || r.Verdict.Status != core.StatusNoControl {
		t.Fatalf("phase %d: no_control %v, verdict %+v; want phase 2 with no control", r.Phase, r.NoControl, r.Verdict)
	}
	if len(r.Arms) != 1 || r.Arms[0].Variant != "concise" || r.Arms[0].Units != 30 {
		t.Fatalf("arms = %+v, want concise alone", r.Arms)
	}
	m := metricOf(t, r, "cost_per_call")
	if a := armOf(t, m, "concise"); a.N != 30 || a.Value == nil || a.Low == nil || len(m.Comparisons) != 0 {
		t.Fatalf("cost_per_call = %+v, want concise shown alone with no comparison", m)
	}
	for _, g := range r.Guardrails {
		if g.Broken || g.Bound != nil {
			t.Errorf("guardrail %+v with no control", g)
		}
	}
	// The JSON lists empty lists as [], never null.
	b, _ := json.Marshal(r)
	var raw map[string]json.RawMessage
	_ = json.Unmarshal(b, &raw)
	if string(raw["arms"]) == "null" || string(raw["metrics"]) == "null" {
		t.Errorf("the report holds a null list: %s", b)
	}
}
