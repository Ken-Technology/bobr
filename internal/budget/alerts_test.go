// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/simple"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// sentNote is one Notify call.
type sentNote struct {
	channel string
	note    core.Notification
}

// recNotifier records every Notify call and answers err, when set, for every channel.
type recNotifier struct {
	mu   sync.Mutex
	sent []sentNote
	err  error
}

func (r *recNotifier) Notify(ctx context.Context, project, channel string, n core.Notification) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent = append(r.sent, sentNote{channel, n})
	return r.err
}

// take returns the calls since the last take.
func (r *recNotifier) take() []sentNote {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.sent
	r.sent = nil
	return out
}

// alertTime is the fake clock's time in every alerts test: in the March 2026 window of a monthly budget.
var alertTime = time.Date(2026, 3, 11, 12, 0, 0, 0, time.UTC)

// alertDB opens a store on a fresh database with project demo holding vendors fake-a and fake-b, model
// small-1, group support, operation support.reply and the budgets given as JSON specs by name.
func alertDB(t *testing.T, budgets map[string]string) *store.PG {
	t.Helper()
	ctx := context.Background()
	st := testdb.Store(t)
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_demo"}
	if _, err := st.CreateProject(ctx, "demo", admin, "hash-demo", false); err != nil {
		t.Fatal(err)
	}
	type obj struct {
		kind       core.Kind
		name, spec string
	}
	objs := []obj{
		{core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`},
		{core.KindVendor, "fake-b", `{"adapter":"anthropic","base_url":"http://127.0.0.1:9"}`},
		{core.KindModel, "small-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]},{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`},
		{core.KindGroup, "support", `{}`},
		{core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1"}}`},
	}
	for _, name := range slices.Sorted(maps.Keys(budgets)) {
		objs = append(objs, obj{core.KindBudget, name, budgets[name]})
	}
	for _, o := range objs {
		in := core.PutObject{Project: "demo", Kind: o.kind, Name: o.name, Spec: json.RawMessage(o.spec), Reason: "test", Actor: "admin", ActorKind: "key"}
		if _, _, err := st.Put(ctx, in); err != nil {
			t.Fatalf("put %s %s: %v", o.kind, o.name, err)
		}
	}
	return st
}

// alertService is one process's Service on st, with its own registry, at the fake clock.
func alertService(st *store.PG, clock *fakeClock) *Service {
	reg := registry.New(st, time.Hour, slog.New(slog.DiscardHandler))
	return New(Options{Store: st, Registry: reg, Clock: clock, Node: core.NewID()})
}

// alertEnv is one Service on a real store, with a recording notifier.
type alertEnv struct {
	st    *store.PG
	clock *fakeClock
	s     *Service
	n     *recNotifier
}

func newAlertEnv(t *testing.T, budgets map[string]string) *alertEnv {
	t.Helper()
	st := alertDB(t, budgets)
	clock := &fakeClock{t: alertTime}
	return &alertEnv{st: st, clock: clock, s: alertService(st, clock), n: &recNotifier{}}
}

// count stores one trusted gateway row on fake-a costing cost, for tenant, then refreshes each service's state.
func (e *alertEnv) count(t *testing.T, tenant string, cost float64, services ...*Service) {
	t.Helper()
	id := core.NewID()
	row := core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: e.clock.Now(), Operation: "support.reply", Group: "support",
		Variant: "default", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", VendorModel: "small-1", Status: "ok",
		Tenant: tenant, CostUSD: cost, CostSource: core.CostPriceTable, Trusted: true, Source: core.SourceGateway}
	if _, err := e.st.InsertCalls(context.Background(), []core.CallRow{row}); err != nil {
		t.Fatal(err)
	}
	for _, s := range append([]*Service{e.s}, services...) {
		if err := s.refresh(context.Background()); err != nil {
			t.Fatalf("refresh: %v", err)
		}
	}
}

// round runs one alerts round of the env's service with its notifier and answers what it sent.
func (e *alertEnv) round(t *testing.T) []sentNote {
	t.Helper()
	if err := e.s.alertRound(context.Background(), e.n); err != nil {
		t.Fatalf("alert round: %v", err)
	}
	return e.n.take()
}

