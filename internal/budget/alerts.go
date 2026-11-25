// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/simple"
)

// The alerts job: every process notices the threshold and exhausted crossings in its own budget state,
// takes what Fire queued, claims each alert in budget_alerts and sends the ones it claimed. Only the
// claimer sends, so each crossing is sent once across every process, and never again.

func init() {
	register("alerts", 5*time.Second, true, func(ctx context.Context, s *Service, a *api.API) error {
		return s.alertRound(ctx, a.Parts().Notifier)
	})
}

// notifyTimeout is how long one channel may take to accept one notification.
const notifyTimeout = 10 * time.Second

// candidate is an alert a round may claim, with the end of its window (zero for total).
type candidate struct {
	alert core.BudgetAlert
	end   time.Time
}

// keyOf is the alert's key in the seen set: the same fields as the unique key of budget_alerts.
func keyOf(a core.BudgetAlert) fireKey {
	return fireKey{a.Kind, a.Project, a.Budget, a.DefHash, a.Bucket, a.WindowStart.UTC(), a.Fraction}
}

// alertRound notices crossings, takes what Fire queued, claims each and sends what it claimed.
//
// The seen set is s.fired, which Fire fills with what it queued: a crossing this process noticed and
// then claimed or lost joins it too, so a later round makes no database write for it. A claim that
// fails stays out of the set, and the next round notices the crossing again.
func (s *Service) alertRound(ctx context.Context, n core.Notifier) error {
	if s.store == nil {
		return nil
	}
	if n == nil {
		n = simple.Notifier{}
	}
	now := s.clock.Now()
	s.pruneSeen(now)

	cands := s.notice(now)
	if q, ok := s.alerter.(*queue); ok {
		if dropped := q.takeDropped(); dropped > 0 {
			s.log.Warn("budget: the alert queue was full, so its oldest alerts were dropped", "dropped", dropped)
		}
	}
	for _, a := range s.alerter.Take() {
		if a.FiredAt.IsZero() {
			a.FiredAt = now
		}
		cands = append(cands, candidate{alert: a, end: s.alertEnd(a)})
	}

	var claimed []core.BudgetAlert
	for _, c := range cands {
		if err := ctx.Err(); err != nil {
			return err
		}
		id, ok, err := s.store.ClaimAlert(ctx, c.alert)
		if err != nil {
			s.log.Warn("budget: claim alert", "budget", c.alert.Budget, "kind", c.alert.Kind, "err", err)
			continue
		}
		s.markSeen(keyOf(c.alert), c.end)
		if ok {
			c.alert.ID = id
			claimed = append(claimed, c.alert)
		}
	}
	for _, a := range claimed {
		s.send(ctx, n, a)
	}
	return nil
}

// notice answers a threshold candidate for each alert_at fraction a bucket's counted spend reached, and an
// exhausted candidate for each bucket at its limit, leaving out the ones in the seen set.
func (s *Service) notice(now time.Time) []candidate {
	var out []candidate
	add := func(v bucketView, kind core.BudgetAlertKind, fraction float64) {
		a := core.BudgetAlert{Project: v.Project, Budget: v.Budget, DefHash: v.DefHash, Bucket: v.Bucket, WindowStart: v.WindowStart,
			Kind: kind, Fraction: fraction, Spent: v.Counted, Limit: v.Limit, Metric: v.Spec.Metric, Mode: v.Spec.Mode, FiredAt: now}
		if !s.seen(keyOf(a)) {
			out = append(out, candidate{alert: a, end: v.WindowEnd})
		}
	}
	for _, p := range s.projects() {
		for _, v := range s.views(p, now) {
			if v.Limit <= 0 {
				continue
			}
			for _, f := range v.Spec.AlertAt {
				if v.Counted >= f*v.Limit {
					add(v, core.BudgetAlertThreshold, f)
				}
			}
			if v.Counted >= v.Limit {
				add(v, core.BudgetAlertExhausted, 0)
			}
		}
	}
	return out
}

// seen reports whether the key is in the seen set.
func (s *Service) seen(k fireKey) bool {
	s.fired.mu.Lock()
	defer s.fired.mu.Unlock()
	_, ok := s.fired.seen[k]
	return ok
}

// markSeen puts the key in the seen set until end (zero: for good).
func (s *Service) markSeen(k fireKey, end time.Time) {
	s.fired.mu.Lock()
	defer s.fired.mu.Unlock()
	if _, ok := s.fired.seen[k]; !ok {
		s.fired.seen[k] = end
	}
}

