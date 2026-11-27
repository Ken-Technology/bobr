// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package job_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/ab/job"
	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// demoDraft is the acceptance demo's experiment: cost per call decides, error rate guards.
const demoDraft = `{"operation":"support.draft","primary":{"metric":"cost_per_call"},"guardrails":[{"metric":"error_rate","max_worse":0.02}]}`

// testClock stands still until the test moves it. It starts a minute into the next hour, so the rounds of a
// test fall in one hour until it moves the clock by an hour; the ledger rows, at the real time, are before it.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func newClock() *testClock {
	return &testClock{now: time.Now().UTC().Truncate(time.Hour).Add(time.Hour + time.Minute)}
}

func (c *testClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }

func (c *testClock) advance(d time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	return c.now
}

// jobStore counts LatestReport calls by project and experiment, and answers the report timeout from ArmSums
// of the experiment named slow while it is set.
type jobStore struct {
	core.Store
	slow   atomic.Value // string: the experiment whose sums time out; "" for none
	mu     sync.Mutex
	latest map[string]int
}

func (s *jobStore) LatestReport(ctx context.Context, project, experiment string, phase int) (*core.Report, error) {
	s.mu.Lock()
	s.latest[project+"/"+experiment]++
	s.mu.Unlock()
	return s.Store.LatestReport(ctx, project, experiment, phase)
}

func (s *jobStore) ArmSums(ctx context.Context, project string, q core.SumsQuery) ([]core.ArmSums, error) {
	if slow, _ := s.slow.Load().(string); slow != "" && slow == q.Experiment {
		return nil, fmt.Errorf("%w: experiment %s", core.ErrReportTimeout, q.Experiment)
	}
	return s.Store.ArmSums(ctx, project, q)
}

func (s *jobStore) latestCalls(key string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.latest[key]
}

// demo is bobr with the report job taken out of the server, a test clock, report_every_seconds 10, operation
// support.draft and experiment draft-concise.
type demo struct {
	t     *testing.T
	srv   *servertest.Server
	clock *testClock
	store *jobStore
	api   *api.API
}

func newDemo(t *testing.T) *demo {
	t.Helper()
	d := &demo{t: t, clock: newClock(), store: &jobStore{latest: map[string]int{}}}
	d.store.slow.Store("")
	d.srv = servertest.Start(t, func(p *api.Parts) {
		p.Jobs = slices.DeleteFunc(p.Jobs, func(j api.Job) bool { return j.Name == "ab.report" })
		p.Clock = d.clock
		d.store.Store = p.Store
		p.Store = d.store
	})
	d.srv.RegisterSlice(t, fakevendor.Start(t), nil)
	d.api = api.New(d.srv.Parts)
	d.write(d.put(core.KindSettings, "project", `{"ab":{"report_every_seconds":10}}`))
	d.write(d.put(core.KindOperation, "support.draft", operation("support.draft", 100, 0)))
	d.write(d.put(core.KindExperiment, "draft-concise", demoDraft))
	return d
}

func operation(name string, def, concise int) string {
	return fmt.Sprintf(`{"group":"support","type":"chat","settings":{"model":"small-1"},"variants":[`+
		`{"name":"default","weight":%d},{"name":"concise","weight":%d,"settings":{"max_tokens":256}}]}`, def, concise)
}

func (d *demo) put(kind core.Kind, name, spec string) core.PutObject {
	return core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}
}

// write writes puts in one transaction marked as a state change, then refreshes the registry.
func (d *demo) write(puts ...core.PutObject) core.Change {
	d.t.Helper()
	ctx := context.Background()
	_, changes, err := d.srv.Parts.Store.PutMany(ab.StateChange(ctx), puts)
	if err != nil || len(changes) != len(puts) {
		d.t.Fatalf("put many: %d changes, %v", len(changes), err)
	}
	if err := d.srv.Parts.Registry.Refresh(ctx, "demo"); err != nil {
		d.t.Fatal(err)
	}
	return changes[len(changes)-1]
}

