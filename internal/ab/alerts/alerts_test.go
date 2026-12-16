// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/simple"
)

// settingsStore answers GetObject for the project's settings with ab.notify set to notify, or ErrNotFound when
// none is nil. Every other method panics on the nil core.Store.
type settingsStore struct {
	core.Store
	notify []string
	none   bool
	err    error // answered by GetObject when set
}

func (s settingsStore) GetObject(_ context.Context, project string, kind core.Kind, name string) (*core.Object, error) {
	if s.err != nil {
		return nil, s.err
	}
	if s.none || kind != core.KindSettings || name != "project" {
		return nil, core.Errorf(core.ErrNotFound, "%s %s not found", kind, name)
	}
	spec, _ := json.Marshal(core.SettingsSpec{AB: &core.ABSettings{Notify: s.notify}})
	return &core.Object{Project: project, Kind: kind, Name: name, Version: 1, Spec: spec}, nil
}

// sent is one Notify call.
type sent struct {
	project, channel string
	n                core.Notification
}

// recNotifier records each Notify call and answers the error set for its channel.
type recNotifier struct {
	mu   sync.Mutex
	got  []sent
	errs map[string]error
}

func (r *recNotifier) Notify(_ context.Context, project, channel string, n core.Notification) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, sent{project, channel, n})
	return r.errs[channel]
}

func (r *recNotifier) calls() []sent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]sent(nil), r.got...)
}

func f(v float64) *float64 { return &v }

var computedAt = time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)

// baseReport is phase 2 of experiment exp1 on support.draft, control default, split ok, nothing due.
func baseReport() *core.Report {
	return &core.Report{Project: "demo", Experiment: "exp1", Operation: "support.draft", Phase: 2, ComputedAt: computedAt,
		Control: "default", SplitCheck: core.SplitCheck{Status: core.SplitOK},
		Metrics: []core.MetricResult{{Metric: "cost_per_call", Better: core.BetterLower, Role: core.MetricDecides,
			Comparisons: []core.Comparison{{Variant: "concise", Verdict: core.VerdictUndecided}}}}}
}

func env(st core.Store, n core.Notifier) ab.HookEnv {
	return ab.HookEnv{Store: st, Notifier: n, Refresh: func(context.Context, string) error { return nil }}
}

func run(t *testing.T, e ab.HookEnv, r *core.Report) {
	t.Helper()
	if err := (Notify{}).AfterReport(context.Background(), e, r); err != nil {
		t.Fatalf("AfterReport: %v", err)
	}
}

func types(r *core.Report) []string {
	var out []string
	for _, a := range r.Alerts {
		out = append(out, a.Type)
	}
	return out
}

func TestSRMAlertOnce(t *testing.T) {
	rec := &recNotifier{}
	e := env(settingsStore{notify: []string{"ops", "team"}}, rec)
	r := baseReport()
	r.SplitCheck = core.SplitCheck{Status: core.SplitMismatch, Evidence: f(1920)}
	run(t, e, r)

	got := rec.calls()
	if len(got) != 2 || got[0].channel != "ops" || got[1].channel != "team" {
		t.Fatalf("sent %+v, want one to ops and one to team", got)
	}
	for _, s := range got {
		n := s.n
		if s.project != "demo" || n.Kind != "ab" || n.Severity != "warning" || !n.At.Equal(computedAt) || n.Link != "/#/experiments/exp1" {
			t.Fatalf("notification %+v to %s/%s", n, s.project, s.channel)
		}
		if string(n.Data) != `{"experiment":"exp1","phase":2,"type":"ab.srm"}` {
			t.Fatalf("data %s", n.Data)
		}
		for _, want := range []string{"exp1", "support.draft", "phase 2", "mismatch", "1920.00"} {
			if !strings.Contains(n.Text, want) {
				t.Fatalf("text %q does not name %q", n.Text, want)
			}
		}
		if n.Title != "Experiment exp1: split check mismatch" {
			t.Fatalf("title %q", n.Title)
		}
	}
	if len(r.Alerts) != 1 {
		t.Fatalf("alerts %+v, want one", r.Alerts)
	}
	a := r.Alerts[0]
	if a.Type != core.AlertSRM || !a.At.Equal(computedAt) || len(a.Channels) != 2 ||
		a.Channels[0] != (core.AlertDelivery{Channel: "ops", Sent: true}) || a.Channels[1] != (core.AlertDelivery{Channel: "team", Sent: true}) {
		t.Fatalf("alert %+v", a)
	}

	run(t, e, r)
	if len(rec.calls()) != 2 || len(r.Alerts) != 1 {
		t.Fatalf("a second call sent %d and recorded %d alerts, want 2 and 1", len(rec.calls()), len(r.Alerts))
	}
}

