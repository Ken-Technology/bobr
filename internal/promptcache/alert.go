// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

// Cache task 22: the alerter (spec 4.11). It keeps each cache event once in cache_alerts, sends it to the
// channels the project names in cache_notify, records what each channel answered, and lists the events.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

const (
	alertKind          = "cache"            // the notification's Kind
	alertLink          = "#/prompt-cache"   // the Prompt cache screen
	alertNotifyTimeout = core.NotifyTimeout // one channel's send, its own tries included
	alertStoreTimeout  = 5 * time.Second    // storing the answers, past a stopping round
	alertMaxError      = 500                // bytes of a channel's error kept on the event
	alertListDefault   = 100
	alertListMax       = 1000
	alertNoNotifier    = "this server has no notifier"
)

// Alerts claims cache events in cache_alerts, sends each new one to the channels the project names in
// cache_notify, and lists them. It is the cache's Alerter and its core.CacheAlerts service.
type Alerts struct {
	store core.CacheAlertStore
	reg   interface {
		Snapshot(project string) (*core.Snapshot, error)
	}
	clock core.Clock
	log   *slog.Logger
}

var (
	_ Alerter          = (*Alerts)(nil)
	_ core.CacheAlerts = (*Alerts)(nil)
)

// NewAlerts builds the alerter. reg is the registry (p.Registry in wire.go): Raise reads cache_notify from it.
func NewAlerts(st core.CacheAlertStore, reg interface {
	Snapshot(project string) (*core.Snapshot, error)
}, clock core.Clock, log *slog.Logger) *Alerts {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Alerts{store: st, reg: reg, clock: clock, log: log}
}

// alertSeverity is the severity of each event type; a type not in it is not a cache event.
var alertSeverity = map[core.CacheAlertType]string{
	core.AlertBelowPrediction: "warning",
	core.AlertTierChanged:     "info",
	core.AlertPlanChanged:     "info",
	core.AlertPlanReverted:    "warning",
}

// Raise keeps ev once per (project, type, operation, variant, vendor, day) and, when this call claimed it, sends
// it to each cache_notify channel through n and stores what each answered. claimed reports that this call
// claimed it, also when storing the answers then failed. It returns an error only when it could not read
// the settings, claim the event or store the answers; a channel that fails is kept on the event, never
// returned.
func (a *Alerts) Raise(ctx context.Context, n core.Notifier, ev core.CacheAlert) (bool, error) {
	if err := alertCheck(&ev, a.clock.Now()); err != nil {
		return false, err
	}
	body, err := alertBody(ev)
	if err != nil {
		return false, err
	}
	if ev.Body, err = json.Marshal(body); err != nil {
		return false, fmt.Errorf("cache alert %s for %s: encode the body: %w", ev.Type, ev.Operation, err)
	}

	// The channels are read before the claim: when they cannot be read, nothing is claimed and the next round
	// raises the event again. Once claimed, the event is sent once.
	snap, err := a.reg.Snapshot(ev.Project)
	if err != nil {
		return false, fmt.Errorf("cache alert %s for %s: read the settings of project %s: %w", ev.Type, ev.Operation, ev.Project, err)
	}
	var spec *core.SettingsSpec
	if snap != nil {
		spec = &snap.Settings
	}
	channels := spec.CacheLimits().Notify

	id, claimed, err := a.store.ClaimCacheAlert(ctx, ev)
	if err != nil {
		return false, fmt.Errorf("cache alert %s for %s: claim it: %w", ev.Type, ev.Operation, err)
	}
	if !claimed {
		return false, nil
	}

	msg := core.Notification{Kind: alertKind, Title: alertTitle(ev), Text: alertText(ev, body),
		Severity: alertSeverity[ev.Type], At: ev.CreatedAt, Link: alertLink, Data: ev.Body}
	delivered := make(map[string]core.CacheAlertDelivery, len(channels))
	states := make([]string, 0, len(channels))
	for _, ch := range channels {
		d := a.send(ctx, n, ev.Project, ch, msg)
		delivered[ch] = d
		states = append(states, ch+"="+d.State)
	}
	if len(channels) > 0 {
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), alertStoreTimeout)
		err := a.store.SetCacheAlertDelivered(sctx, id, delivered)
		cancel()
		if err != nil {
			return true, fmt.Errorf("cache alert %s for %s: store what the channels answered: %w", ev.Type, ev.Operation, err)
		}
	}
	a.log.Info("cache alert", "project", ev.Project, "type", string(ev.Type), "operation", ev.Operation,
		"variant", ev.Variant, "day", ev.Day.Format(time.DateOnly), "delivered", strings.Join(states, ","))
	return true, nil
}

