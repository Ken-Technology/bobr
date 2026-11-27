// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// fakeStore is the part of core.Store a pass reads and writes. Any other method panics.
type fakeStore struct {
	core.Store
	projects   []string
	listErr    error
	objects    map[string][]core.Object     // by project
	states     map[string][]core.AlertState // by project; PutAlertStates upserts here
	answer     func(q core.QuerySpec) (*core.QueryResult, error)
	queries    []core.QuerySpec
	puts       int
	events     []core.AlertEvent
	statesRead int
	statesErr  map[string]error // AlertStates of a project answers it
	putErr     map[string]error // PutAlertStates of an alert answers it and writes nothing
}

func (f *fakeStore) ListProjects(context.Context) ([]string, error) { return f.projects, f.listErr }

func (f *fakeStore) ListObjects(_ context.Context, project string, kind core.Kind) ([]core.Object, error) {
	if kind != core.KindAlert {
		return nil, fmt.Errorf("kind %s", kind)
	}
	if project == "broken" {
		return nil, errors.New("database down")
	}
	return f.objects[project], nil
}

func (f *fakeStore) AlertStates(_ context.Context, project, alert string) ([]core.AlertState, error) {
	f.statesRead++
	if err := f.statesErr[project]; err != nil {
		return nil, err
	}
	var out []core.AlertState
	for _, s := range f.states[project] {
		if alert == "" || s.Alert == alert {
			out = append(out, s)
		}
	}
	return out, nil
}

func (f *fakeStore) PutAlertStates(ctx context.Context, states []core.AlertState, events []core.AlertEvent) error {
	f.puts++
	if err := ctx.Err(); err != nil { // as a database driver does
		return err
	}
	if err := f.putErr[states[0].Alert]; err != nil {
		return err
	}
	if f.states == nil {
		f.states = map[string][]core.AlertState{}
	}
	for _, s := range states {
		list := f.states[s.Project]
		i := slices.IndexFunc(list, func(x core.AlertState) bool { return x.Alert == s.Alert && x.Series == s.Series })
		if i < 0 {
			list = append(list, s)
		} else {
			list[i] = s
		}
		f.states[s.Project] = list
	}
	f.events = append(f.events, events...)
	return nil
}

func (f *fakeStore) Query(_ context.Context, _ string, q core.QuerySpec, _ time.Time) (*core.QueryResult, error) {
	f.queries = append(f.queries, q)
	return f.answer(q)
}

// stateOf is the stored state of one series, or a zero one.
func (f *fakeStore) stateOf(project, alert, series string) core.AlertState {
	for _, s := range f.states[project] {
		if s.Alert == alert && s.Series == series {
			return s
		}
	}
	return core.AlertState{}
}

type sent struct {
	project, channel string
	n                core.Notification
}

// fakeNotifier records each notification and answers errs[channel]. onNotify, when set, runs before it answers.
type fakeNotifier struct {
	sent     []sent
	errs     map[string]error
	onNotify func()
}

func (f *fakeNotifier) Notify(_ context.Context, project, channel string, n core.Notification) error {
	f.sent = append(f.sent, sent{project, channel, n})
	if f.onNotify != nil {
		f.onNotify()
	}
	return f.errs[channel]
}

func alertObject(name, spec string) core.Object {
	return core.Object{Project: "demo", Kind: core.KindAlert, Name: name, Version: 1, Spec: json.RawMessage(spec)}
}

func num(v float64) *float64 { return &v }

// result is a query answer of rows, each keys then values.
func result(rows ...core.QueryRow) *core.QueryResult {
	return &core.QueryResult{Rows: append([]core.QueryRow{}, rows...)}
}

func row(key string, values ...*float64) core.QueryRow {
	keys := []string{}
	if key != "" {
		keys = []string{key}
	}
	return core.QueryRow{Keys: keys, Values: values}
}

func discard() *slog.Logger { return slog.New(slog.DiscardHandler) }