func TestLeakAlert(t *testing.T) {
	rec := &recNotifier{}
	e := env(settingsStore{notify: []string{"ops"}}, rec)
	r := baseReport()
	r.SplitCheck = core.SplitCheck{Status: core.SplitLeak}
	run(t, e, r)
	if got := rec.calls(); len(got) != 1 || !strings.Contains(got[0].n.Text, "leak") || !strings.Contains(got[0].n.Text, "evidence -") {
		t.Fatalf("sent %+v, want one leak alert with no evidence", got)
	}
	if strings.Join(types(r), ",") != core.AlertSRM {
		t.Fatalf("alerts %v", types(r))
	}

	for _, status := range []string{core.SplitOK, core.SplitTooFew} {
		rec := &recNotifier{}
		r := baseReport()
		r.SplitCheck = core.SplitCheck{Status: status, Evidence: f(0.5)}
		run(t, env(settingsStore{notify: []string{"ops"}}, rec), r)
		if len(rec.calls()) != 0 || len(r.Alerts) != 0 {
			t.Fatalf("split %s: sent %d, alerts %v, want none", status, len(rec.calls()), types(r))
		}
	}
}

func TestDecidedAlert(t *testing.T) {
	rec := &recNotifier{}
	r := baseReport()
	r.Metrics[0].Comparisons = []core.Comparison{
		{Variant: "concise", Verdict: core.VerdictBetter, Change: f(-0.0012), Low: f(-0.0019), High: f(-0.0005)},
		{Variant: "terse", Verdict: core.VerdictUndecided, Change: f(0.0001), Low: f(-0.0004), High: f(0.0006)},
	}
	run(t, env(settingsStore{notify: []string{"ops"}}, rec), r)
	got := rec.calls()
	if len(got) != 1 {
		t.Fatalf("sent %+v, want one", got)
	}
	n := got[0].n
	want := "Experiment exp1 on support.draft, phase 2: cost_per_call concise better -$0.0012 [-$0.0019, -$0.0005]"
	if n.Severity != "info" || n.Text != want || n.Title != "Experiment exp1: cost_per_call decided" {
		t.Fatalf("notification %+v, want severity info and text %q", n, want)
	}
	if string(n.Data) != `{"experiment":"exp1","phase":2,"type":"ab.decided"}` {
		t.Fatalf("data %s", n.Data)
	}
	if strings.Join(types(r), ",") != core.AlertDecided {
		t.Fatalf("alerts %v", types(r))
	}

	// Two decided arms are both named.
	rec = &recNotifier{}
	r = baseReport()
	r.Metrics[0].Comparisons = []core.Comparison{
		{Variant: "concise", Verdict: core.VerdictBetter, Change: f(-0.0012), Low: f(-0.0019), High: f(-0.0005)},
		{Variant: "terse", Verdict: core.VerdictWorse},
	}
	run(t, env(settingsStore{notify: []string{"ops"}}, rec), r)
	if got := rec.calls(); len(got) != 1 || !strings.HasSuffix(got[0].n.Text, "concise better -$0.0012 [-$0.0019, -$0.0005]; terse worse - [-, -]") {
		t.Fatalf("sent %+v", got)
	}

	// Every treatment undecided, a verdict left empty, or no comparison at all: nothing.
	for i, cmps := range [][]core.Comparison{{{Variant: "concise", Verdict: core.VerdictUndecided}, {Variant: "terse", Verdict: ""}}, nil} {
		rec := &recNotifier{}
		r := baseReport()
		r.Metrics[0].Comparisons = cmps
		run(t, env(settingsStore{notify: []string{"ops"}}, rec), r)
		if len(rec.calls()) != 0 || len(r.Alerts) != 0 {
			t.Fatalf("case %d: sent %d, alerts %v, want none", i, len(rec.calls()), types(r))
		}
	}
	// No metric at all: nothing.
	rec = &recNotifier{}
	r = baseReport()
	r.Metrics = nil
	run(t, env(settingsStore{notify: []string{"ops"}}, rec), r)
	if len(rec.calls()) != 0 || len(r.Alerts) != 0 {
		t.Fatalf("no metrics: sent %d, alerts %v, want none", len(rec.calls()), types(r))
	}
}