// send sends msg to one channel and says what it answered: sent, not_found (no such channel, or no notifier)
// or failed. A failure is not retried here: the channels retry on their own.
func (a *Alerts) send(ctx context.Context, n core.Notifier, project, channel string, msg core.Notification) core.CacheAlertDelivery {
	if n == nil {
		return core.CacheAlertDelivery{State: "not_found", Error: alertNoNotifier, At: a.clock.Now().UTC()}
	}
	nctx, cancel := context.WithTimeout(ctx, alertNotifyTimeout)
	err := n.Notify(nctx, project, channel, msg)
	cancel()
	d := core.CacheAlertDelivery{State: "sent", At: a.clock.Now().UTC()}
	switch {
	case err == nil:
	case errors.Is(err, core.ErrNotFound):
		d.State, d.Error = "not_found", alertCut(err.Error())
	default:
		d.State, d.Error = "failed", alertCut(err.Error())
	}
	return d
}

// List reads the project's events, newest first.
func (a *Alerts) List(ctx context.Context, in core.CacheAlertsInput) ([]core.CacheAlert, error) {
	if in.Project == "" {
		return nil, core.Errorf(core.ErrInvalid, "cache alerts: the project is required")
	}
	limit := in.Limit
	if limit <= 0 {
		limit = alertListDefault
	}
	limit = min(limit, alertListMax)
	return a.store.ListCacheAlerts(ctx, in.Project, in.Operation, in.Since, limit)
}

// alertCheck refuses an event with no project, operation or day, or a type that is not a cache event. It sets the
// day to its UTC midnight and a zero CreatedAt to now.
func alertCheck(ev *core.CacheAlert, now time.Time) error {
	switch {
	case ev.Project == "":
		return core.Errorf(core.ErrInvalid, "cache alert: the project is required")
	case alertSeverity[ev.Type] == "":
		return core.Errorf(core.ErrInvalid, "cache alert: type %q is not a cache alert type", ev.Type)
	case ev.Operation == "":
		return core.Errorf(core.ErrInvalid, "cache alert %s: the operation is required", ev.Type)
	case ev.Day.IsZero():
		return core.Errorf(core.ErrInvalid, "cache alert %s for %s: the day is required", ev.Type, ev.Operation)
	}
	d := ev.Day.UTC()
	ev.Day = time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)
	if ev.CreatedAt.IsZero() {
		ev.CreatedAt = now
	}
	ev.CreatedAt = ev.CreatedAt.UTC()
	return nil
}

// alertBody is the event's body as an object (empty is {}), with type, operation, variant and day set from the
// event and every other key the raiser wrote kept as it was. Anything but a JSON object is ErrInvalid.
func alertBody(ev core.CacheAlert) (map[string]json.RawMessage, error) {
	var body map[string]json.RawMessage
	if len(ev.Body) == 0 {
		body = map[string]json.RawMessage{}
	} else if err := json.Unmarshal(ev.Body, &body); err != nil || body == nil {
		return nil, core.Errorf(core.ErrInvalid, "cache alert %s for %s: the body must be a JSON object", ev.Type, ev.Operation)
	}
	for k, v := range map[string]string{"type": string(ev.Type), "operation": ev.Operation, "variant": ev.Variant,
		"day": ev.Day.Format(time.DateOnly)} {
		b, _ := json.Marshal(v) // a string always encodes
		body[k] = b
	}
	return body, nil
}

// alertTitle is "<type>: <operation>", with " (variant <v>)" when the variant is set.
func alertTitle(ev core.CacheAlert) string {
	return string(ev.Type) + ": " + ev.Operation + alertVariant(ev)
}