const errorSpec = `{"measure":"error_rate","where":"operation:support.alert","window":"5m","condition":{"op":">","value":0.5},` +
	`"min_calls":5,"notify":["a","b"]}`

func TestPassFiresAndNotifies(t *testing.T) {
	st := &fakeStore{projects: []string{"demo"}, objects: map[string][]core.Object{"demo": {alertObject("support-errors", errorSpec)}},
		answer: func(core.QuerySpec) (*core.QueryResult, error) { return result(row("", num(0.8), num(10))), nil }}
	n := &fakeNotifier{errs: map[string]error{"b": errors.New("b answered 500")}}
	if err := Pass(context.Background(), st, n, t0, "", discard()); err != nil {
		t.Fatal(err)
	}

	if len(n.sent) != 2 || n.sent[0].channel != "a" || n.sent[1].channel != "b" {
		t.Fatalf("sent %+v, want one notification to a then b", n.sent)
	}
	for _, s := range n.sent {
		got := s.n
		if s.project != "demo" || got.Kind != "alert" || got.Title != "support-errors firing" ||
			got.Text != "error_rate > 0.5 over 5m where operation:support.alert: 0.8 (threshold 0.5)" ||
			got.Severity != "warning" || !got.At.Equal(t0) || got.Link != "/#/alerts/support-errors" {
			t.Errorf("notification %+v", got)
		}
		var data core.AlertData
		if err := json.Unmarshal(got.Data, &data); err != nil {
			t.Fatal(err)
		}
		if want := (core.AlertData{State: "firing", Alert: "support-errors", Measure: "error_rate", Value: 0.8, Threshold: 0.5}); data != want {
			t.Errorf("data %+v, want %+v", data, want)
		}
	}

	if st.puts != 1 || len(st.events) != 1 {
		t.Fatalf("%d puts, events %+v; want one put with one event", st.puts, st.events)
	}
	e := st.events[0]
	if e.From != "ok" || e.To != "firing" || e.Value != 0.8 || e.Threshold != 0.5 || !e.At.Equal(t0) || e.Project != "demo" ||
		e.Alert != "support-errors" || e.Series != "" || len(e.Channels) != 2 || e.Channels["a"] != "ok" || e.Channels["b"] != "b answered 500" {
		t.Fatalf("event %+v", e)
	}
	s := st.stateOf("demo", "support-errors", "")
	if s.State != "firing" || !s.Since.Equal(t0) || s.Value != 0.8 || s.Calls != 10 || !s.LastNotifiedAt.Equal(t0) {
		t.Fatalf("state %+v", s)
	}
}

func TestPassSecondProcessSendsNothing(t *testing.T) {
	st := &fakeStore{projects: []string{"demo"}, objects: map[string][]core.Object{"demo": {alertObject("support-errors", errorSpec)}},
		answer: func(core.QuerySpec) (*core.QueryResult, error) { return result(row("", num(0.8), num(10))), nil }}
	n := &fakeNotifier{}
	if err := Pass(context.Background(), st, n, t0, "", discard()); err != nil {
		t.Fatal(err)
	}
	// Another process runs the next pass at the same time, on the states the first one wrote.
	second := &fakeNotifier{}
	if err := Pass(context.Background(), st, second, t0, "", discard()); err != nil {
		t.Fatal(err)
	}
	if len(second.sent) != 0 || len(st.events) != 1 {
		t.Fatalf("the second pass sent %+v, events %+v; want nothing sent and the first pass's one event", second.sent, st.events)
	}
	if s := st.stateOf("demo", "support-errors", ""); s.State != "firing" || !s.LastNotifiedAt.Equal(t0) {
		t.Fatalf("state after the second pass %+v", s)
	}
}