func TestGuardrailAlertText(t *testing.T) {
	rec := &recNotifier{}
	r := baseReport()
	r.Guardrails = []core.GuardrailResult{
		{Metric: "error_rate", MaxWorse: 0.02, Variant: "concise", Change: f(0.25), Low: f(0.13), High: f(0.37), Bound: f(0.15), Broken: true},
	}
	run(t, env(settingsStore{notify: []string{"ops"}}, rec), r)
	got := rec.calls()
	if len(got) != 1 {
		t.Fatalf("sent %+v, want one", got)
	}
	n := got[0].n
	want := "Experiment exp1 on support.draft, phase 2: concise broke a guardrail: error_rate +25.0% [+13.0%, +37.0%], limit +2.0%"
	if n.Severity != "warning" || n.Text != want || n.Title != "Experiment exp1: guardrail error_rate broken" {
		t.Fatalf("notification %+v, want severity warning and text %q", n, want)
	}
	if string(n.Data) != `{"experiment":"exp1","phase":2,"type":"ab.guardrail"}` {
		t.Fatalf("data %s", n.Data)
	}

	rel := core.GuardrailResult{Metric: "latency_ms", MaxWorse: 0.25, Relative: true, Variant: "concise",
		Change: f(0.3), Low: f(0.27), High: f(0.33), Broken: true}
	if got := guardrailText(rel, core.BetterLower); got != "latency_ms +30.0% [+27.0%, +33.0%], limit +25.0%" {
		t.Fatalf("relative text %q", got)
	}
	rec = &recNotifier{}
	r = baseReport()
	r.Guardrails = []core.GuardrailResult{rel}
	run(t, env(settingsStore{notify: []string{"ops"}}, rec), r)
	if got := rec.calls(); len(got) != 1 || !strings.HasSuffix(got[0].n.Text, "latency_ms +30.0% [+27.0%, +33.0%], limit +25.0%") {
		t.Fatalf("sent %+v", got)
	}

	// On a metric where higher is better, the limit is a drop: negative, in the alert as in the auto-stop reason.
	rec = &recNotifier{}
	r = baseReport()
	r.Metrics = append(r.Metrics, core.MetricResult{Metric: "outcome:reply", Better: core.BetterHigher, Role: core.MetricDecides})
	r.Guardrails = []core.GuardrailResult{{Metric: "outcome:reply", MaxWorse: 0.02, Variant: "concise",
		Change: f(-0.25), Low: f(-0.37), High: f(-0.13), Broken: true}}
	run(t, env(settingsStore{notify: []string{"ops"}}, rec), r)
	if got := rec.calls(); len(got) != 1 || !strings.HasSuffix(got[0].n.Text, "outcome:reply -25.0% [-37.0%, -13.0%], limit -2.0%") {
		t.Fatalf("sent %+v, want the limit -2.0%%", got)
	}

	// Not broken, or broken on the control: nothing.
	for _, g := range []core.GuardrailResult{
		{Metric: "error_rate", MaxWorse: 0.02, Variant: "concise", Change: f(0.01), Low: f(-0.01), High: f(0.03)},
		{Metric: "error_rate", MaxWorse: 0.02, Variant: "default", Change: f(0.25), Low: f(0.13), High: f(0.37), Broken: true},
	} {
		rec := &recNotifier{}
		r := baseReport()
		r.Guardrails = []core.GuardrailResult{g}
		run(t, env(settingsStore{notify: []string{"ops"}}, rec), r)
		if len(rec.calls()) != 0 || len(r.Alerts) != 0 {
			t.Fatalf("guardrail %+v: sent %d, alerts %v, want none", g, len(rec.calls()), types(r))
		}
	}
}