// with is spec with the fields of extra set.
func with(t *testing.T, spec string, extra map[string]any) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(spec), &m); err != nil {
		t.Fatal(err)
	}
	for k, v := range extra {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// start sets op's weights to 50/50 and starts experiment (whose draft spec is spec) in one write, then writes one
// call for each of u0001 to u<n>.
func (d *demo) start(op, experiment, spec string, n int) core.Change {
	d.t.Helper()
	running := with(d.t, spec, map[string]any{"state": core.ExperimentRunning, "started_at": d.clock.Now()})
	ch := d.write(d.put(core.KindOperation, op, operation(op, 50, 50)), d.put(core.KindExperiment, experiment, running))
	vs := []core.Variant{{Name: "default", Weight: 50}, {Name: "concise", Weight: 50}}
	var rows []core.CallRow
	for i := 1; i <= n; i++ {
		unit := fmt.Sprintf("u%04d", i)
		arm := registry.PickVariant(experiment, vs, unit).Name
		id := core.NewID()
		rows = append(rows, core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: ch.CreatedAt.Add(time.Duration(i) * time.Microsecond),
			Operation: op, Group: "support", Variant: arm, Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", VendorModel: "a-small",
			Status: "ok", CostUSD: 0.001, CostSource: core.CostPriceTable, LatencyMS: 100, CacheStatus: core.CacheOff,
			UnitKey: unit, Trusted: true, Source: "gateway", Experiment: experiment})
	}
	if got, err := d.srv.Store.InsertCalls(context.Background(), rows); err != nil || got != int64(n) {
		d.t.Fatalf("insert %d rows: %d, %v", n, got, err)
	}
	return ch
}

// round runs one round of the job with hooks.
func (d *demo) round(j api.Job) {
	d.t.Helper()
	if err := j.Run(context.Background(), d.api); err != nil {
		d.t.Fatalf("round at %s: %v", d.clock.Now(), err)
	}
}

func (d *demo) latest(experiment string) *core.Report {
	d.t.Helper()
	r, err := d.srv.Store.LatestReport(context.Background(), "demo", experiment, 0)
	if err != nil {
		d.t.Fatalf("latest report of %s: %v", experiment, err)
	}
	return r
}

// rows answers the computed_at of each stored row of experiment's phase, by the row's hour in Unix seconds.
func (d *demo) rows(experiment string, phase int) map[int64]time.Time {
	d.t.Helper()
	rows, err := d.srv.Store.Pool().Query(context.Background(), `SELECT hour, computed_at FROM ab_reports
		WHERE project = 'demo' AND experiment = $1 AND phase = $2`, experiment, phase)
	if err != nil {
		d.t.Fatal(err)
	}
	defer rows.Close()
	out := map[int64]time.Time{}
	for rows.Next() {
		var hour, at time.Time
		if err := rows.Scan(&hour, &at); err != nil {
			d.t.Fatal(err)
		}
		out[hour.Unix()] = at
	}
	return out
}

// seen is one report a recordingHook was called with.
type seen struct {
	experiment string
	phase      int
	computedAt time.Time
	state      core.ExperimentState
	end        bool
	hourly     bool
	alerts     []string  // the alert types it carried when the hook was called
	stored     bool      // whether the store already held it then
	now        time.Time // env.Now() then; zero when env.Now is nil
}

// recordingHook records each report it is called with and appends alert typ once per phase, as a hook that
// sends an alert does.
type recordingHook struct {
	typ  string
	mu   sync.Mutex
	seen []seen
}

func (h *recordingHook) AfterReport(ctx context.Context, env ab.HookEnv, r *core.Report) error {
	s := seen{experiment: r.Experiment, phase: r.Phase, computedAt: r.ComputedAt, state: r.State, end: r.End != nil, hourly: r.Hourly}
	if env.Now != nil {
		s.now = env.Now()
	}
	for _, a := range r.Alerts {
		s.alerts = append(s.alerts, a.Type)
	}
	if stored, err := env.Store.LatestReport(ctx, r.Project, r.Experiment, r.Phase); err == nil && stored.ComputedAt.Equal(r.ComputedAt) {
		s.stored = true
	}
	if !slices.Contains(s.alerts, h.typ) {
		r.Alerts = append(r.Alerts, core.ReportAlert{Type: h.typ, At: r.ComputedAt, Channels: []core.AlertDelivery{{Channel: "ops", Sent: true}}})
	}
	h.mu.Lock()
	h.seen = append(h.seen, s)
	h.mu.Unlock()
	return nil
}

func (h *recordingHook) calls() []seen {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.seen)
}