func TestPassBySeries(t *testing.T) {
	spec := `{"measure":"errors","by":"vendor","window":"5m","condition":{"op":">","value":2},"min_calls":5,"notify":["a"]}`
	st := &fakeStore{projects: []string{"demo"}, objects: map[string][]core.Object{"demo": {alertObject("support-errors", spec)}},
		answer: func(core.QuerySpec) (*core.QueryResult, error) {
			return result(row("fake-a", num(8), num(10)), row("fake-b", num(1), num(10)), row("_other", num(9), num(10))), nil
		}}
	n := &fakeNotifier{}
	if err := Pass(context.Background(), st, n, t0, "", discard()); err != nil {
		t.Fatal(err)
	}
	if len(n.sent) != 1 || n.sent[0].n.Title != "support-errors firing (vendor fake-a)" ||
		n.sent[0].n.Text != "errors > 2 over 5m: 8 for vendor fake-a (threshold 2)" {
		t.Fatalf("sent %+v, want one firing notification for fake-a", n.sent)
	}
	var data core.AlertData
	if err := json.Unmarshal(n.sent[0].n.Data, &data); err != nil || data.Series != "fake-a" || data.State != "firing" {
		t.Fatalf("data %s: %v", n.sent[0].n.Data, err)
	}
	if len(st.events) != 1 || st.events[0].Series != "fake-a" {
		t.Fatalf("events %+v, want one for fake-a", st.events)
	}
	if a, b := st.stateOf("demo", "support-errors", "fake-a"), st.stateOf("demo", "support-errors", "fake-b"); a.State != "firing" || b.State != "ok" || b.Value != 1 {
		t.Fatalf("states fake-a %+v, fake-b %+v", a, b)
	}
	for _, s := range st.states["demo"] {
		if s.Series == "_other" || s.Series == "" {
			t.Fatalf("a state for series %q: %+v", s.Series, s)
		}
	}
}

// A stored series that is not ok is evaluated even when the query has no row for it: value 0 and calls 0.
func TestPassResolvesStoredSeries(t *testing.T) {
	spec := `{"measure":"errors","by":"vendor","window":"5m","condition":{"op":">","value":2},"min_calls":0,"notify":["a"]}`
	st := &fakeStore{projects: []string{"demo"}, objects: map[string][]core.Object{"demo": {alertObject("support-errors", spec)}},
		states: map[string][]core.AlertState{"demo": {
			{Project: "demo", Alert: "support-errors", Series: "fake-c", State: "firing", Since: t0.Add(-time.Hour), Value: 9, Calls: 10},
			{Project: "demo", Alert: "support-errors", Series: "fake-d", State: "ok", Since: t0.Add(-time.Hour), Value: 1, Calls: 10},
		}},
		answer: func(core.QuerySpec) (*core.QueryResult, error) { return result(), nil }}
	n := &fakeNotifier{}
	if err := Pass(context.Background(), st, n, t0, "", discard()); err != nil {
		t.Fatal(err)
	}
	if len(n.sent) != 1 || n.sent[0].n.Title != "support-errors resolved (vendor fake-c)" {
		t.Fatalf("sent %+v, want fake-c resolved", n.sent)
	}
	if len(st.events) != 1 || st.events[0].From != "firing" || st.events[0].To != "resolved" || st.events[0].Value != 0 {
		t.Fatalf("events %+v", st.events)
	}
	if c, d := st.stateOf("demo", "support-errors", "fake-c"), st.stateOf("demo", "support-errors", "fake-d"); c.State != "ok" ||
		c.Calls != 0 || d.Value != 1 || !d.Since.Equal(t0.Add(-time.Hour)) {
		t.Fatalf("fake-c %+v, fake-d %+v: fake-c resolves, fake-d (ok, no row) is not evaluated", c, d)
	}
}