func TestGuardrailTextNumbers(t *testing.T) {
	for _, c := range []struct {
		g      core.GuardrailResult
		better string
		want   string
	}{
		{core.GuardrailResult{Metric: "cost_per_call", MaxWorse: 0.001, Change: f(0.0123456), Low: f(0.00456789), High: f(0.0201)}, core.BetterLower,
			"cost_per_call +$0.0123 [+$0.00457, +$0.0201], limit +$0.001"},
		{core.GuardrailResult{Metric: "latency_ms", MaxWorse: 100, Change: f(12345.6), Low: f(-0.0), High: f(23456)}, core.BetterLower,
			"latency_ms +12 s [0 ms, +23 s], limit +100 ms"},
		{core.GuardrailResult{Metric: "error_rate", MaxWorse: 0.02}, "",
			"error_rate - [-, -], limit +2.0%"},
		{core.GuardrailResult{Metric: "outcome:reply", MaxWorse: 0.1, Relative: true, Change: f(-0.2), Low: f(-0.3), High: f(-0.1)}, core.BetterHigher,
			"outcome:reply -20.0% [-30.0%, -10.0%], limit -10.0%"},
		// A number that is not finite prints as "-", as a missing one does.
		{core.GuardrailResult{Metric: "cost_per_call", MaxWorse: 0.001, Change: f(math.NaN()), Low: f(math.Inf(-1)), High: f(0.002)}, core.BetterLower,
			"cost_per_call - [-, +$0.002], limit +$0.001"},
		{core.GuardrailResult{Metric: "latency_ms", MaxWorse: 0.25, Relative: true, Change: f(math.Inf(1)), Low: f(0.1), High: f(math.NaN())}, core.BetterLower,
			"latency_ms - [+10.0%, -], limit +25.0%"},
	} {
		if got := guardrailText(c.g, c.better); got != c.want {
			t.Errorf("guardrailText(%+v, %q) = %q, want %q", c.g, c.better, got, c.want)
		}
	}
}

// A decided arm with a relative change is written in percent of the control's value, as the experiment page's
// sentence writes it (report changeText); its absolute change is not written then.
func TestDecidedAlertRelative(t *testing.T) {
	rec := &recNotifier{}
	r := baseReport()
	r.Metrics[0].Comparisons = []core.Comparison{
		{Variant: "concise", Verdict: core.VerdictBetter, Change: f(-0.0012), Low: f(-0.0019), High: f(-0.0005),
			Relative: f(-0.2), RelativeLow: f(-0.3), RelativeHigh: f(-0.1)},
		{Variant: "terse", Verdict: core.VerdictWorse, Change: f(0.0004), Low: f(0.0001), High: f(0.0007), Relative: f(0.05)},
	}
	run(t, env(settingsStore{notify: []string{"ops"}}, rec), r)
	want := "Experiment exp1 on support.draft, phase 2: cost_per_call concise better -20.0% [-30.0%, -10.0%]; terse worse +5.0% [-, -]"
	if got := rec.calls(); len(got) != 1 || got[0].n.Text != want {
		t.Fatalf("sent %+v, want text %q", got, want)
	}
}

func TestNotFoundKeptNotRetried(t *testing.T) {
	r := baseReport()
	r.SplitCheck = core.SplitCheck{Status: core.SplitMismatch, Evidence: f(1920)}
	e := env(settingsStore{notify: []string{"ops"}}, simple.Notifier{})
	run(t, e, r)
	if len(r.Alerts) != 1 || len(r.Alerts[0].Channels) != 1 {
		t.Fatalf("alerts %+v, want one with one channel", r.Alerts)
	}
	d := r.Alerts[0].Channels[0]
	if d.Channel != "ops" || d.Sent || !strings.Contains(d.Error, "channel ops does not exist") {
		t.Fatalf("delivery %+v, want ops not sent with the channel named", d)
	}

	rec := &recNotifier{}
	run(t, env(settingsStore{notify: []string{"ops"}}, rec), r)
	if len(rec.calls()) != 0 || len(r.Alerts) != 1 {
		t.Fatalf("a second call sent %d, alerts %v", len(rec.calls()), types(r))
	}
}

func TestOtherErrorKept(t *testing.T) {
	rec := &recNotifier{errs: map[string]error{"ops": errors.New("timeout")}}
	e := env(settingsStore{notify: []string{"ops", "team"}}, rec)
	r := baseReport()
	r.SplitCheck = core.SplitCheck{Status: core.SplitMismatch, Evidence: f(1920)}
	run(t, e, r)
	if len(r.Alerts) != 1 {
		t.Fatalf("alerts %+v", r.Alerts)
	}
	ch := r.Alerts[0].Channels
	if len(ch) != 2 || ch[0] != (core.AlertDelivery{Channel: "ops", Error: "timeout"}) || ch[1] != (core.AlertDelivery{Channel: "team", Sent: true}) {
		t.Fatalf("deliveries %+v", ch)
	}
	run(t, e, r)
	if len(rec.calls()) != 2 || len(r.Alerts) != 1 {
		t.Fatalf("a second call: %d sends, alerts %v", len(rec.calls()), types(r))
	}
}