func TestJobReportsWhenDue(t *testing.T) {
	d := newDemo(t)
	if _, err := d.srv.Store.CreateProject(context.Background(), "other",
		core.APIKey{ID: core.NewID(), Project: "other", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_other"}, "hash-other", false); err != nil {
		t.Fatal(err)
	}
	d.start("support.draft", "draft-concise", demoDraft, 40)
	hook := &recordingHook{typ: core.AlertSRM}
	j := job.Job(hook)
	if j.Name != "ab.report" || j.Every != 10*time.Second {
		t.Fatalf("job = %s every %s", j.Name, j.Every)
	}

	// Round 1 stores one report of phase 1, after the hook saw it.
	t1 := d.clock.Now()
	d.round(j)
	calls := hook.calls()
	if len(calls) != 1 || calls[0].experiment != "draft-concise" || !calls[0].computedAt.Equal(t1) || calls[0].stored || len(calls[0].alerts) != 0 {
		t.Fatalf("round 1: the hook saw %+v, want one report computed at %s, not stored yet", calls, t1)
	}
	if !calls[0].now.Equal(t1) {
		t.Fatalf("round 1: the hook's clock read %s, want the server's clock at %s", calls[0].now, t1)
	}
	r := d.latest("draft-concise")
	if r.Phase != 1 || !r.ComputedAt.Equal(t1) || r.Stale || len(r.Alerts) != 1 || r.Alerts[0].Type != core.AlertSRM {
		t.Fatalf("round 1 stored phase %d at %s with alerts %+v; want phase 1 at %s with the hook's alert", r.Phase, r.ComputedAt, r.Alerts, t1)
	}
	if n := d.store.latestCalls("other/"); n != 0 {
		t.Errorf("project other, with no experiment, got %d LatestReport calls", n)
	}

	// 5 seconds later the project is not due.
	d.clock.advance(5 * time.Second)
	d.round(j)
	if n := len(hook.calls()); n != 1 {
		t.Fatalf("a round 5 seconds later called the hook: %d calls", n)
	}

	// 11 seconds after round 1 the report is computed again; it starts with round 1's alert, and the hour keeps
	// one row.
	t3 := t1.Add(11 * time.Second)
	d.clock.advance(6 * time.Second)
	d.round(j)
	calls = hook.calls()
	if len(calls) != 2 || !calls[1].computedAt.Equal(t3) || !slices.Equal(calls[1].alerts, []string{core.AlertSRM}) {
		t.Fatalf("round 3: the hook saw %+v, want a report at %s carrying ab.srm", calls, t3)
	}
	rows := d.rows("draft-concise", 1)
	if len(rows) != 1 || !rows[t1.Truncate(time.Hour).Unix()].Equal(t3) {
		t.Fatalf("rows after round 3 = %v, want one row of hour %s computed at %s", rows, t1.Truncate(time.Hour), t3)
	}
	if r := d.latest("draft-concise"); len(r.Alerts) != 1 || !r.Alerts[0].At.Equal(t1) {
		t.Fatalf("stored alerts = %+v, want round 1's ab.srm once", r.Alerts)
	}

	// An hour later adds a second row.
	d.clock.advance(time.Hour)
	d.round(j)
	if rows := d.rows("draft-concise", 1); len(rows) != 2 {
		t.Fatalf("rows after a round an hour later = %v, want 2", rows)
	}
	if n := len(hook.calls()); n != 3 {
		t.Fatalf("the hook was called %d times, want 3", n)
	}
	if n := d.store.latestCalls("other/"); n != 0 {
		t.Errorf("project other, with no experiment, got %d LatestReport calls", n)
	}
}

// readReport reads experiment's report through the route, with query, and answers its phase.
func (d *demo) readReport(experiment, query string) int {
	d.t.Helper()
	resp, body := d.srv.Do(d.t, "GET", "/admin/v1/experiments/"+experiment+"/report?"+query, "")
	if resp.StatusCode != 200 {
		d.t.Fatalf("report of %s?%s: %d %s", experiment, query, resp.StatusCode, body)
	}
	var r core.Report
	if err := json.Unmarshal(body, &r); err != nil {
		d.t.Fatal(err)
	}
	return r.Phase
}

// computedAt answers when each report a hook saw was computed.
func computedAt(calls []seen) []time.Time {
	var out []time.Time
	for _, c := range calls {
		out = append(out, c.computedAt)
	}
	return out
}

// A fresh read stores a report, which must not reset the job's clock: the job keeps reporting, so its hooks
// still run while someone watches the test closely.
func TestJobFreshReadsKeepTheClock(t *testing.T) {
	d := newDemo(t)
	d.start("support.draft", "draft-concise", demoDraft, 40)
	hook := &recordingHook{typ: core.AlertSRM}
	j := job.Job(hook)

	t1 := d.clock.Now()
	d.round(j)
	for i := 0; i < 5; i++ {
		d.clock.advance(8 * time.Second)
		d.readReport("draft-concise", "fresh=true")
		d.round(j)
	}
	want := []time.Time{t1, t1.Add(16 * time.Second), t1.Add(32 * time.Second)}
	if got := computedAt(hook.calls()); !slices.EqualFunc(got, want, time.Time.Equal) {
		t.Fatalf("with a fresh read every 8 seconds the hook saw reports computed at %v, want %v", got, want)
	}

	// A process with no round of the project yet, as after a restart, reads the store's newest report.
	restarted := &recordingHook{typ: core.AlertSRM}
	j2 := job.Job(restarted)
	fresh := d.clock.advance(time.Second)
	d.readReport("draft-concise", "fresh=true")
	d.clock.advance(5 * time.Second)
	d.round(j2)
	if n := len(restarted.calls()); n != 0 {
		t.Fatalf("5 seconds after a stored report a new process reported %d times, want 0", n)
	}
	d.clock.advance(5 * time.Second)
	d.round(j2)
	if got := computedAt(restarted.calls()); len(got) != 1 || !got[0].Equal(fresh.Add(10*time.Second)) {
		t.Fatalf("a new process reported at %v, want once at %s", got, fresh.Add(10*time.Second))
	}
}

func TestJobFinalReport(t *testing.T) {
	d := newDemo(t)
	startedAt := d.clock.Now()
	d.start("support.draft", "draft-concise", demoDraft, 40)
	// A concluded experiment created as history: it never ran here.
	past := d.clock.Now().Add(-48 * time.Hour)
	d.write(d.put(core.KindExperiment, "old-test", with(t, demoDraft, map[string]any{"state": core.ExperimentConcluded,
		"started_at": past, "ended_at": past.Add(24 * time.Hour), "end_reason": "concluded"})))
	hook := &recordingHook{typ: core.AlertSRM}
	j := job.Job(hook)

	d.round(j)
	if r := d.latest("draft-concise"); r.End != nil || r.State != core.ExperimentRunning {
		t.Fatalf("round 1 stored end %v, state %s; want a running report", r.End, r.State)
	}
	if n := d.store.latestCalls("demo/old-test"); n != 1 {
		t.Fatalf("old-test was read %d times in round 1, want once", n)
	}
	if _, err := d.srv.Store.LatestReport(context.Background(), "demo", "old-test", 0); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("old-test has a stored report: %v", err)
	}

	// Stop it in one write, as the stop route does.
	stopped := with(t, demoDraft, map[string]any{"state": core.ExperimentStopped, "started_at": startedAt,
		"ended_at": d.clock.Now(), "end_reason": "stopped by admin"})
	d.write(d.put(core.KindExperiment, "draft-concise", stopped))

	d.clock.advance(11 * time.Second)
	d.round(j)
	r := d.latest("draft-concise")
	if r.End == nil || r.State != core.ExperimentStopped || !r.ComputedAt.Equal(d.clock.Now()) {
		t.Fatalf("after the stop: end %v, state %s, computed at %s; want the final report", r.End, r.State, r.ComputedAt)
	}
	calls := hook.calls()
	if len(calls) != 2 || !calls[1].end || calls[1].state != core.ExperimentStopped {
		t.Fatalf("the hook saw %+v, want the final report second", calls)
	}

	// The round after that computes nothing for either.
	d.clock.advance(11 * time.Second)
	d.round(j)
	d.clock.advance(time.Hour)
	d.round(j)
	if n := len(hook.calls()); n != 2 {
		t.Fatalf("the hook was called %d times after the final report, want 2", n)
	}
	if n := d.store.latestCalls("demo/old-test"); n != 1 {
		t.Fatalf("old-test was read %d times, want once", n)
	}
	if rows := d.rows("draft-concise", 1); len(rows) != 1 {
		t.Fatalf("rows = %v, want the one row of the hour", rows)
	}
}