// alerts lists the project's alerts, newest first.
func (e *alertEnv) alerts(t *testing.T, f core.BudgetAlertFilter) []core.BudgetAlert {
	t.Helper()
	f.Project = "demo"
	alerts, err := e.st.ListBudgetAlerts(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	return alerts
}

func dataOf(t *testing.T, n core.Notification) core.BudgetAlert {
	t.Helper()
	var a core.BudgetAlert
	if err := json.Unmarshal(n.Data, &a); err != nil {
		t.Fatalf("data %s: %v", n.Data, err)
	}
	return a
}

func TestThresholdSentOnce(t *testing.T) {
	e := newAlertEnv(t, map[string]string{"support-tenants": `{"split_by":["tenant"],"alert_at":[0.5],"notify":["ops"],"limit":10}`})
	e.count(t, "t1", 6)
	sent := e.round(t)
	if len(sent) != 1 || sent[0].channel != "ops" {
		t.Fatalf("round 1 sent %+v, want one notification to ops", sent)
	}
	n := sent[0].note
	if n.Kind != "budget" || n.Severity != "warning" || n.Link != "#/budget/support-tenants" || !n.At.Equal(alertTime) ||
		n.Title != "Budget support-tenants: tenant=t1 at 50%" {
		t.Errorf("notification %+v", n)
	}
	wantText := "Budget support-tenants has spent $6.00 of $10.00 for tenant=t1, in the month starting 2026-03-01 00:00 UTC. " +
		"Open the budget to see which operations spend it."
	if n.Text != wantText {
		t.Errorf("text\n%q\nwant\n%q", n.Text, wantText)
	}
	a := dataOf(t, n)
	if a.ID <= 0 || a.Kind != core.BudgetAlertThreshold || a.Fraction != 0.5 || a.Budget != "support-tenants" || a.Bucket != "tenant=t1" ||
		a.Spent != 6 || a.Limit != 10 || a.Metric != core.BudgetUSD || a.Mode != core.BudgetEnforce || a.DefHash == "" ||
		!a.WindowStart.Equal(time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("data %+v", a)
	}
	listed := e.alerts(t, core.BudgetAlertFilter{})
	if len(listed) != 1 || listed[0].ID != a.ID || listed[0].DeliveredAt == nil || !listed[0].DeliveredAt.Equal(alertTime) || listed[0].DeliveryError != "" {
		t.Fatalf("listed %+v, want the one alert delivered", listed)
	}

	e.clock.add(5 * time.Second)
	if sent := e.round(t); len(sent) != 0 {
		t.Errorf("round 2 sent %+v, want nothing", sent)
	}
	// A new process (a restart) notices the same crossing, loses the claim and sends nothing.
	e.s = alertService(e.st, e.clock)
	if err := e.s.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sent := e.round(t); len(sent) != 0 {
		t.Errorf("after a restart sent %+v, want nothing", sent)
	}
	if listed := e.alerts(t, core.BudgetAlertFilter{}); len(listed) != 1 {
		t.Errorf("after a restart %d alerts, want 1", len(listed))
	}
}

func TestTwoProcessesOneSend(t *testing.T) {
	e := newAlertEnv(t, map[string]string{"b": `{"alert_at":[0.5],"notify":["ops"],"limit":10}`})
	other := alertService(e.st, e.clock)
	e.count(t, "", 6, other)
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, s := range []*Service{e.s, other} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = s.alertRound(context.Background(), e.n)
		}()
	}
	close(start)
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	if sent := e.n.take(); len(sent) != 1 {
		t.Fatalf("two processes sent %d notifications, want 1: %+v", len(sent), sent)
	}
	if listed := e.alerts(t, core.BudgetAlertFilter{}); len(listed) != 1 {
		t.Fatalf("listed %+v, want one alert", listed)
	}
}

func TestExhausted(t *testing.T) {
	e := newAlertEnv(t, map[string]string{"b": `{"notify":["ops"],"limit":10}`})
	e.count(t, "", 10)
	sent := e.round(t)
	kinds := map[core.BudgetAlertKind]core.BudgetAlert{}
	for _, s := range sent {
		a := dataOf(t, s.note)
		kinds[a.Kind] = a
		if s.channel != "ops" || s.note.Severity != "warning" {
			t.Errorf("sent %+v, want warning to ops", s)
		}
		if a.Kind == core.BudgetAlertExhausted && s.note.Title != "Budget b: all matching calls reached its limit" {
			t.Errorf("exhausted title %q", s.note.Title)
		}
	}
	if len(sent) != 2 || kinds[core.BudgetAlertThreshold].Fraction != 0.8 || kinds[core.BudgetAlertExhausted].Fraction != 0 ||
		kinds[core.BudgetAlertExhausted].Spent != 10 {
		t.Fatalf("sent %+v, want one threshold 0.8 and one exhausted", sent)
	}
	if sent := e.round(t); len(sent) != 0 {
		t.Errorf("round 2 sent %+v, want nothing", sent)
	}
}

