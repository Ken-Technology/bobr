// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/simple"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// cacheAlertNow is the fixed clock of the alerter tests: the day after the events' day.
var cacheAlertNow = time.Date(2026, 11, 21, 9, 0, 0, 0, time.UTC)

type cacheAlertClock struct{ t time.Time }

func (c cacheAlertClock) Now() time.Time { return c.t }

// cacheAlertRegistry answers a snapshot whose cache_notify is notify, or err.
type cacheAlertRegistry struct {
	mu     sync.Mutex
	notify []string
	err    error
}

func (r *cacheAlertRegistry) Snapshot(project string) (*core.Snapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return nil, r.err
	}
	return &core.Snapshot{Settings: core.SettingsSpec{CacheNotify: r.notify}}, nil
}

func (r *cacheAlertRegistry) set(notify []string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.notify, r.err = notify, err
}

// cacheAlertSend is one call to the recording notifier.
type cacheAlertSend struct {
	project, channel string
	n                core.Notification
}

// cacheAlertNotifier records every send and answers errs[channel].
type cacheAlertNotifier struct {
	mu    sync.Mutex
	sends []cacheAlertSend
	errs  map[string]error
}

func (r *cacheAlertNotifier) Notify(_ context.Context, project, channel string, n core.Notification) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sends = append(r.sends, cacheAlertSend{project, channel, n})
	return r.errs[channel]
}

func (r *cacheAlertNotifier) got() []cacheAlertSend {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]cacheAlertSend(nil), r.sends...)
}

// cacheAlertSetup is an alerter on a fresh database, with the fixed clock and a registry naming channels.
func cacheAlertSetup(t *testing.T, channels ...string) (*Alerts, *store.PG, *cacheAlertRegistry) {
	t.Helper()
	st := testdb.Store(t)
	reg := &cacheAlertRegistry{notify: channels}
	return NewAlerts(st, reg, cacheAlertClock{cacheAlertNow}, nil), st, reg
}

// cacheAlertEvent is the cache.below_prediction event of the tests.
func cacheAlertEvent() core.CacheAlert {
	return core.CacheAlert{Project: "demo", Type: core.AlertBelowPrediction, Operation: "support.reply", Variant: "b",
		Day:  time.Date(2026, 11, 20, 15, 4, 0, 0, time.UTC),
		Body: json.RawMessage(`{"vendor": "fake-a", "predicted_read": 0.82, "achieved_read": 0.41, "calls": 600}`)}
}