// The final report is the last phase's, even when a read of an earlier phase stored that phase's report after
// the stop.
func TestJobFinalReportAfterAnEarlierPhaseRead(t *testing.T) {
	d := newDemo(t)
	startedAt := d.clock.Now()
	d.start("support.draft", "draft-concise", demoDraft, 40)
	d.write(d.put(core.KindOperation, "support.draft", operation("support.draft", 20, 80))) // the ramp: phase 2
	hook := &recordingHook{typ: core.AlertSRM}
	j := job.Job(hook)

	d.round(j)
	if calls := hook.calls(); len(calls) != 1 || calls[0].phase != 2 || calls[0].end {
		t.Fatalf("round 1: the hook saw %+v, want phase 2 running", calls)
	}
	stopped := with(t, demoDraft, map[string]any{"state": core.ExperimentStopped, "started_at": startedAt,
		"ended_at": d.clock.Now(), "end_reason": "stopped by admin"})
	d.write(d.put(core.KindExperiment, "draft-concise", stopped))

	// Phase 1 has no stored report, so this read stores its report, ended, as the experiment's newest.
	d.clock.advance(5 * time.Second)
	if n := d.readReport("draft-concise", "phase=1"); n != 1 {
		t.Fatalf("the read of phase 1 answered phase %d", n)
	}
	if r := d.latest("draft-concise"); r.Phase != 1 || r.End == nil || r.Phases != 2 {
		t.Fatalf("after the read the newest report is phase %d of %d, end %v; want phase 1 of 2, ended", r.Phase, r.Phases, r.End)
	}

	d.clock.advance(15 * time.Second)
	d.round(j)
	calls := hook.calls()
	if len(calls) != 2 || calls[1].phase != 2 || !calls[1].end || calls[1].state != core.ExperimentStopped {
		t.Fatalf("after the stop the hook saw %+v, want phase 2's final report second", calls)
	}
	if r := d.latest("draft-concise"); r.Phase != 2 || r.End == nil {
		t.Fatalf("the newest report is phase %d, end %v; want phase 2's final report", r.Phase, r.End)
	}
}