func TestPassCompare(t *testing.T) {
	for _, c := range []struct {
		compare, against string
		shift            time.Duration
	}{
		{"previous", "the previous window", 5 * time.Minute},
		{"week", "the same window a week earlier", 7 * 24 * time.Hour},
	} {
		t.Run(c.compare, func(t *testing.T) {
			spec := `{"measure":"errors","window":"5m","compare":"` + c.compare + `","condition":{"op":">","value":20},"min_calls":5,"notify":["a"]}`
			previous := 10.0
			st := &fakeStore{projects: []string{"demo"}, objects: map[string][]core.Object{"demo": {alertObject("support-errors", spec)}},
				answer: func(q core.QuerySpec) (*core.QueryResult, error) {
					if q.Until.Equal(t0) {
						return result(row("", num(14.5), num(10))), nil
					}
					return result(row("", num(previous), num(3))), nil
				}}
			n := &fakeNotifier{}
			if err := Pass(context.Background(), st, n, t0, "", discard()); err != nil {
				t.Fatal(err)
			}
			if len(st.queries) != 2 {
				t.Fatalf("%d queries, want 2", len(st.queries))
			}
			cur, prev := st.queries[0], st.queries[1]
			if !cur.Since.Equal(t0.Add(-5*time.Minute)) || !cur.Until.Equal(t0) ||
				!prev.Since.Equal(t0.Add(-c.shift-5*time.Minute)) || !prev.Until.Equal(t0.Add(-c.shift)) {
				t.Fatalf("windows %v-%v and %v-%v", cur.Since, cur.Until, prev.Since, prev.Until)
			}
			want := "errors changed +45% against " + c.against + " (threshold > 20)"
			if len(n.sent) != 1 || n.sent[0].n.Text != want {
				t.Fatalf("sent %+v, want one with text %q", n.sent, want)
			}
			if s := st.stateOf("demo", "support-errors", ""); s.State != "firing" || s.Value != 45 || s.Calls != 10 {
				t.Fatalf("state %+v, want firing at 45 with the current window's 10 calls", s)
			}

			// A previous value of 0 decides nothing.
			previous = 0
			st.states, st.puts, n.sent = nil, 0, nil
			if err := Pass(context.Background(), st, n, t0, "", discard()); err != nil {
				t.Fatal(err)
			}
			if len(n.sent) != 0 || st.puts != 0 {
				t.Fatalf("previous 0: sent %+v, %d puts; want nothing", n.sent, st.puts)
			}
		})
	}
}

func TestPassOutage(t *testing.T) {
	spec := `{"measure":"calls","window":"10m","condition":{"op":"<","value":1},"min_calls":0,"notify":["a"],"severity":"critical"}`
	st := &fakeStore{projects: []string{"demo"}, objects: map[string][]core.Object{"demo": {alertObject("no-traffic", spec)}},
		answer: func(core.QuerySpec) (*core.QueryResult, error) { return result(), nil }}
	n := &fakeNotifier{}
	if err := Pass(context.Background(), st, n, t0, "", discard()); err != nil {
		t.Fatal(err)
	}
	if len(n.sent) != 1 || n.sent[0].n.Title != "no-traffic firing" || n.sent[0].n.Severity != "critical" ||
		n.sent[0].n.Text != "calls < 1 over 10m: 0 (threshold 1)" {
		t.Fatalf("sent %+v, want one critical firing", n.sent)
	}
	if q := st.queries[0]; !slices.Equal(q.Measures, []string{"calls"}) {
		t.Fatalf("measures %q, want calls once", q.Measures)
	}
}