func TestLongErrorCut(t *testing.T) {
	rec := &recNotifier{errs: map[string]error{"ops": errors.New(strings.Repeat("é", 200))}}
	r := baseReport()
	r.SplitCheck = core.SplitCheck{Status: core.SplitLeak}
	run(t, env(settingsStore{notify: []string{"ops"}}, rec), r)
	msg := r.Alerts[0].Channels[0].Error
	if len(msg) > 256 || len(msg) < 250 || !strings.HasPrefix(strings.Repeat("é", 200), msg) {
		t.Fatalf("error cut to %d bytes: %q", len(msg), msg)
	}
}

func TestNoChannels(t *testing.T) {
	for name, st := range map[string]settingsStore{"no settings": {none: true}, "empty notify": {}} {
		rec := &recNotifier{}
		r := baseReport()
		r.SplitCheck = core.SplitCheck{Status: core.SplitLeak}
		run(t, env(st, rec), r)
		if len(rec.calls()) != 0 {
			t.Fatalf("%s: notifier called %d times", name, len(rec.calls()))
		}
		if len(r.Alerts) != 1 || r.Alerts[0].Channels == nil || len(r.Alerts[0].Channels) != 0 {
			t.Fatalf("%s: alerts %+v, want one with an empty channel list", name, r.Alerts)
		}
		b, _ := json.Marshal(r.Alerts[0])
		if !strings.Contains(string(b), `"channels":[]`) {
			t.Fatalf("%s: alert JSON %s", name, b)
		}
	}
}

func TestSettingsErrorRecordsNothing(t *testing.T) {
	rec := &recNotifier{}
	r := baseReport()
	r.SplitCheck = core.SplitCheck{Status: core.SplitLeak}
	err := (Notify{}).AfterReport(context.Background(), env(settingsStore{err: errors.New("database down")}, rec), r)
	if err == nil || len(r.Alerts) != 0 || len(rec.calls()) != 0 {
		t.Fatalf("err %v, alerts %v, sends %d: want an error and nothing recorded", err, types(r), len(rec.calls()))
	}
}

func TestEachTypeOnce(t *testing.T) {
	rec := &recNotifier{}
	r := baseReport()
	r.SplitCheck = core.SplitCheck{Status: core.SplitMismatch, Evidence: f(1920)}
	r.Guardrails = []core.GuardrailResult{
		{Metric: "error_rate", MaxWorse: 0.02, Variant: "concise", Change: f(0.25), Low: f(0.13), High: f(0.37), Broken: true},
	}
	r.Alerts = []core.ReportAlert{{Type: core.AlertSRM, At: computedAt.Add(-time.Hour), Channels: []core.AlertDelivery{}}}
	run(t, env(settingsStore{notify: []string{"ops"}}, rec), r)
	got := rec.calls()
	if len(got) != 1 || !strings.Contains(string(got[0].n.Data), `"type":"ab.guardrail"`) {
		t.Fatalf("sent %+v, want only ab.guardrail", got)
	}
	if strings.Join(types(r), ",") != "ab.srm,ab.guardrail" {
		t.Fatalf("alerts %v", types(r))
	}

	// All three due at once: recorded in the order srm, decided, guardrail.
	rec = &recNotifier{}
	r = baseReport()
	r.SplitCheck = core.SplitCheck{Status: core.SplitLeak}
	r.Metrics[0].Comparisons[0] = core.Comparison{Variant: "concise", Verdict: core.VerdictWorse}
	r.Guardrails = []core.GuardrailResult{{Metric: "error_rate", MaxWorse: 0.02, Variant: "concise", Broken: true}}
	run(t, env(settingsStore{notify: []string{"ops"}}, rec), r)
	if strings.Join(types(r), ",") != "ab.srm,ab.decided,ab.guardrail" || len(rec.calls()) != 3 {
		t.Fatalf("alerts %v, %d sends", types(r), len(rec.calls()))
	}
}

// blockingNotifier blocks a send to channel slow until its context ends and answers the context's error, as a
// channel that never answers does. Every other channel is recorded and answers nil.
type blockingNotifier struct{ recNotifier }

func (b *blockingNotifier) Notify(ctx context.Context, project, channel string, n core.Notification) error {
	if channel == "slow" {
		<-ctx.Done()
		return ctx.Err()
	}
	return b.recNotifier.Notify(ctx, project, channel, n)
}