func TestFiredOverAndBlocked(t *testing.T) {
	e := newAlertEnv(t, map[string]string{"b": `{"notify":["ops"],"limit":10}`})
	window := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	fired := func(kind core.BudgetAlertKind, model string) core.BudgetAlert {
		return core.BudgetAlert{Project: "demo", Budget: "b", DefHash: "h1", WindowStart: window, Kind: kind, Spent: 10, Limit: 10,
			Metric: core.BudgetUSD, Mode: core.BudgetEnforce, Model: model}
	}
	e.s.Fire(fired(core.BudgetAlertOver, ""))
	e.s.Fire(fired(core.BudgetAlertBlocked, ""))
	e.s.Fire(fired(core.BudgetAlertSwitched, "small-2"))
	sent := e.round(t)
	if len(sent) != 3 {
		t.Fatalf("sent %+v, want three", sent)
	}
	want := map[core.BudgetAlertKind]string{core.BudgetAlertOver: "warning", core.BudgetAlertBlocked: "critical", core.BudgetAlertSwitched: "warning"}
	for _, s := range sent {
		a := dataOf(t, s.note)
		if s.note.Severity != want[a.Kind] || s.channel != "ops" || !s.note.At.Equal(alertTime) {
			t.Errorf("%s: %+v, want severity %s to ops", a.Kind, s, want[a.Kind])
		}
		if a.Kind == core.BudgetAlertSwitched && s.note.Title != "Budget b: all matching calls moved calls to small-2" {
			t.Errorf("switched title %q, want it to name small-2", s.note.Title)
		}
	}

	e.clock.add(5 * time.Second)
	e.s.Fire(fired(core.BudgetAlertOver, ""))
	if sent := e.round(t); len(sent) != 0 {
		t.Errorf("the same over again sent %+v, want nothing", sent)
	}
	// Another process firing the same over loses the claim.
	e.s = alertService(e.st, e.clock)
	e.s.Fire(fired(core.BudgetAlertOver, ""))
	if sent := e.round(t); len(sent) != 0 {
		t.Errorf("the same over from another process sent %+v, want nothing", sent)
	}
}

func TestNoChannelKept(t *testing.T) {
	e := newAlertEnv(t, map[string]string{"quiet": `{"alert_at":[0.5],"limit":10}`})
	e.count(t, "", 6)
	if sent := e.round(t); len(sent) != 0 {
		t.Fatalf("a budget with no notify sent %+v", sent)
	}
	listed := e.alerts(t, core.BudgetAlertFilter{Budget: "quiet"})
	if len(listed) != 1 || listed[0].Kind != core.BudgetAlertThreshold || listed[0].DeliveredAt != nil || listed[0].DeliveryError != "" {
		t.Fatalf("listed %+v, want one threshold alert, not delivered, with no error", listed)
	}
}

// countingNotifier counts the calls to the notifier it wraps.
type countingNotifier struct {
	core.Notifier
	mu    sync.Mutex
	calls int
}

func (c *countingNotifier) Notify(ctx context.Context, project, channel string, n core.Notification) error {
	c.mu.Lock()
	c.calls++
	c.mu.Unlock()
	return c.Notifier.Notify(ctx, project, channel, n)
}

func TestNotFoundNotRetried(t *testing.T) {
	e := newAlertEnv(t, map[string]string{"b": `{"alert_at":[0.5],"notify":["ops"],"limit":10}`})
	e.count(t, "", 6)
	n := &countingNotifier{Notifier: simple.Notifier{}}
	if err := e.s.alertRound(context.Background(), n); err != nil {
		t.Fatal(err)
	}
	if n.calls != 1 {
		t.Fatalf("round 1 made %d Notify calls, want 1", n.calls)
	}
	listed := e.alerts(t, core.BudgetAlertFilter{})
	want := "ops: channel ops does not exist: this server has no notification channels"
	if len(listed) != 1 || listed[0].DeliveredAt != nil || listed[0].DeliveryError != want {
		t.Fatalf("listed %+v, want no delivered_at and delivery_error %q", listed, want)
	}
	e.clock.add(5 * time.Second)
	if err := e.s.alertRound(context.Background(), n); err != nil {
		t.Fatal(err)
	}
	if n.calls != 1 {
		t.Errorf("round 2 made %d more Notify calls, want none", n.calls-1)
	}
}

