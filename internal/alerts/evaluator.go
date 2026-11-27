// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package alerts

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/analytics"
	"github.com/Ken-Technology/bobr/internal/core"
)

// Limits of a pass.
const (
	MaxAlerts = 100 // alerts of a project a pass evaluates: the first by name
	MaxSeries = 50  // series of an alert with by: the query's top keys
)

// otherKey is the key of the query's folded row, which is never a series.
const otherKey = "_other"

// writeTimeout bounds the write of an alert's states and events. The write does not end with the pass's context:
// once a notification is out, a shutdown must not lose the state that says so, or the next process sends it again.
const writeTimeout = 10 * time.Second

// maxAnswer caps a channel's answer as an event keeps it, in bytes.
const maxAnswer = 500

// Pass evaluates every alert of every project once, at now. Each alert is its own failure boundary: a spec that
// does not decode, a query error or a store error is logged at Warn and the pass goes on with the next alert. Pass
// answers an error only when it cannot list the projects. publicURL is BOBR_PUBLIC_URL: a notification's link to
// the alert's page starts with it, and is a path when it is "".
//
// For each alert it sends its notifications first, then writes its new states and events in one PutAlertStates,
// so a process that runs the next pass reads them, makes the same decisions and sends nothing twice.
func Pass(ctx context.Context, st core.Store, n core.Notifier, now time.Time, publicURL string, log *slog.Logger) error {
	projects, err := st.ListProjects(ctx)
	if err != nil {
		return fmt.Errorf("alerts: list projects: %w", err)
	}
	for _, project := range projects {
		if ctx.Err() != nil {
			return nil // stopping
		}
		passProject(ctx, st, n, project, now, publicURL, log)
	}
	return nil
}

// firstAlerts sorts alert objects by name and returns the ones a pass evaluates: the first MaxAlerts.
func firstAlerts(objs []core.Object) []core.Object {
	objs = slices.Clone(objs)
	slices.SortFunc(objs, func(a, b core.Object) int { return cmp.Compare(a.Name, b.Name) })
	return objs[:min(len(objs), MaxAlerts)]
}

// passProject evaluates the alerts of one project.
func passProject(ctx context.Context, st core.Store, n core.Notifier, project string, now time.Time, publicURL string, log *slog.Logger) {
	objs, err := st.ListObjects(ctx, project, core.KindAlert)
	if err != nil {
		log.Warn("alerts: cannot read the alerts", "project", project, "err", err)
		return
	}
	objs = firstAlerts(objs)
	if len(objs) == 0 {
		return
	}
	states, err := st.AlertStates(ctx, project, "")
	if err != nil {
		log.Warn("alerts: cannot read the alert states", "project", project, "err", err)
		return
	}
	stored := map[string]map[string]core.AlertState{}
	for _, s := range states {
		if stored[s.Alert] == nil {
			stored[s.Alert] = map[string]core.AlertState{}
		}
		stored[s.Alert][s.Series] = s
	}
	for _, obj := range objs {
		if ctx.Err() != nil {
			return
		}
		if err := evaluate(ctx, st, n, project, obj, stored[obj.Name], now, publicURL); err != nil {
			log.Warn("alerts: alert skipped this pass", "project", project, "alert", obj.Name, "err", err)
		}
	}
}