func TestJobTimeoutBacksOff(t *testing.T) {
	d := newDemo(t)
	d.write(d.put(core.KindOperation, "support.reply", operation("support.reply", 100, 0)))
	reply := `{"operation":"support.reply","primary":{"metric":"cost_per_call"}}`
	d.write(d.put(core.KindExperiment, "reply-short", reply))
	d.start("support.draft", "draft-concise", demoDraft, 40)
	d.start("support.reply", "reply-short", reply, 20)
	hook := &recordingHook{typ: core.AlertSRM}
	j := job.Job(hook)

	t1 := d.clock.Now()
	d.round(j)
	if r := d.latest("draft-concise"); !r.ComputedAt.Equal(t1) || r.Hourly {
		t.Fatalf("round 1: draft-concise computed at %s, hourly %v", r.ComputedAt, r.Hourly)
	}

	// The sums time out: no new report, the stored one reads hourly, and the other experiment is still reported.
	d.store.slow.Store("draft-concise")
	t2 := d.clock.advance(11 * time.Second)
	d.round(j)
	if r := d.latest("draft-concise"); !r.ComputedAt.Equal(t1) || !r.Hourly || len(r.Alerts) != 1 {
		t.Fatalf("after the timeout: draft-concise computed at %s, hourly %v, alerts %+v; want round 1's report marked hourly",
			r.ComputedAt, r.Hourly, r.Alerts)
	}
	if r := d.latest("reply-short"); !r.ComputedAt.Equal(t2) {
		t.Fatalf("after the timeout: reply-short computed at %s, want %s", r.ComputedAt, t2)
	}

	// Rounds within the hour skip it, even once its sums are fast again.
	d.store.slow.Store("")
	for i := 0; i < 3; i++ {
		d.clock.advance(11 * time.Second)
		d.round(j)
	}
	if r := d.latest("draft-concise"); !r.ComputedAt.Equal(t1) {
		t.Fatalf("within the hour draft-concise was computed at %s", r.ComputedAt)
	}
	if r := d.latest("reply-short"); !r.ComputedAt.Equal(d.clock.Now()) {
		t.Fatalf("reply-short was computed at %s, want %s", r.ComputedAt, d.clock.Now())
	}

	// An hour after the timeout it is computed again, and the report says hourly.
	t5 := t2.Add(time.Hour + time.Second)
	d.clock.advance(t5.Sub(d.clock.Now()))
	d.round(j)
	if r := d.latest("draft-concise"); !r.ComputedAt.Equal(t5) || !r.Hourly {
		t.Fatalf("an hour later: draft-concise computed at %s, hourly %v; want %s and hourly", r.ComputedAt, r.Hourly, t5)
	}
	if r := d.latest("reply-short"); r.Hourly {
		t.Fatal("reply-short reads hourly")
	}
}

