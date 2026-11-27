// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package alerts holds the A/B report hooks: Notify sends the alerts a report calls for, and AutoStop drains a
// treatment arm that broke a guardrail and stops its experiment. The report job calls both, Notify first, before
// it stores the report.
package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/core"
)

// notifyTimeout is the longest one channel's delivery of one alert may take. A var so a test can shorten it.
var notifyTimeout = 10 * time.Second

// maxErrorBytes is the most of a delivery error kept on the report.
const maxErrorBytes = 256

// Notify sends the A/B alerts a report calls for, once per experiment, phase and type, and records
// each on r.Alerts with every channel's delivery state.
//
// "Once" reads r.Alerts: the job starts each report of a phase with the alerts of the phase's newest stored
// report, so a type listed there was sent before, and Notify keeps no state of its own. Every delivery state is
// final: a channel that answered an error, ErrNotFound included, is recorded with it and not sent to again. Only
// an alert that the job's context ending (a shutdown) cut short before any channel had it is not recorded: the
// next round sends it, and no channel gets it twice.
type Notify struct{}

var _ ab.ReportHook = Notify{}

// alert is one alert due on a report.
type alert struct {
	typ, severity, title, text string
}

// AfterReport sends each alert due on r to every channel of the project's ab.notify and appends one
// core.ReportAlert per type to r.Alerts. A failed delivery is recorded, not returned. It returns an error when it
// cannot read the project's channels, and then records nothing, or when ctx ends: it then sends no further alert,
// and records the one it was sending only if a channel had it. A send that hit its own notifyTimeout is recorded
// as failed.
func (Notify) AfterReport(ctx context.Context, env ab.HookEnv, r *core.Report) error {
	due := dueAlerts(r)
	if len(due) == 0 {
		return nil
	}
	chans, err := channels(ctx, env.Store, r.Project)
	if err != nil {
		return fmt.Errorf("alerts of experiment %s: %w", r.Experiment, err)
	}
	ended := func() error { return fmt.Errorf("alerts of experiment %s: %w", r.Experiment, ctx.Err()) }
	for _, a := range due {
		if ctx.Err() != nil {
			return ended()
		}
		data, err := json.Marshal(struct {
			Experiment string `json:"experiment"`
			Phase      int    `json:"phase"`
			Type       string `json:"type"`
		}{r.Experiment, r.Phase, a.typ})
		if err != nil {
			return err
		}
		n := core.Notification{Kind: "ab", Title: a.title, Text: a.text, Severity: a.severity, At: r.ComputedAt,
			Link: "/#/experiments/" + url.PathEscape(r.Experiment), Data: data}
		deliveries := make([]core.AlertDelivery, 0, len(chans))
		for _, ch := range chans {
			deliveries = append(deliveries, deliver(ctx, env.Notifier, r.Project, ch, n))
		}
		if ctx.Err() != nil && !slices.ContainsFunc(deliveries, func(d core.AlertDelivery) bool { return d.Sent }) {
			return ended() // cut short before any channel had it: a canceled send is not a final failure
		}
		r.Alerts = append(r.Alerts, core.ReportAlert{Type: a.typ, At: r.ComputedAt, Channels: deliveries})
	}
	return nil
}

// deliver sends n to one channel, with a timeout of its own, and answers its delivery state.
func deliver(ctx context.Context, nt core.Notifier, project, channel string, n core.Notification) core.AlertDelivery {
	ctx, cancel := context.WithTimeout(ctx, notifyTimeout)
	defer cancel()
	d := core.AlertDelivery{Channel: channel}
	if err := nt.Notify(ctx, project, channel, n); err != nil {
		d.Error = cut(err.Error(), maxErrorBytes)
	} else {
		d.Sent = true
	}
	return d
}