// evaluate runs one alert: its query, each series' step, the notifications, then one write of its states and events.
func evaluate(ctx context.Context, st core.Store, n core.Notifier, project string, obj core.Object,
	stored map[string]core.AlertState, now time.Time, publicURL string) error {
	v, err := core.DecodeSpec(core.KindAlert, obj.Spec)
	if err != nil {
		return err
	}
	spec := *v.(*core.AlertSpec)
	if spec.Disabled {
		return nil
	}
	window, err := time.ParseDuration(spec.Window)
	if err != nil {
		return fmt.Errorf("window must be a duration, got %q", spec.Window)
	}
	r, err := RuleOf(spec, now)
	if err != nil {
		return err
	}
	readings, err := observe(ctx, st, project, spec, window, now)
	if err != nil {
		return err
	}

	// The series: the query's rows and, with by, every stored series that is not ok, so it can resolve.
	series := []string{""}
	if spec.By != "" {
		series = series[:0]
		for s := range readings.current {
			series = append(series, s)
		}
		for s, state := range stored {
			if state.State != StateOK {
				if _, ok := readings.current[s]; !ok {
					series = append(series, s)
				}
			}
		}
		slices.Sort(series)
	}

	var states []core.AlertState
	var events []core.AlertEvent
	for _, s := range series {
		prev, ok := stored[s]
		if !ok {
			prev = core.AlertState{Project: project, Alert: obj.Name, Series: s}
		}
		step := Next(prev, r, readings.of(s), now)
		if !step.Decided {
			continue
		}
		answers := map[string]string{}
		switch {
		case step.Notify != "":
			answers = send(ctx, n, project, obj.Name, spec, s, step, now, publicURL)
		case step.Muted:
			for _, ch := range spec.Notify {
				answers[ch] = "muted"
			}
		}
		if step.Event != nil {
			step.Event.Channels = answers
			events = append(events, *step.Event)
		}
		states = append(states, step.State)
	}
	if len(states) == 0 {
		return nil
	}
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
	defer cancel()
	return st.PutAlertStates(wctx, states, events)
}

// Belongs reports whether a stored series is one of an alert whose by is by: without by only the series "", with by
// any series ("" too: a call with no value for the by dimension has the key ""). A series written before by was
// removed no longer belongs: a pass never evaluates it, so the route and the gauge leave it out.
func Belongs(by, series string) bool {
	return by != "" || series == ""
}

// readings are one alert's query results: the current window's series and, with compare, the earlier window's.
type readings struct {
	current  map[string]Observation
	previous map[string]Observation // nil without compare
}

// of is what series s reads: a series with no row has value 0 and calls 0. With compare, the value is the percent
// change against the earlier window, and a previous value of 0 or none gives no decision.
func (r readings) of(s string) Observation {
	o, ok := r.current[s]
	if !ok {
		o = Observation{OK: true}
	}
	if r.previous == nil || !o.OK {
		return o
	}
	p, ok := r.previous[s]
	if !ok || !p.OK || p.Value == 0 {
		return Observation{Calls: o.Calls}
	}
	return Observation{Value: (o.Value - p.Value) / p.Value * 100, Calls: o.Calls, OK: true}
}

// observe runs the alert's query over its window and, with compare, over the earlier window.
func observe(ctx context.Context, st core.Store, project string, spec core.AlertSpec, window time.Duration, now time.Time) (readings, error) {
	var r readings
	var err error
	if r.current, err = read(ctx, st, project, spec, now.Add(-window), now, now); err != nil {
		return readings{}, err
	}
	if spec.Compare == "" {
		return r, nil
	}
	shift := window
	if spec.Compare == "week" {
		shift = 7 * 24 * time.Hour
	}
	if r.previous, err = read(ctx, st, project, spec, now.Add(-shift-window), now.Add(-shift), now); err != nil {
		return readings{}, err
	}
	return r, nil
}

// alertQuery is the analytics query of an alert over [since, until), at the measure's grain (analytics.AlertGrain):
// its measure and the measure that counts the grain's rows (calls, traces or spans), by its by, filtered by its
// where (Store.Query parses it), the top MaxSeries keys. A measure neither grain knows counts calls, so the query
// fails on the measure itself.
func alertQuery(spec core.AlertSpec, since, until time.Time) core.QuerySpec {
	grain, count, ok := analytics.AlertGrain(spec.Measure)
	if !ok {
		count = "calls"
	}
	q := core.QuerySpec{Grain: grain, Measures: []string{spec.Measure}, Where: spec.Where, Since: since, Until: until, Limit: MaxSeries}
	if spec.Measure != count {
		q.Measures = append(q.Measures, count)
	}
	if spec.By != "" {
		q.By = []string{spec.By}
	}
	return q
}