func TestPassSkips(t *testing.T) {
	good := `{"measure":"errors","window":"5m","condition":{"op":">","value":2},"min_calls":0,"notify":["a"]}`
	st := &fakeStore{projects: []string{"broken", "demo"}, objects: map[string][]core.Object{"demo": {
		alertObject("a-disabled", `{"measure":"errors","window":"5m","condition":{"op":">","value":2},"disabled":true}`),
		alertObject("b-bad-where", `{"measure":"errors","where":"nope:1","window":"5m","condition":{"op":">","value":2}}`),
		alertObject("c-bad-spec", `{"measure":5}`),
		alertObject("d-db-down", `{"measure":"cost_usd","window":"5m","condition":{"op":">","value":2}}`),
		alertObject("e-good", good),
	}}, answer: func(q core.QuerySpec) (*core.QueryResult, error) {
		switch {
		case q.Where == "nope:1":
			return nil, core.Errorf(core.ErrInvalid, "unknown key nope")
		case q.Measures[0] == "cost_usd":
			return nil, errors.New("database down")
		}
		return result(row("", num(5), num(5))), nil
	}}
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	n := &fakeNotifier{}
	if err := Pass(context.Background(), st, n, t0, "", log); err != nil {
		t.Fatal(err)
	}
	if len(st.queries) != 3 {
		t.Fatalf("%d queries %+v, want 3: the disabled alert and the bad spec are not queried", len(st.queries), st.queries)
	}
	if len(n.sent) != 1 || n.sent[0].n.Title != "e-good firing" {
		t.Fatalf("sent %+v, want e-good to fire", n.sent)
	}
	for _, want := range []string{`"project":"broken"`, `"alert":"b-bad-where"`, `"alert":"c-bad-spec"`, `"alert":"d-db-down"`} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("no warning with %s in %s", want, logs.String())
		}
	}
	if strings.Contains(logs.String(), "a-disabled") || strings.Count(logs.String(), `"level":"WARN"`) != 4 {
		t.Errorf("logs %s: want four warnings, none for the disabled alert", logs.String())
	}

	// Only a failure to list projects fails the pass.
	st.listErr = errors.New("database down")
	if err := Pass(context.Background(), st, n, t0, "", log); err == nil {
		t.Fatal("ListProjects failed, Pass answered nil")
	}
}

func TestPassFirst100(t *testing.T) {
	var objs []core.Object
	for i := 100; i >= 0; i-- { // the store answers by name; the pass does not rely on it
		name := fmt.Sprintf("a%03d", i)
		objs = append(objs, alertObject(name, `{"measure":"errors","where":"`+name+`","window":"5m","condition":{"op":">","value":2},"min_calls":0}`))
	}
	st := &fakeStore{projects: []string{"demo"}, objects: map[string][]core.Object{"demo": objs},
		answer: func(core.QuerySpec) (*core.QueryResult, error) { return result(row("", num(1), num(1))), nil }}
	if err := Pass(context.Background(), st, &fakeNotifier{}, t0, "", discard()); err != nil {
		t.Fatal(err)
	}
	if len(st.queries) != 100 {
		t.Fatalf("%d queries, want 100", len(st.queries))
	}
	for _, q := range st.queries {
		if q.Where == "a100" {
			t.Fatal("the 101st alert by name was queried")
		}
	}
	if st.statesRead != 1 {
		t.Fatalf("states read %d times, want once per project", st.statesRead)
	}
}

func TestPassQueryShape(t *testing.T) {
	st := &fakeStore{projects: []string{"demo"}, objects: map[string][]core.Object{"demo": {
		alertObject("a", `{"measure":"error_rate","where":"operation:support.alert","window":"5m","condition":{"op":">","value":0.5}}`),
		alertObject("b", `{"measure":"cost_usd","by":"vendor","window":"1h","condition":{"op":">","value":10}}`),
	}}, answer: func(core.QuerySpec) (*core.QueryResult, error) { return result(), nil }}
	if err := Pass(context.Background(), st, &fakeNotifier{}, t0, "", discard()); err != nil {
		t.Fatal(err)
	}
	if len(st.queries) != 2 {
		t.Fatalf("%d queries, want 2", len(st.queries))
	}
	a, b := st.queries[0], st.queries[1]
	if a.Grain != "calls" || !slices.Equal(a.Measures, []string{"error_rate", "calls"}) || a.By != nil || a.Where != "operation:support.alert" ||
		a.Limit != 50 || !a.Since.Equal(t0.Add(-5*time.Minute)) || !a.Until.Equal(t0) || a.Compare != "" || a.Interval != "" {
		t.Errorf("error_rate query %+v", a)
	}
	if b.Grain != "attempts" || !slices.Equal(b.Measures, []string{"cost_usd", "calls"}) || !slices.Equal(b.By, []string{"vendor"}) ||
		b.Where != "" || b.Limit != 50 || !b.Since.Equal(t0.Add(-time.Hour)) || !b.Until.Equal(t0) {
		t.Errorf("cost_usd query %+v", b)
	}
}