func TestChannelTimeoutIsFinal(t *testing.T) {
	was := notifyTimeout
	notifyTimeout = 50 * time.Millisecond
	t.Cleanup(func() { notifyTimeout = was })

	b := &blockingNotifier{}
	e := env(settingsStore{notify: []string{"slow", "ops"}}, b)
	r := baseReport()
	r.SplitCheck = core.SplitCheck{Status: core.SplitLeak}
	start := time.Now()
	run(t, e, r)
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("AfterReport took %s, want about the shortened timeout", took)
	}
	if len(r.Alerts) != 1 {
		t.Fatalf("alerts %v, want the srm alert recorded", types(r))
	}
	ch := r.Alerts[0].Channels
	if len(ch) != 2 || ch[0] != (core.AlertDelivery{Channel: "slow", Error: context.DeadlineExceeded.Error()}) ||
		ch[1] != (core.AlertDelivery{Channel: "ops", Sent: true}) {
		t.Fatalf("deliveries %+v, want slow timed out and ops sent", ch)
	}

	// The timeout is final: a later round sends nothing.
	run(t, e, r)
	if len(b.calls()) != 1 || len(r.Alerts) != 1 {
		t.Fatalf("a second call: %d sends, alerts %v", len(b.calls()), types(r))
	}
}

// cancelNotifier ends the job's context while sending an alert of type typ to channel, as a shutdown in the
// middle of a send does, and answers the context's error. Every other send is recorded and answers nil.
type cancelNotifier struct {
	recNotifier
	typ, channel string
	cancel       context.CancelFunc
}

func (c *cancelNotifier) Notify(ctx context.Context, project, channel string, n core.Notification) error {
	if channel == c.channel && strings.Contains(string(n.Data), `"type":"`+c.typ+`"`) {
		c.cancel()
		<-ctx.Done()
		return ctx.Err()
	}
	return c.recNotifier.Notify(ctx, project, channel, n)
}

func TestCanceledSendNotRecorded(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &cancelNotifier{typ: core.AlertGuardrail, channel: "ops", cancel: cancel}
	r := baseReport()
	r.SplitCheck = core.SplitCheck{Status: core.SplitLeak}
	r.Guardrails = []core.GuardrailResult{{Metric: "error_rate", MaxWorse: 0.02, Variant: "concise", Broken: true}}
	err := (Notify{}).AfterReport(ctx, env(settingsStore{notify: []string{"ops"}}, c), r)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v, want context.Canceled", err)
	}
	if strings.Join(types(r), ",") != core.AlertSRM {
		t.Fatalf("alerts %v, want only the srm alert sent before the cancel", types(r))
	}

	// The next round sends the guardrail alert again, and only it.
	rec := &recNotifier{}
	run(t, env(settingsStore{notify: []string{"ops"}}, rec), r)
	if got := rec.calls(); len(got) != 1 || !strings.Contains(string(got[0].n.Data), `"type":"ab.guardrail"`) {
		t.Fatalf("sent %+v, want only ab.guardrail", got)
	}
	if strings.Join(types(r), ",") != "ab.srm,ab.guardrail" {
		t.Fatalf("alerts %v", types(r))
	}

	// Cut short after a channel had it: recorded as it stands, so that channel never gets it twice.
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	c = &cancelNotifier{typ: core.AlertSRM, channel: "team", cancel: cancel2}
	r = baseReport()
	r.SplitCheck = core.SplitCheck{Status: core.SplitLeak}
	r.Guardrails = []core.GuardrailResult{{Metric: "error_rate", MaxWorse: 0.02, Variant: "concise", Broken: true}}
	err = (Notify{}).AfterReport(ctx2, env(settingsStore{notify: []string{"ops", "team"}}, c), r)
	if !errors.Is(err, context.Canceled) || len(c.calls()) != 1 {
		t.Fatalf("err %v, %d sends: want context.Canceled after the srm alert reached ops", err, len(c.calls()))
	}
	if len(r.Alerts) != 1 || r.Alerts[0].Type != core.AlertSRM || len(r.Alerts[0].Channels) != 2 ||
		!r.Alerts[0].Channels[0].Sent || r.Alerts[0].Channels[1].Sent {
		t.Fatalf("alerts %+v, want srm recorded with ops sent and team not, and no guardrail alert", r.Alerts)
	}

	// A context that ended before: nothing sent, nothing recorded.
	rec = &recNotifier{}
	r = baseReport()
	r.SplitCheck = core.SplitCheck{Status: core.SplitLeak}
	err = (Notify{}).AfterReport(ctx, env(settingsStore{notify: []string{"ops"}}, rec), r)
	if !errors.Is(err, context.Canceled) || len(rec.calls()) != 0 || len(r.Alerts) != 0 {
		t.Fatalf("err %v, %d sends, alerts %v: want context.Canceled and nothing", err, len(rec.calls()), types(r))
	}
}