// failingHook appends an alert and fails.
type failingHook struct{}

func (failingHook) AfterReport(_ context.Context, _ ab.HookEnv, r *core.Report) error {
	r.Alerts = append(r.Alerts, core.ReportAlert{Type: core.AlertGuardrail, At: r.ComputedAt})
	return errors.New("the channel answered 500")
}

func TestJobHookError(t *testing.T) {
	d := newDemo(t)
	d.start("support.draft", "draft-concise", demoDraft, 20)
	second := &recordingHook{typ: core.AlertDecided}
	d.round(job.Job(failingHook{}, second))
	calls := second.calls()
	if len(calls) != 1 || !slices.Equal(calls[0].alerts, []string{core.AlertGuardrail}) {
		t.Fatalf("the second hook saw %+v, want one report carrying ab.guardrail", calls)
	}
	var types []string
	for _, a := range d.latest("draft-concise").Alerts {
		types = append(types, a.Type)
	}
	if !slices.Equal(types, []string{core.AlertGuardrail, core.AlertDecided}) {
		t.Fatalf("stored alerts = %v, want ab.guardrail and ab.decided", types)
	}
}

// stoppingHook appends an alert, as a hook that sent one does, then stops the round as the server does at stop.
type stoppingHook struct{ stop context.CancelFunc }

func (h stoppingHook) AfterReport(_ context.Context, _ ab.HookEnv, r *core.Report) error {
	r.Alerts = append(r.Alerts, core.ReportAlert{Type: core.AlertDecided, At: r.ComputedAt})
	h.stop()
	return nil
}

// A report whose hooks sent an alert is stored even when the server stops right after, so the alert is not sent
// again after the restart.
func TestJobStoresAfterTheStop(t *testing.T) {
	d := newDemo(t)
	d.start("support.draft", "draft-concise", demoDraft, 20)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	if err := job.Job(stoppingHook{stop: stop}).Run(ctx, d.api); err != nil {
		t.Fatal(err)
	}
	r, err := d.srv.Store.LatestReport(context.Background(), "demo", "draft-concise", 0)
	if err != nil {
		t.Fatalf("the report sent with an alert was not stored: %v", err)
	}
	if len(r.Alerts) != 1 || r.Alerts[0].Type != core.AlertDecided {
		t.Fatalf("stored alerts = %+v, want the hook's ab.decided", r.Alerts)
	}
}

// panickingHook panics.
type panickingHook struct{}

func (panickingHook) AfterReport(context.Context, ab.HookEnv, *core.Report) error {
	panic("the hook broke")
}

// A hook's panic stops neither the next hook nor the round.
func TestJobHookPanic(t *testing.T) {
	d := newDemo(t)
	d.write(d.put(core.KindOperation, "support.reply", operation("support.reply", 100, 0)))
	reply := `{"operation":"support.reply","primary":{"metric":"cost_per_call"}}`
	d.write(d.put(core.KindExperiment, "reply-short", reply))
	d.start("support.draft", "draft-concise", demoDraft, 20)
	d.start("support.reply", "reply-short", reply, 20)
	second := &recordingHook{typ: core.AlertDecided}
	func() {
		defer func() {
			if v := recover(); v != nil {
				t.Fatalf("the round panicked: %v", v)
			}
		}()
		d.round(job.Job(panickingHook{}, second))
	}()
	var got []string
	for _, c := range second.calls() {
		got = append(got, c.experiment)
	}
	if !slices.Equal(got, []string{"draft-concise", "reply-short"}) {
		t.Fatalf("the hook after the panicking one saw %v, want both experiments", got)
	}
	for _, name := range got {
		if r := d.latest(name); len(r.Alerts) != 1 || r.Alerts[0].Type != core.AlertDecided {
			t.Fatalf("%s stored alerts %+v, want the second hook's ab.decided", name, r.Alerts)
		}
	}
}