// A measure neither grain knows still counts calls, so the query fails on the measure itself, not on a measure
// named "".
func TestAlertQueryUnknownMeasure(t *testing.T) {
	q := alertQuery(core.AlertSpec{Measure: "gone_measure", Window: "5m"}, t0.Add(-5*time.Minute), t0)
	if !slices.Equal(q.Measures, []string{"gone_measure", "calls"}) {
		t.Fatalf("measures %q, want [gone_measure calls]", q.Measures)
	}
}

// With BOBR_PUBLIC_URL set, a notification links to the alert's page under it, so a reader in Slack or a webhook
// receiver can open it.
func TestPassLinkPublicURL(t *testing.T) {
	for base, want := range map[string]string{
		"https://bobr.example.com/": "https://bobr.example.com/#/alerts/support-errors",
		"https://example.com/bobr":  "https://example.com/bobr/#/alerts/support-errors",
		"":                          "/#/alerts/support-errors",
	} {
		st := &fakeStore{projects: []string{"demo"}, objects: map[string][]core.Object{"demo": {alertObject("support-errors", errorSpec)}},
			answer: func(core.QuerySpec) (*core.QueryResult, error) { return result(row("", num(0.8), num(10))), nil }}
		n := &fakeNotifier{}
		if err := Pass(context.Background(), st, n, t0, base, discard()); err != nil {
			t.Fatal(err)
		}
		var links []string
		for _, s := range n.sent {
			links = append(links, s.n.Link)
		}
		if len(links) != 2 || links[0] != want || links[1] != want {
			t.Errorf("public URL %q: links %q, want two %q", base, links, want)
		}
	}
}

// An alert on a trace measure queries the measure's grain, and min_calls counts that grain's rows (acceptance step
// 13): tool error rate above 50% over 5 minutes where tool:refund, at least 1 call.
func TestPassTraceMeasure(t *testing.T) {
	spec := func(minCalls int) string {
		return `{"measure":"tool_error_rate","where":"tool:refund","window":"5m","condition":{"op":">","value":0.5},` +
			`"min_calls":` + fmt.Sprint(minCalls) + `,"for":"0s","notify":["a"]}`
	}
	answer := func(core.QuerySpec) (*core.QueryResult, error) { return result(row("", num(1.0), num(1))), nil }
	st := &fakeStore{projects: []string{"demo"}, objects: map[string][]core.Object{"demo": {alertObject("refund-errors", spec(1))}},
		answer: answer}
	n := &fakeNotifier{}
	if err := Pass(context.Background(), st, n, t0, "", discard()); err != nil {
		t.Fatal(err)
	}
	q := st.queries[0]
	if len(st.queries) != 1 || q.Grain != "spans" || !slices.Equal(q.Measures, []string{"tool_error_rate", "spans"}) ||
		q.Where != "tool:refund" || q.Limit != 50 || !q.Since.Equal(t0.Add(-5*time.Minute)) || !q.Until.Equal(t0) {
		t.Fatalf("queries %+v", st.queries)
	}
	if len(n.sent) != 1 || n.sent[0].n.Title != "refund-errors firing" ||
		n.sent[0].n.Text != "tool_error_rate > 0.5 over 5m where tool:refund: 1 (threshold 0.5)" {
		t.Fatalf("sent %+v, want one firing notification", n.sent)
	}
	if s := st.stateOf("demo", "refund-errors", ""); s.State != "firing" || s.Value != 1 || s.Calls != 1 {
		t.Fatalf("state %+v", s)
	}

	// With min_calls 2 the one span is too few: nothing changes.
	st = &fakeStore{projects: []string{"demo"}, objects: map[string][]core.Object{"demo": {alertObject("refund-errors", spec(2))}},
		answer: answer}
	n = &fakeNotifier{}
	if err := Pass(context.Background(), st, n, t0, "", discard()); err != nil {
		t.Fatal(err)
	}
	if len(n.sent) != 0 || len(st.events) != 0 || st.stateOf("demo", "refund-errors", "").State == "firing" {
		t.Fatalf("min_calls 2: sent %+v, events %+v", n.sent, st.events)
	}

	// An alert on a traces-grain measure counts traces.
	st = &fakeStore{projects: []string{"demo"}, objects: map[string][]core.Object{"demo": {alertObject("trace-cost",
		`{"measure":"trace_cost_usd","by":"user","window":"1h","condition":{"op":">","value":1}}`)}},
		answer: func(core.QuerySpec) (*core.QueryResult, error) { return result(), nil }}
	if err := Pass(context.Background(), st, &fakeNotifier{}, t0, "", discard()); err != nil {
		t.Fatal(err)
	}
	if q := st.queries[0]; q.Grain != "traces" || !slices.Equal(q.Measures, []string{"trace_cost_usd", "traces"}) || !slices.Equal(q.By, []string{"user"}) {
		t.Fatalf("trace_cost_usd query %+v", q)
	}
}