// pruneSeen drops the keys whose window ended.
func (s *Service) pruneSeen(now time.Time) {
	s.fired.mu.Lock()
	defer s.fired.mu.Unlock()
	for k, end := range s.fired.seen {
		if !end.IsZero() && !now.Before(end) {
			delete(s.fired.seen, k)
		}
	}
}

// alertEnd answers the end of a queued alert's window, as Fire reads it: the end of its budget's window,
// the end of the hour for vendor_billing, and else 32 days after the start, past any window that starts there.
func (s *Service) alertEnd(a core.BudgetAlert) time.Time {
	if a.Kind == core.BudgetAlertVendorBilling {
		return a.WindowStart.Add(time.Hour)
	}
	if a.Budget != "" {
		if spec, ok := s.budgetsOf(a.Project)[a.Budget]; ok {
			_, end := spec.WindowAt(a.WindowStart)
			return end
		}
	}
	return a.WindowStart.AddDate(0, 0, 32)
}

// send sends one claimed alert to its channels, each once, and records how that ended. It never sends the
// alert again, whatever the channels answered: a channel retries on its own. A panic is logged, and the
// round goes on to the next alert.
func (s *Service) send(ctx context.Context, n core.Notifier, a core.BudgetAlert) {
	defer func() {
		if p := recover(); p != nil {
			s.log.Error("budget: sending an alert panicked", "id", a.ID, "budget", a.Budget, "kind", a.Kind, "panic", fmt.Sprint(p))
		}
	}()
	channels, spec, err := s.channelsOf(a)
	if err != nil {
		s.log.Warn("budget: read the alert's channels", "id", a.ID, "budget", a.Budget, "kind", a.Kind, "err", err)
		s.markDelivered(ctx, a, nil, "channels: "+err.Error())
		return
	}
	if len(channels) == 0 {
		return // kept and shown, sent nowhere
	}
	note := notification(a, spec)
	var deliveredAt *time.Time
	var failures []string
	for _, ch := range channels {
		cctx, cancel := context.WithTimeout(ctx, notifyTimeout)
		err := n.Notify(cctx, a.Project, ch, note)
		cancel()
		if err != nil {
			failures = append(failures, ch+": "+err.Error())
			continue
		}
		if deliveredAt == nil {
			at := s.clock.Now()
			deliveredAt = &at
		}
	}
	s.markDelivered(ctx, a, deliveredAt, strings.Join(failures, "; "))
}

// markDelivered records the delivery; an error is logged at Warn.
func (s *Service) markDelivered(ctx context.Context, a core.BudgetAlert, at *time.Time, errText string) {
	if err := s.store.MarkAlertDelivered(ctx, a.ID, at, errText); err != nil {
		s.log.Warn("budget: record alert delivery", "id", a.ID, "budget", a.Budget, "kind", a.Kind, "err", err)
	}
}

// channelsOf answers the channels of an alert, and the spec of its budget (the zero spec when it has none).
// A budget alert goes to its budget's notify. A vendor_billing alert belongs to no budget: it goes to every
// channel any budget of the project names, sorted, each once.
func (s *Service) channelsOf(a core.BudgetAlert) ([]string, core.BudgetSpec, error) {
	if s.reg == nil {
		return nil, core.BudgetSpec{}, nil
	}
	snap, err := s.reg.Snapshot(a.Project)
	if err != nil {
		return nil, core.BudgetSpec{}, err
	}
	if a.Kind != core.BudgetAlertVendorBilling {
		spec := snap.Budgets[a.Budget]
		return spec.Notify, spec, nil
	}
	set := map[string]bool{}
	for _, spec := range snap.Budgets {
		for _, ch := range spec.Notify {
			set[ch] = true
		}
	}
	return slices.Sorted(maps.Keys(set)), core.BudgetSpec{}, nil
}