// cacheAlertList reads every event of project demo.
func cacheAlertList(t *testing.T, st *store.PG, project string) []core.CacheAlert {
	t.Helper()
	got, err := st.ListCacheAlerts(context.Background(), project, "", time.Time{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func cacheAlertObject(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	m := map[string]any{}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return m
}

func TestRaiseSendsToEachChannel(t *testing.T) {
	al, st, _ := cacheAlertSetup(t, "ops", "hook")
	rec := &cacheAlertNotifier{}
	if _, err := al.Raise(context.Background(), rec, cacheAlertEvent()); err != nil {
		t.Fatal(err)
	}
	wantData := map[string]any{"type": "cache.below_prediction", "operation": "support.reply", "variant": "b",
		"day": "2026-11-20", "vendor": "fake-a", "predicted_read": 0.82, "achieved_read": 0.41, "calls": float64(600)}
	sends := rec.got()
	if len(sends) != 2 || sends[0].channel != "ops" || sends[1].channel != "hook" {
		t.Fatalf("sends %+v, want ops then hook", sends)
	}
	for _, s := range sends {
		n := s.n
		if s.project != "demo" || n.Kind != "cache" || n.Severity != "warning" || n.Link != "#/prompt-cache" ||
			!n.At.Equal(cacheAlertNow) {
			t.Errorf("send to %s: project %q, %+v", s.channel, s.project, n)
		}
		if !strings.Contains(n.Title, "cache.below_prediction") || !strings.Contains(n.Title, "support.reply") {
			t.Errorf("title %q, want the type and the operation", n.Title)
		}
		if !strings.Contains(n.Text, "82%") || !strings.Contains(n.Text, "41%") {
			t.Errorf("text %q, want 82%% and 41%%", n.Text)
		}
		if got := cacheAlertObject(t, n.Data); !reflect.DeepEqual(got, wantData) {
			t.Errorf("data %v, want %v", got, wantData)
		}
	}

	rows := cacheAlertList(t, st, "demo")
	if len(rows) != 1 {
		t.Fatalf("%d rows, want 1", len(rows))
	}
	row := rows[0]
	if got := cacheAlertObject(t, row.Body); !reflect.DeepEqual(got, wantData) {
		t.Errorf("stored body %v, want the notification's data %v", got, wantData)
	}
	if !row.Day.Equal(time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)) || !row.CreatedAt.Equal(cacheAlertNow) {
		t.Errorf("day %v, created %v", row.Day, row.CreatedAt)
	}
	if len(row.Delivered) != 2 {
		t.Fatalf("delivered %+v, want ops and hook", row.Delivered)
	}
	for _, ch := range []string{"ops", "hook"} {
		if d := row.Delivered[ch]; d.State != "sent" || d.Error != "" || d.At.IsZero() {
			t.Errorf("delivered[%s] = %+v, want sent with a time and no error", ch, d)
		}
	}
}

func TestRaiseClaimsOnce(t *testing.T) {
	al, st, _ := cacheAlertSetup(t, "ops", "hook")
	rec := &cacheAlertNotifier{}
	ev := cacheAlertEvent()
	other := ev
	other.Body = json.RawMessage(`{"calls": 900}`)
	for i, e := range []core.CacheAlert{ev, ev, other} {
		claimed, err := al.Raise(context.Background(), rec, e)
		if err != nil {
			t.Fatalf("raise %d: %v", i, err)
		}
		if claimed != (i == 0) {
			t.Errorf("raise %d claimed %v, want only the first to claim", i, claimed)
		}
	}
	if rows := cacheAlertList(t, st, "demo"); len(rows) != 1 || cacheAlertObject(t, rows[0].Body)["calls"] != float64(600) {
		t.Fatalf("rows %+v, want the first event once", rows)
	}
	if sends := rec.got(); len(sends) != 2 {
		t.Errorf("%d sends, want the first raise's two", len(sends))
	}
}

// cacheAlertCtxNotifier hands each send's context to its function and answers nil.
type cacheAlertCtxNotifier func(ctx context.Context)

func (f cacheAlertCtxNotifier) Notify(ctx context.Context, _, _ string, _ core.Notification) error {
	f(ctx)
	return nil
}

// A round that stops while the channels answer still stores what they answered.
func TestRaiseStoresPastAStoppedRound(t *testing.T) {
	al, st, _ := cacheAlertSetup(t, "ops")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	claimed, err := al.Raise(ctx, cacheAlertCtxNotifier(func(context.Context) { cancel() }), cacheAlertEvent())
	if err != nil || !claimed {
		t.Fatalf("raise: claimed %v, %v; want claimed and stored", claimed, err)
	}
	if d := cacheAlertList(t, st, "demo")[0].Delivered["ops"]; d.State != "sent" {
		t.Errorf("delivered.ops = %+v, want sent", d)
	}
}

// Each channel gets the notifier's whole time, core.NotifyTimeout, however long the round has: at least the 35
// seconds of its three tries of 10 seconds, 1 and then 4 seconds apart, so a cap here never cuts them to one.
func TestRaiseSendDeadline(t *testing.T) {
	al, _, _ := cacheAlertSetup(t, "ops")
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	var left time.Duration
	ok := false
	n := cacheAlertCtxNotifier(func(ctx context.Context) {
		var dl time.Time
		dl, ok = ctx.Deadline()
		left = time.Until(dl)
	})
	if _, err := al.Raise(ctx, n, cacheAlertEvent()); err != nil {
		t.Fatal(err)
	}
	if !ok || left < 35*time.Second || left > core.NotifyTimeout {
		t.Errorf("send deadline set %v, %v left; want from 35s to %v", ok, left, core.NotifyTimeout)
	}
}

// Two vendors of one variant that both close a day below prediction keep an event each; a second pass keeps none.
func TestBelowPredictionPerVendor(t *testing.T) {
	al, st, reg := cacheAlertSetup(t, "ops")
	r := NewReporter(st, reg, al, cacheAlertClock{cacheAlertNow}, nil)
	day := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	row := func(vendor string) core.CachePrediction {
		predicted, achieved := 0.82, 0.41
		return core.CachePrediction{Project: "demo", Operation: "support.reply", Variant: "b", Vendor: vendor,
			VendorModel: "m", Day: day, Calls: 600, PredictedRead: &predicted, AchievedRead: &achieved}
	}
	rows := []core.CachePrediction{row("fake-a"), row("fake-b")}
	rec := &cacheAlertNotifier{}
	if n := r.predictAlerts(context.Background(), rec, "demo", "support.reply", rows, "", "", day); n != 2 {
		t.Fatalf("first pass claimed %d, want one event per vendor", n)
	}
	if n := r.predictAlerts(context.Background(), rec, "demo", "support.reply", rows, "", "", day); n != 0 {
		t.Errorf("second pass claimed %d, want 0", n)
	}
	got := cacheAlertList(t, st, "demo")
	vendors := make([]string, 0, len(got))
	for _, ev := range got {
		if ev.Type != core.AlertBelowPrediction || ev.Variant != "b" || !ev.Day.Equal(day) ||
			cacheAlertObject(t, ev.Body)["vendor"] != ev.Vendor {
			t.Errorf("event %+v", ev)
		}
		vendors = append(vendors, ev.Vendor)
	}
	slices.Sort(vendors)
	if !slices.Equal(vendors, []string{"fake-a", "fake-b"}) {
		t.Errorf("stored vendors %v, want fake-a and fake-b", vendors)
	}
	if sends := rec.got(); len(sends) != 2 {
		t.Errorf("%d sends, want one per vendor's event", len(sends))
	}
}

// A claimed event logs one Info line, without its body; an event kept before logs nothing.
func TestRaiseLogsOnce(t *testing.T) {
	st := testdb.Store(t)
	var buf strings.Builder
	al := NewAlerts(st, &cacheAlertRegistry{notify: []string{"ops"}}, cacheAlertClock{cacheAlertNow},
		slog.New(slog.NewJSONHandler(&buf, nil)))
	for range 2 {
		if _, err := al.Raise(context.Background(), &cacheAlertNotifier{}, cacheAlertEvent()); err != nil {
			t.Fatal(err)
		}
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("log lines %q, want one", lines)
	}
	want := map[string]any{"level": "INFO", "msg": "cache alert", "project": "demo", "type": "cache.below_prediction",
		"operation": "support.reply", "variant": "b", "day": "2026-11-20", "delivered": "ops=sent"}
	got := cacheAlertObject(t, json.RawMessage(lines[0]))
	delete(got, "time")
	if !reflect.DeepEqual(got, want) {
		t.Errorf("log line %v, want %v and nothing of the body", got, want)
	}
}

func TestRaiseKeepsNotFound(t *testing.T) {
	al, st, _ := cacheAlertSetup(t, "hook")
	if _, err := al.Raise(context.Background(), simple.Notifier{}, cacheAlertEvent()); err != nil {
		t.Fatal(err)
	}
	rows := cacheAlertList(t, st, "demo")
	if len(rows) != 1 {
		t.Fatalf("%d rows, want 1", len(rows))
	}
	want := simple.Notifier{}.Notify(context.Background(), "demo", "hook", core.Notification{}).Error()
	if d := rows[0].Delivered["hook"]; d.State != "not_found" || d.Error != want || d.At.IsZero() {
		t.Errorf("delivered.hook = %+v, want not_found with %q", d, want)
	}
}

func TestRaiseKeepsFailure(t *testing.T) {
	al, st, _ := cacheAlertSetup(t, "ops", "hook")
	rec := &cacheAlertNotifier{errs: map[string]error{"ops": errors.New("boom")}}
	if _, err := al.Raise(context.Background(), rec, cacheAlertEvent()); err != nil {
		t.Fatal(err)
	}
	rows := cacheAlertList(t, st, "demo")
	if len(rows) != 1 {
		t.Fatalf("%d rows, want 1", len(rows))
	}
	if d := rows[0].Delivered["ops"]; d.State != "failed" || d.Error != "boom" {
		t.Errorf("delivered.ops = %+v, want failed boom", d)
	}
	if d := rows[0].Delivered["hook"]; d.State != "sent" || d.Error != "" {
		t.Errorf("delivered.hook = %+v, want sent", d)
	}
	before := len(rec.got())
	if _, err := al.Raise(context.Background(), rec, cacheAlertEvent()); err != nil {
		t.Fatal(err)
	}
	if after := len(rec.got()); after != before {
		t.Errorf("raising again sent %d more", after-before)
	}
}

func TestRaiseCutsLongErrors(t *testing.T) {
	al, st, _ := cacheAlertSetup(t, "ops")
	long := "a" + strings.Repeat("é", 400) // 801 bytes; byte 500 is inside a rune
	rec := &cacheAlertNotifier{errs: map[string]error{"ops": errors.New(long)}}
	if _, err := al.Raise(context.Background(), rec, cacheAlertEvent()); err != nil {
		t.Fatal(err)
	}
	d := cacheAlertList(t, st, "demo")[0].Delivered["ops"]
	if d.State != "failed" || len(d.Error) != 499 || d.Error != long[:499] {
		t.Errorf("%s error of %d bytes, want the first 499 bytes: 500 cut back to a rune boundary", d.State, len(d.Error))
	}
}

func TestRaiseNoNotifier(t *testing.T) {
	al, st, _ := cacheAlertSetup(t, "ops")
	if _, err := al.Raise(context.Background(), nil, cacheAlertEvent()); err != nil {
		t.Fatal(err)
	}
	if d := cacheAlertList(t, st, "demo")[0].Delivered["ops"]; d.State != "not_found" || d.Error != "this server has no notifier" {
		t.Errorf("delivered.ops = %+v, want not_found: this server has no notifier", d)
	}
}

func TestRaiseNoChannels(t *testing.T) {
	al, st, _ := cacheAlertSetup(t)
	rec := &cacheAlertNotifier{}
	if _, err := al.Raise(context.Background(), rec, cacheAlertEvent()); err != nil {
		t.Fatal(err)
	}
	rows := cacheAlertList(t, st, "demo")
	if len(rows) != 1 || rows[0].Delivered == nil || len(rows[0].Delivered) != 0 {
		t.Fatalf("rows %+v, want one with an empty delivered", rows)
	}
	if sends := rec.got(); len(sends) != 0 {
		t.Errorf("sends %+v, want none", sends)
	}
}

func TestRaiseSettingsError(t *testing.T) {
	al, st, reg := cacheAlertSetup(t, "ops")
	reg.set([]string{"ops"}, errors.New("registry unreachable"))
	rec := &cacheAlertNotifier{}
	_, err := al.Raise(context.Background(), rec, cacheAlertEvent())
	if err == nil || !strings.Contains(err.Error(), "demo") {
		t.Fatalf("raise: %v, want an error naming the project", err)
	}
	if rows := cacheAlertList(t, st, "demo"); len(rows) != 0 {
		t.Fatalf("rows %+v, want none claimed", rows)
	}
	if sends := rec.got(); len(sends) != 0 {
		t.Fatalf("sends %+v, want none", sends)
	}
	reg.set([]string{"ops"}, nil)
	if _, err := al.Raise(context.Background(), rec, cacheAlertEvent()); err != nil {
		t.Fatal(err)
	}
	if rows := cacheAlertList(t, st, "demo"); len(rows) != 1 || rows[0].Delivered["ops"].State != "sent" {
		t.Errorf("rows %+v, want the event claimed and sent", rows)
	}
	if sends := rec.got(); len(sends) != 1 {
		t.Errorf("%d sends, want 1", len(sends))
	}
}

func TestRaiseSeverityAndText(t *testing.T) {
	al, _, _ := cacheAlertSetup(t, "ops")
	day := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	for i, c := range []struct {
		typ      core.CacheAlertType
		variant  string
		body     string
		severity string
		text     string   // the whole text, when set
		contains []string // parts of it
	}{
		{core.AlertBelowPrediction, "b", `{"vendor":"fake-a","vendor_model":"small-1","predicted_read":0.82,"achieved_read":0.41,"calls":600,"plan_id":0}`,
			"warning", "Operation support.reply (variant b) read 41% of its prompt tokens from the prompt cache of fake-a on 2026-11-20, " +
				"against 82% predicted. Run bobr cache report --op support.reply, and bobr cache explain on a call that read nothing.", nil},
		{core.AlertTierChanged, "", `{"old_tier":"warm","new_tier":"cold"}`, "info",
			"Operation support.reply moved from tier warm to tier cold on 2026-11-20. Run bobr cache report --op support.reply.", nil},
		{core.AlertPlanChanged, "", `{"old_plan_id":5,"new_plan_id":7,"expected_read_share":0.64}`, "info",
			"bobr put prompt-cache plan 7 in force for operation support.reply on 2026-11-20, in place of plan 5, expecting 64% of " +
				"prompt tokens read from the cache. Run bobr cache plan history --op support.reply.", nil},
		{core.AlertPlanChanged, "", `{"old_plan_id":0,"new_plan_id":7,"expected_read_share":0.64}`, "info", "",
			[]string{"plan 7", "where no plan was in force", "64%"}},
		{core.AlertPlanReverted, "", `{"old_plan_id":7,"new_plan_id":5,"achieved_read":0.31,"before_read":0.52}`, "warning",
			"bobr went back from prompt-cache plan 7 to plan 5 for operation support.reply on 2026-11-20: plan 7 read 31% of prompt " +
				"tokens from the cache, against 52% under plan 5. Run bobr cache plan history --op support.reply.", nil},
		{core.AlertPlanReverted, "", `{"old_plan_id":7,"new_plan_id":0,"achieved_read":0.31,"before_read":0.52}`, "warning", "",
			[]string{"plan 7", "to no plan", "against 52% with no plan"}},
		{core.AlertBelowPrediction, "", `{}`, "warning", "", []string{"support.reply", "an unknown share"}},
		{core.AlertTierChanged, "", `{}`, "info", "", []string{"support.reply", "unknown"}},
		{core.AlertPlanChanged, "", `{}`, "info", "", []string{"support.reply"}},
		{core.AlertPlanReverted, "", `{}`, "warning", "", []string{"support.reply"}},
	} {
		rec := &cacheAlertNotifier{}
		// A case with a whole text is on 2026-11-20 (one per type); every other is on its own day, so each is claimed.
		ev := core.CacheAlert{Project: "demo", Type: c.typ, Operation: "support.reply", Variant: c.variant,
			Day: day.AddDate(0, 0, -i), Body: json.RawMessage(c.body)}
		if c.text != "" {
			ev.Day = day
		}
		if _, err := al.Raise(context.Background(), rec, ev); err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		sends := rec.got()
		if len(sends) != 1 {
			t.Fatalf("case %d: %d sends, want 1", i, len(sends))
		}
		n := sends[0].n
		if n.Severity != c.severity {
			t.Errorf("case %d %s: severity %q, want %q", i, c.typ, n.Severity, c.severity)
		}
		if c.text != "" && n.Text != c.text {
			t.Errorf("case %d %s:\n got %q\nwant %q", i, c.typ, n.Text, c.text)
		}
		if n.Text == "" {
			t.Errorf("case %d %s: empty text", i, c.typ)
		}
		for _, part := range c.contains {
			if !strings.Contains(n.Text, part) {
				t.Errorf("case %d %s: text %q, want %q in it", i, c.typ, n.Text, part)
			}
		}
		wantTitle := string(c.typ) + ": support.reply"
		if c.variant != "" {
			wantTitle += " (variant " + c.variant + ")"
		}
		if n.Title != wantTitle {
			t.Errorf("case %d: title %q, want %q", i, n.Title, wantTitle)
		}
	}
}

func TestRaiseRefusesBadEvent(t *testing.T) {
	al, st, _ := cacheAlertSetup(t, "ops")
	rec := &cacheAlertNotifier{}
	good := cacheAlertEvent()
	for name, edit := range map[string]func(*core.CacheAlert){
		"empty project":   func(e *core.CacheAlert) { e.Project = "" },
		"unknown type":    func(e *core.CacheAlert) { e.Type = "cache.something_else" },
		"empty operation": func(e *core.CacheAlert) { e.Operation = "" },
		"zero day":        func(e *core.CacheAlert) { e.Day = time.Time{} },
		"array body":      func(e *core.CacheAlert) { e.Body = json.RawMessage(`[1, 2]`) },
		"null body":       func(e *core.CacheAlert) { e.Body = json.RawMessage(`null`) },
		"broken body":     func(e *core.CacheAlert) { e.Body = json.RawMessage(`{"calls":`) },
	} {
		ev := good
		edit(&ev)
		if _, err := al.Raise(context.Background(), rec, ev); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("%s: %v, want an error wrapping ErrInvalid", name, err)
		}
	}
	if rows := append(cacheAlertList(t, st, "demo"), cacheAlertList(t, st, "")...); len(rows) != 0 {
		t.Errorf("rows %+v, want none", rows)
	}
	if sends := rec.got(); len(sends) != 0 {
		t.Errorf("sends %+v, want none", sends)
	}
}

// cacheAlertLimitStore records the limit ListCacheAlerts was called with.
type cacheAlertLimitStore struct {
	core.CacheAlertStore
	limit int
}

func (s *cacheAlertLimitStore) ListCacheAlerts(_ context.Context, _, _ string, _ time.Time, limit int) ([]core.CacheAlert, error) {
	s.limit = limit
	return []core.CacheAlert{}, nil
}

func TestListAlerts(t *testing.T) {
	st := &cacheAlertLimitStore{}
	al := NewAlerts(st, &cacheAlertRegistry{}, cacheAlertClock{cacheAlertNow}, nil)
	for _, c := range []struct{ in, want int }{{0, 100}, {-3, 100}, {5000, 1000}, {20, 20}} {
		if _, err := al.List(context.Background(), core.CacheAlertsInput{Project: "demo", Limit: c.in}); err != nil {
			t.Fatal(err)
		}
		if st.limit != c.want {
			t.Errorf("limit %d read %d, want %d", c.in, st.limit, c.want)
		}
	}
	if _, err := al.List(context.Background(), core.CacheAlertsInput{}); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("no project: %v, want ErrInvalid", err)
	}
}