// A muted alert records its event with each channel's answer "muted" and sends nothing.
func TestPassMuted(t *testing.T) {
	until := t0.Add(time.Hour).Format(time.RFC3339)
	spec := `{"measure":"errors","window":"5m","condition":{"op":">","value":2},"min_calls":0,"notify":["a","b"],"muted_until":"` + until + `"}`
	st := &fakeStore{projects: []string{"demo"}, objects: map[string][]core.Object{"demo": {alertObject("support-errors", spec)}},
		answer: func(core.QuerySpec) (*core.QueryResult, error) { return result(row("", num(5), num(5))), nil }}
	n := &fakeNotifier{}
	if err := Pass(context.Background(), st, n, t0, "", discard()); err != nil {
		t.Fatal(err)
	}
	if len(n.sent) != 0 || len(st.events) != 1 || st.events[0].Channels["a"] != "muted" || st.events[0].Channels["b"] != "muted" {
		t.Fatalf("sent %+v, events %+v", n.sent, st.events)
	}
	if s := st.stateOf("demo", "support-errors", ""); s.State != "firing" || !s.LastNotifiedAt.IsZero() {
		t.Fatalf("state %+v", s)
	}
}

// A shutdown that lands while a channel delivers does not lose the state: the write does not end with the pass's
// context, so the next process reads firing and does not send the notification again.
func TestPassWritesAfterShutdown(t *testing.T) {
	st := &fakeStore{projects: []string{"demo"}, objects: map[string][]core.Object{"demo": {alertObject("support-errors", errorSpec)}},
		answer: func(core.QuerySpec) (*core.QueryResult, error) { return result(row("", num(0.8), num(10))), nil }}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	n := &fakeNotifier{onNotify: stop}
	if err := Pass(ctx, st, n, t0, "", discard()); err != nil {
		t.Fatal(err)
	}
	if len(n.sent) != 2 || len(st.events) != 1 {
		t.Fatalf("sent %d, events %+v; want both channels sent and the event written", len(n.sent), st.events)
	}
	if s := st.stateOf("demo", "support-errors", ""); s.State != "firing" || !s.LastNotifiedAt.Equal(t0) {
		t.Fatalf("state %+v, want firing and notified", s)
	}
	next := &fakeNotifier{}
	if err := Pass(context.Background(), st, next, t0.Add(time.Minute), "", discard()); err != nil || len(next.sent) != 0 {
		t.Fatalf("the next pass sent %+v (%v), want nothing", next.sent, err)
	}
}