// read runs one window's query at now and returns each series' reading. The folded row is not a series.
func read(ctx context.Context, st core.Store, project string, spec core.AlertSpec, since, until, now time.Time) (map[string]Observation, error) {
	q := alertQuery(spec, since, until)
	res, err := st.Query(ctx, project, q, now)
	if err != nil {
		return nil, err
	}
	callsAt := len(q.Measures) - 1 // the count measure is last, or the measure itself
	out := map[string]Observation{}
	for _, row := range res.Rows {
		key := ""
		if spec.By != "" {
			if len(row.Keys) == 0 || row.Keys[0] == otherKey {
				continue
			}
			key = row.Keys[0]
		}
		var o Observation
		if len(row.Values) > 0 && row.Values[0] != nil {
			o.Value, o.OK = *row.Values[0], true
		}
		if len(row.Values) > callsAt && row.Values[callsAt] != nil {
			o.Calls = int64(math.Round(*row.Values[callsAt]))
		}
		out[key] = o
	}
	return out, nil
}

// send sends one notification to each channel of the alert, one after another, and returns what each answered:
// "ok" or the error's text. A failing channel never stops the rest.
func send(ctx context.Context, n core.Notifier, project, name string, spec core.AlertSpec, series string, step Step, now time.Time,
	publicURL string) map[string]string {
	data, _ := json.Marshal(core.AlertData{State: step.Notify, Alert: name, Series: series, Measure: spec.Measure,
		Value: step.State.Value, Threshold: spec.Condition.Value})
	title := name + " " + step.Notify
	if series != "" {
		title += " (" + spec.By + " " + series + ")"
	}
	msg := core.Notification{Kind: "alert", Title: title, Text: describe(spec, series, step.State.Value),
		Severity: cmp.Or(spec.Severity, "warning"), At: now, Link: strings.TrimRight(publicURL, "/") + "/#/alerts/" + url.PathEscape(name),
		Data: data}
	answers := make(map[string]string, len(spec.Notify))
	for _, ch := range spec.Notify {
		if _, done := answers[ch]; done {
			continue
		}
		answers[ch] = "ok"
		if err := n.Notify(ctx, project, ch, msg); err != nil {
			answers[ch] = answerOf(err)
		}
	}
	return answers
}

// answerOf is a channel's error as an event keeps it: valid UTF-8 with no NUL byte, which Postgres refuses in
// jsonb, and at most maxAnswer bytes.
func answerOf(err error) string {
	s := strings.ReplaceAll(strings.ToValidUTF8(err.Error(), "\uFFFD"), "\x00", "")
	if len(s) > maxAnswer {
		s = strings.ToValidUTF8(s[:maxAnswer], "") // drops a rune the cut split
	}
	return s
}

// describe is the rule in words, the value and the threshold:
// "error_rate > 0.5 over 5m where operation:support.alert: 0.8 for vendor fake-a (threshold 0.5)", or with compare
// "error_rate changed +45% against the previous window (threshold > 20)".
func describe(spec core.AlertSpec, series string, value float64) string {
	where, of := "", ""
	if spec.Where != "" {
		where = " where " + spec.Where
	}
	if series != "" {
		of = " for " + spec.By + " " + series
	}
	threshold := number(spec.Condition.Value)
	if spec.Compare == "" {
		return fmt.Sprintf("%s %s %s over %s%s: %s%s (threshold %s)", spec.Measure, spec.Condition.Op, threshold, spec.Window,
			where, number(value), of, threshold)
	}
	against := "the previous window"
	if spec.Compare == "week" {
		against = "the same window a week earlier"
	}
	change := number(math.Round(value*10) / 10)
	if value >= 0 {
		change = "+" + change
	}
	return fmt.Sprintf("%s changed %s%% against %s%s%s (threshold %s %s)", spec.Measure, change, against, where, of,
		spec.Condition.Op, threshold)
}

// number writes a value short and without an exponent: at most six significant digits, so 5200000, not 5.2e+06.
func number(v float64) string {
	short, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'g', 6, 64), 64)
	return strconv.FormatFloat(short, 'f', -1, 64)
}