func TestVendorBillingChannels(t *testing.T) {
	e := newAlertEnv(t, map[string]string{
		"x": `{"notify":["a","b"],"limit":10}`,
		"y": `{"notify":["b","c"],"limit":10}`,
		"z": `{"limit":10}`,
	})
	hour := alertTime.Truncate(time.Hour)
	e.s.Fire(core.BudgetAlert{Project: "demo", Bucket: "vendor=fake-d,key_id=k1", WindowStart: hour, Kind: core.BudgetAlertVendorBilling,
		Vendor: "fake-d", KeyID: "k1"})
	sent := e.round(t)
	var channels []string
	for _, s := range sent {
		channels = append(channels, s.channel)
		if s.note.Link != "#/capacity" || s.note.Severity != "critical" || s.note.Title != "Vendor fake-d is out of money" {
			t.Errorf("sent %+v, want critical with link #/capacity", s)
		}
	}
	if !slices.Equal(channels, []string{"a", "b", "c"}) {
		t.Fatalf("channels %v, want a, b and c once each", channels)
	}
	listed := e.alerts(t, core.BudgetAlertFilter{Kind: core.BudgetAlertVendorBilling})
	if len(listed) != 1 || listed[0].Budget != "" || listed[0].DeliveredAt == nil || listed[0].DeliveryError != "" {
		t.Fatalf("listed %+v, want one delivered vendor_billing alert", listed)
	}
}

func TestDeliveryErrors(t *testing.T) {
	e := newAlertEnv(t, map[string]string{"b": `{"alert_at":[0.5],"notify":["a","b"],"limit":10}`})
	e.count(t, "", 6)
	e.n.err = errors.New("timeout")
	if sent := e.round(t); len(sent) != 2 {
		t.Fatalf("sent %+v, want one call per channel", sent)
	}
	listed := e.alerts(t, core.BudgetAlertFilter{})
	if len(listed) != 1 || listed[0].DeliveredAt != nil || listed[0].DeliveryError != "a: timeout; b: timeout" {
		t.Fatalf("listed %+v, want no delivered_at and both channels' errors", listed)
	}
}

func TestObserveModeAlerts(t *testing.T) {
	e := newAlertEnv(t, map[string]string{"watch": `{"mode":"observe","alert_at":[1],"notify":["ops"],"limit":10}`})
	e.count(t, "", 10)
	var found bool
	for _, s := range e.round(t) {
		a := dataOf(t, s.note)
		if a.Mode != core.BudgetObserve {
			t.Errorf("%s alert has mode %q, want observe", a.Kind, a.Mode)
		}
		if a.Kind != core.BudgetAlertExhausted {
			continue
		}
		found = true
		if !strings.HasSuffix(s.note.Text, "hard budgets block them. (observe mode: no call was changed)") {
			t.Errorf("exhausted text %q, want the observe note at its end", s.note.Text)
		}
	}
	if !found {
		t.Fatal("an observe budget at its limit sent no exhausted alert")
	}
}

// jsonFields is the JSON names of a struct type's fields.
func jsonFields(v any) map[string]bool {
	out := map[string]bool{}
	rt := reflect.TypeOf(v)
	for i := range rt.NumField() {
		name, _, _ := strings.Cut(rt.Field(i).Tag.Get("json"), ",")
		out[name] = true
	}
	return out
}

func TestNoRequestText(t *testing.T) {
	runsOut := time.Date(2026, 3, 20, 0, 0, 0, 0, time.UTC)
	full := core.BudgetAlert{ID: 7, Project: "demo", Budget: "b", DefHash: "h1", Bucket: "tenant=t1", WindowStart: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC),
		Fraction: 0.8, Spent: 8, Limit: 10, Metric: core.BudgetUSD, Mode: core.BudgetObserve, RunsOutAt: &runsOut, Vendor: "fake-d", KeyID: "k1",
		Model: "small-2", FiredAt: alertTime}
	spec := core.BudgetSpec{SplitBy: []core.BudgetDim{core.BudgetDimTenant}, Window: core.BudgetMonth}
	noteFields, alertFields := jsonFields(core.Notification{}), jsonFields(core.BudgetAlert{})
	for _, kind := range []core.BudgetAlertKind{core.BudgetAlertThreshold, core.BudgetAlertExhausted, core.BudgetAlertOver, core.BudgetAlertBlocked,
		core.BudgetAlertSwitched, core.BudgetAlertForecast, core.BudgetAlertVendorBilling, core.BudgetAlertUnbucketed} {
		a := full
		a.Kind = kind
		js, err := json.Marshal(notification(a, spec))
		if err != nil {
			t.Fatal(err)
		}
		var top map[string]json.RawMessage
		if err := json.Unmarshal(js, &top); err != nil {
			t.Fatal(err)
		}
		for k := range top {
			if !noteFields[k] {
				t.Errorf("%s: the notification holds key %q", kind, k)
			}
		}
		var data map[string]json.RawMessage
		if err := json.Unmarshal(top["data"], &data); err != nil {
			t.Fatalf("%s: data: %v", kind, err)
		}
		for k := range data {
			if !alertFields[k] {
				t.Errorf("%s: the data holds key %q", kind, k)
			}
		}
	}
}