// notification is the message of one alert. spec is the alert's budget, for its window and split_by; the
// zero spec when it has none. The text holds the budget name, the bucket, numbers, dates, the model, the
// vendor and the key id, nothing else: a bucket value is a validated id, never request text.
func notification(a core.BudgetAlert, spec core.BudgetSpec) core.Notification {
	bucket := a.Bucket
	if bucket == "" {
		bucket = "all matching calls"
	}
	window := "window"
	switch spec.Window {
	case core.BudgetDay, core.BudgetWeek, core.BudgetMonth:
		window = string(spec.Window)
	}
	window += " starting " + a.WindowStart.UTC().Format("2006-01-02 15:04") + " UTC"
	spent := fmt.Sprintf("Budget %s has spent %s of %s for %s, in the %s.", a.Budget, amount(a.Metric, a.Spent), amount(a.Metric, a.Limit), bucket, window)

	severity, link := "warning", "#/budget/"+a.Budget
	var title, text string
	switch a.Kind {
	case core.BudgetAlertThreshold:
		title = fmt.Sprintf("Budget %s: %s at %d%%", a.Budget, bucket, int(math.Round(a.Fraction*100)))
		text = spent + " Open the budget to see which operations spend it."
	case core.BudgetAlertExhausted:
		title = fmt.Sprintf("Budget %s: %s reached its limit", a.Budget, bucket)
		text = spent + " Soft budgets send further calls to other vendors where they can; hard budgets block them."
	case core.BudgetAlertOver:
		title = fmt.Sprintf("Budget %s: %s is over its limit", a.Budget, bucket)
		text = spent + " Calls went ahead past the limit because no other vendor was left."
	case core.BudgetAlertBlocked:
		severity = "critical"
		title = fmt.Sprintf("Budget %s: %s blocked a call", a.Budget, bucket)
		text = spent + " This hard budget refuses calls until the window resets."
	case core.BudgetAlertSwitched:
		title = fmt.Sprintf("Budget %s: %s moved calls to %s", a.Budget, bucket, a.Model)
		text = spent + fmt.Sprintf(" Calls it covers now run on the cheaper model %s until the window resets.", a.Model)
	case core.BudgetAlertForecast:
		severity = "info"
		if a.RunsOutAt != nil {
			day := a.RunsOutAt.UTC().Format(time.DateOnly)
			title = fmt.Sprintf("Budget %s: %s runs out %s", a.Budget, bucket, day)
			text = fmt.Sprintf("At the rate of the last days, %s reaches its limit of %s on %s, before the window ends.", bucket, amount(a.Metric, a.Limit), day)
		} else {
			title = fmt.Sprintf("Budget %s: %s runs out before the window ends", a.Budget, bucket)
			text = fmt.Sprintf("At the rate of the last days, %s reaches its limit of %s before the window ends.", bucket, amount(a.Metric, a.Limit))
		}
	case core.BudgetAlertVendorBilling:
		severity, link = "critical", "#/capacity"
		key := a.KeyID
		if key == "" {
			key = "the operator's key"
		}
		title = fmt.Sprintf("Vendor %s is out of money", a.Vendor)
		text = fmt.Sprintf("Vendor %s answered that its account has no money left (%s). bobr skips it for 10 minutes, then tries once.", a.Vendor, key)
	case core.BudgetAlertUnbucketed:
		dims := "its split_by dimensions"
		if len(spec.SplitBy) > 0 {
			names := make([]string, len(spec.SplitBy))
			for i, d := range spec.SplitBy {
				names[i] = string(d)
			}
			dims = strings.Join(names, " and ")
		}
		title = fmt.Sprintf("Budget %s: calls fell in no bucket", a.Budget)
		text = fmt.Sprintf("A call's value for %s was too long or held characters a bucket cannot, or the budget reached 100,000 buckets in this window. "+
			"That call was not counted in a bucket of this budget.", dims)
	default:
		title = fmt.Sprintf("Budget %s: %s alert for %s", a.Budget, a.Kind, bucket)
		text = spent
	}
	if a.Mode == core.BudgetObserve {
		text += " (observe mode: no call was changed)"
	}
	data, _ := json.Marshal(a)
	return core.Notification{Kind: "budget", Title: title, Text: text, Severity: severity, At: a.FiredAt, Link: link, Data: data}
}

// amount shows a number in a budget's metric: $1.50, 1500 tokens, 12 calls. No metric reads as usd.
func amount(m core.BudgetMetric, x float64) string {
	switch m {
	case core.BudgetTokens:
		return strconv.FormatFloat(x, 'f', -1, 64) + " tokens"
	case core.BudgetCalls:
		return strconv.FormatFloat(x, 'f', -1, 64) + " calls"
	}
	return fmt.Sprintf("$%.2f", x)
}