// A channel's answer is kept as valid UTF-8 with no NUL byte, which Postgres refuses in jsonb, and at most 500 bytes,
// cut on a rune boundary.
func TestPassCleansAnswers(t *testing.T) {
	st := &fakeStore{projects: []string{"demo"}, objects: map[string][]core.Object{"demo": {alertObject("support-errors", errorSpec)}},
		answer: func(core.QuerySpec) (*core.QueryResult, error) { return result(row("", num(0.8), num(10))), nil }}
	long := "bad\x00answers\xff" + strings.Repeat("é", 400)
	n := &fakeNotifier{errs: map[string]error{"a": errors.New(long), "b": errors.New("b answered 500")}}
	if err := Pass(context.Background(), st, n, t0, "", discard()); err != nil {
		t.Fatal(err)
	}
	if len(st.events) != 1 {
		t.Fatalf("events %+v", st.events)
	}
	a := st.events[0].Channels["a"]
	if strings.ContainsRune(a, 0) || !utf8.ValidString(a) || len(a) > 500 || !strings.HasPrefix(a, "badanswers\uFFFDéé") ||
		len(a) < 498 {
		t.Fatalf("answer of a %q (%d bytes)", a, len(a))
	}
	if b := st.events[0].Channels["b"]; b != "b answered 500" {
		t.Fatalf("answer of b %q", b)
	}
}

// A store error on one alert's write or on a project's states skips only that alert or project.
func TestPassStoreErrors(t *testing.T) {
	spec := `{"measure":"errors","window":"5m","condition":{"op":">","value":2},"min_calls":0,"notify":["a"]}`
	five := func(core.QuerySpec) (*core.QueryResult, error) { return result(row("", num(5), num(5))), nil }
	st := &fakeStore{projects: []string{"demo"}, objects: map[string][]core.Object{"demo": {
		alertObject("a-write-fails", spec), alertObject("b-good", spec)}},
		putErr: map[string]error{"a-write-fails": errors.New("database down")}, answer: five}
	var logs bytes.Buffer
	if err := Pass(context.Background(), st, &fakeNotifier{}, t0, "", slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatal(err)
	}
	if st.stateOf("demo", "b-good", "").State != "firing" || st.stateOf("demo", "a-write-fails", "").State != "" {
		t.Fatalf("states %+v, want b-good written after a-write-fails failed", st.states)
	}
	if !strings.Contains(logs.String(), `"alert":"a-write-fails"`) {
		t.Errorf("no warning for a-write-fails in %s", logs.String())
	}

	// A project whose states cannot be read is skipped; the next project still runs.
	st = &fakeStore{projects: []string{"blind", "demo"}, objects: map[string][]core.Object{
		"blind": {alertObject("b-good", spec)}, "demo": {alertObject("b-good", spec)}},
		statesErr: map[string]error{"blind": errors.New("database down")}, answer: five}
	logs.Reset()
	if err := Pass(context.Background(), st, &fakeNotifier{}, t0, "", slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatal(err)
	}
	if len(st.queries) != 1 || st.stateOf("demo", "b-good", "").State != "firing" || len(st.states["blind"]) != 0 {
		t.Fatalf("%d queries, states %+v; want only demo evaluated", len(st.queries), st.states)
	}
	if !strings.Contains(logs.String(), `"project":"blind"`) {
		t.Errorf("no warning for project blind in %s", logs.String())
	}
}

func TestNumber(t *testing.T) {
	for v, want := range map[float64]string{0.8: "0.8", 5.2e6: "5200000", 1234567: "1234570", 0.000012345678: "0.0000123457",
		-45: "-45", 0: "0"} {
		if got := number(v); got != want {
			t.Errorf("number(%v) = %q, want %q", v, got, want)
		}
	}
}