// dueAlerts lists the alerts r calls for and does not list yet, in the order srm, decided, guardrail.
func dueAlerts(r *core.Report) []alert {
	sent := func(typ string) bool {
		return slices.ContainsFunc(r.Alerts, func(a core.ReportAlert) bool { return a.Type == typ })
	}
	head := fmt.Sprintf("Experiment %s on %s, phase %d: ", r.Experiment, r.Operation, r.Phase)
	var due []alert

	if st := r.SplitCheck.Status; (st == core.SplitMismatch || st == core.SplitLeak) && !sent(core.AlertSRM) {
		evidence := "-"
		if e := r.SplitCheck.Evidence; e != nil {
			evidence = fmt.Sprintf("%.2f", *e)
		}
		due = append(due, alert{typ: core.AlertSRM, severity: "warning",
			title: fmt.Sprintf("Experiment %s: split check %s", r.Experiment, st),
			text: head + fmt.Sprintf("the split check is %s (evidence %s). Check the callers before trusting this phase.",
				st, evidence)})
	}

	if len(r.Metrics) > 0 && !sent(core.AlertDecided) {
		primary := r.Metrics[0]
		var parts []string
		for _, c := range primary.Comparisons {
			if c.Variant == r.Control || c.Verdict == "" || c.Verdict == core.VerdictUndecided {
				continue
			}
			parts = append(parts, fmt.Sprintf("%s %s %s [%s, %s]", c.Variant, c.Verdict, num(c.Change), num(c.Low), num(c.High)))
		}
		if len(parts) > 0 {
			due = append(due, alert{typ: core.AlertDecided, severity: "info",
				title: fmt.Sprintf("Experiment %s: %s decided", r.Experiment, primary.Metric),
				text:  head + primary.Metric + " " + strings.Join(parts, "; ")})
		}
	}

	if broken := brokenGuardrails(r); len(broken) > 0 && !sent(core.AlertGuardrail) {
		// One part per arm, in report order: "<arm> broke a guardrail: <guardrail>; <guardrail>".
		var arms []string
		byArm := map[string][]string{}
		for _, g := range broken {
			if _, ok := byArm[g.Variant]; !ok {
				arms = append(arms, g.Variant)
			}
			byArm[g.Variant] = append(byArm[g.Variant], guardrailText(g, betterOf(r, g.Metric)))
		}
		parts := make([]string, 0, len(arms))
		for _, a := range arms {
			parts = append(parts, a+" broke a guardrail: "+strings.Join(byArm[a], "; "))
		}
		due = append(due, alert{typ: core.AlertGuardrail, severity: "warning",
			title: fmt.Sprintf("Experiment %s: guardrail %s broken", r.Experiment, broken[0].Metric),
			text:  head + strings.Join(parts, "; ")})
	}
	return due
}

// brokenGuardrails are r's broken guardrail results on a treatment arm, in report order. Task 03 marks a result
// broken; this reads the mark and never recomputes it.
func brokenGuardrails(r *core.Report) []core.GuardrailResult {
	var out []core.GuardrailResult
	for _, g := range r.Guardrails {
		if g.Broken && g.Variant != "" && g.Variant != r.Control {
			out = append(out, g)
		}
	}
	return out
}

// guardrailText is one guardrail result as "<metric> <change> [<low>, <high>], limit <limit>", such as
// "error_rate +0.25 [+0.13, +0.37], limit +0.02". The limit is the change max_worse allows in the bad direction:
// on a metric where higher is better (better is core.BetterHigher) it is negative, "outcome:reply -0.25 [-0.37,
// -0.13], limit -0.02". A relative one is in percent: "latency_ms +30% [+27%, +33%], limit +25%". A missing
// number prints as "-". The alert and the auto-stop reason both use it.
func guardrailText(g core.GuardrailResult, better string) string {
	show := num
	if g.Relative {
		show = func(v *float64) string {
			if v == nil || !finite(*v) {
				return "-"
			}
			return signed(*v*100) + "%"
		}
	}
	limit := g.MaxWorse
	if better == core.BetterHigher {
		limit = -limit
	}
	return fmt.Sprintf("%s %s [%s, %s], limit %s", g.Metric, show(g.Change), show(g.Low), show(g.High), show(&limit))
}

// betterOf is the direction of metric on r (core.BetterLower, BetterHigher or BetterNone), or "" when r has no
// result for it.
func betterOf(r *core.Report, metric string) string {
	i := slices.IndexFunc(r.Metrics, func(m core.MetricResult) bool { return m.Metric == metric })
	if i < 0 {
		return ""
	}
	return r.Metrics[i].Better
}

// num is signed(*v), or "-" for a missing number.
func num(v *float64) string {
	if v == nil || !finite(*v) {
		return "-"
	}
	return signed(*v)
}

// signed rounds v to 3 significant digits and prints it with no exponent, with a "+" before a value that is not
// negative: 0.25 is "+0.25", -0.0012 is "-0.0012", 12345 is "+12300".
func signed(v float64) string {
	if !finite(v) {
		return "-"
	}
	r, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'g', 3, 64), 64)
	if r == 0 {
		r = 0 // no "-0"
	}
	s := strconv.FormatFloat(r, 'f', -1, 64)
	if r >= 0 {
		s = "+" + s
	}
	return s
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// channels reads the project's ab.notify. No settings object, or no ab settings, is no channel. Any other error
// is returned.
func channels(ctx context.Context, st core.Store, project string) ([]string, error) {
	obj, err := st.GetObject(ctx, project, core.KindSettings, "project")
	if errors.Is(err, core.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var spec core.SettingsSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		return nil, fmt.Errorf("the settings of project %s: %w", project, err)
	}
	if spec.AB == nil {
		return nil, nil
	}
	return spec.AB.Notify, nil
}

// cut shortens s to at most n bytes, at a rune boundary.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