func TestNotificationText(t *testing.T) {
	runsOut := time.Date(2026, 3, 20, 0, 0, 0, 0, time.UTC)
	window := time.Date(2026, 3, 11, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		a                     core.BudgetAlert
		spec                  core.BudgetSpec
		title, text, severity string
	}{
		{core.BudgetAlert{Budget: "support-tenants", Bucket: "tenant=t1", WindowStart: window, Kind: core.BudgetAlertThreshold, Fraction: 0.8,
			Spent: 1600, Limit: 2000, Metric: core.BudgetTokens}, core.BudgetSpec{Window: core.BudgetDay},
			"Budget support-tenants: tenant=t1 at 80%",
			"Budget support-tenants has spent 1600 tokens of 2000 tokens for tenant=t1, in the day starting 2026-03-11 00:00 UTC. Open the budget to see which operations spend it.",
			"warning"},
		{core.BudgetAlert{Budget: "b", WindowStart: window, Kind: core.BudgetAlertBlocked, Spent: 5, Limit: 5, Metric: core.BudgetCalls}, core.BudgetSpec{},
			"Budget b: all matching calls blocked a call",
			"Budget b has spent 5 calls of 5 calls for all matching calls, in the window starting 2026-03-11 00:00 UTC. This hard budget refuses calls until the window resets.",
			"critical"},
		{core.BudgetAlert{Budget: "b", WindowStart: window, Kind: core.BudgetAlertOver, Spent: 2.5, Limit: 2, Metric: core.BudgetUSD}, core.BudgetSpec{Window: core.BudgetMonth},
			"Budget b: all matching calls is over its limit",
			"Budget b has spent $2.50 of $2.00 for all matching calls, in the month starting 2026-03-11 00:00 UTC. Calls went ahead past the limit because no other vendor was left.",
			"warning"},
		{core.BudgetAlert{Budget: "b", Bucket: "tenant=t1", WindowStart: window, Kind: core.BudgetAlertForecast, Limit: 10, RunsOutAt: &runsOut}, core.BudgetSpec{},
			"Budget b: tenant=t1 runs out 2026-03-20",
			"At the rate of the last days, tenant=t1 reaches its limit of $10.00 on 2026-03-20, before the window ends.",
			"info"},
		{core.BudgetAlert{Bucket: "vendor=fake-d,key_id=", WindowStart: window, Kind: core.BudgetAlertVendorBilling, Vendor: "fake-d"}, core.BudgetSpec{},
			"Vendor fake-d is out of money",
			"Vendor fake-d answered that its account has no money left (the operator's key). bobr skips it for 10 minutes, then tries once.",
			"critical"},
		{core.BudgetAlert{Budget: "b", WindowStart: window, Kind: core.BudgetAlertUnbucketed, Mode: core.BudgetObserve},
			core.BudgetSpec{SplitBy: []core.BudgetDim{core.BudgetDimTenant, core.BudgetDimVendor}},
			"Budget b: calls fell in no bucket",
			"A call's value for tenant and vendor was too long or held characters a bucket cannot, or the budget reached 100,000 buckets in this window. " +
				"That call was not counted in a bucket of this budget. (observe mode: no call was changed)",
			"warning"},
	} {
		n := notification(c.a, c.spec)
		if n.Title != c.title || n.Text != c.text || n.Severity != c.severity {
			t.Errorf("%s:\n got %q / %q / %s\nwant %q / %q / %s", c.a.Kind, n.Title, n.Text, n.Severity, c.title, c.text, c.severity)
		}
	}
}

func TestQueueBound(t *testing.T) {
	q := NewAlerter().(*queue)
	for i := range maxQueued + 1 {
		q.Queue(core.BudgetAlert{ID: int64(i)})
	}
	if n := q.takeDropped(); n != 1 {
		t.Errorf("dropped %d, want 1", n)
	}
	if n := q.takeDropped(); n != 0 {
		t.Errorf("dropped %d after the count was taken, want 0", n)
	}
	got := q.Take()
	if len(got) != maxQueued || got[0].ID != 1 || got[len(got)-1].ID != maxQueued {
		t.Fatalf("took %d alerts from %d to %d, want 10000 from 1 to 10000", len(got), got[0].ID, got[len(got)-1].ID)
	}
	if again := q.Take(); len(again) != 0 {
		t.Errorf("a second Take answered %d alerts, want none", len(again))
	}
}