// alertVariant is " (variant <v>)", or "" with no variant.
func alertVariant(ev core.CacheAlert) string {
	if ev.Variant == "" {
		return ""
	}
	return " (variant " + ev.Variant + ")"
}

// alertText is the notification's plain text: what happened and what to look at, from the body's keys when
// present. It names shares, tiers and plan ids only, never text a call carried.
func alertText(ev core.CacheAlert, body map[string]json.RawMessage) string {
	op, day := ev.Operation, ev.Day.Format(time.DateOnly)
	opv := op + alertVariant(ev)
	history := " Run bobr cache plan history --op " + op + "."
	switch ev.Type {
	case core.AlertBelowPrediction:
		from := "the prompt cache"
		if v := alertString(body, "vendor"); v != "" {
			from += " of " + v
		}
		return fmt.Sprintf("Operation %s read %s of its prompt tokens from %s on %s, against %s predicted. "+
			"Run bobr cache report --op %s, and bobr cache explain on a call that read nothing.",
			opv, alertShare(body, "achieved_read"), from, day, alertShare(body, "predicted_read"), op)
	case core.AlertTierChanged:
		return fmt.Sprintf("Operation %s moved from tier %s to tier %s on %s. Run bobr cache report --op %s.",
			opv, alertTier(body, "old_tier"), alertTier(body, "new_tier"), day, op)
	case core.AlertPlanChanged:
		plan := "a new prompt-cache plan"
		if id := alertInt(body, "new_plan_id"); id > 0 {
			plan = fmt.Sprintf("prompt-cache plan %d", id)
		}
		before := "where no plan was in force"
		if id := alertInt(body, "old_plan_id"); id > 0 {
			before = fmt.Sprintf("in place of plan %d", id)
		}
		return fmt.Sprintf("bobr put %s in force for operation %s on %s, %s, expecting %s of prompt tokens read from the cache.",
			plan, opv, day, before, alertShare(body, "expected_read_share")) + history
	case core.AlertPlanReverted:
		from, undone := "its prompt-cache plan", "that plan"
		if id := alertInt(body, "old_plan_id"); id > 0 {
			from, undone = fmt.Sprintf("prompt-cache plan %d", id), fmt.Sprintf("plan %d", id)
		}
		to, under := "no plan", "with no plan"
		if id := alertInt(body, "new_plan_id"); id > 0 {
			to, under = fmt.Sprintf("plan %d", id), fmt.Sprintf("under plan %d", id)
		}
		return fmt.Sprintf("bobr went back from %s to %s for operation %s on %s: %s read %s of prompt tokens from the cache, against %s %s.",
			from, to, opv, day, undone, alertShare(body, "achieved_read"), alertShare(body, "before_read"), under) + history
	}
	return fmt.Sprintf("Operation %s raised %s on %s.", opv, ev.Type, day) // not reached: alertCheck knows the four types
}

// alertShare is the body's share at key as a whole percent ("82%"), or "an unknown share" when it is missing.
func alertShare(body map[string]json.RawMessage, key string) string {
	var v *float64
	if raw, ok := body[key]; !ok || json.Unmarshal(raw, &v) != nil || v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) {
		return "an unknown share"
	}
	return fmt.Sprintf("%d%%", int64(math.Round(*v*100)))
}

// alertTier is the body's tier at key, or "unknown" when it is missing.
func alertTier(body map[string]json.RawMessage, key string) string {
	if s := alertString(body, key); s != "" {
		return s
	}
	return "unknown"
}

// alertString is the body's string at key, "" when it is missing or not a string.
func alertString(body map[string]json.RawMessage, key string) string {
	var s string
	if raw, ok := body[key]; ok && json.Unmarshal(raw, &s) == nil {
		return s
	}
	return ""
}

// alertInt is the body's whole number at key, 0 when it is missing or not a number.
func alertInt(body map[string]json.RawMessage, key string) int64 {
	var n int64
	if raw, ok := body[key]; ok && json.Unmarshal(raw, &n) == nil {
		return n
	}
	return 0
}

// alertCut is s cut to 500 bytes at a rune boundary.
func alertCut(s string) string {
	if len(s) <= alertMaxError {
		return s
	}
	i := alertMaxError
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i]
}
