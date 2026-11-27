// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// deliverCall is one Notify call a deliverRecorder got.
type deliverCall struct {
	project, channel string
	n                core.Notification
}

// deliverRecorder is a notifier that keeps every call and answers what answer says for it (nil answer: nil).
type deliverRecorder struct {
	mu     sync.Mutex
	calls  []deliverCall
	answer func(channel string) error
}

func (r *deliverRecorder) Notify(_ context.Context, project, channel string, n core.Notification) error {
	r.mu.Lock()
	r.calls = append(r.calls, deliverCall{project, channel, n})
	answer := r.answer
	r.mu.Unlock()
	if answer == nil {
		return nil
	}
	return answer(channel)
}

// channels answers the channels of the calls from the from-th on.
func (r *deliverRecorder) channels(from int) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []string{}
	for _, c := range r.calls[from:] {
		out = append(out, c.channel)
	}
	return out
}

func (r *deliverRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

// deliverEnv is a service on a fresh test database whose clock the test moves, with BOBR_PUBLIC_URL publicURL.
type deliverEnv struct {
	s     *Service
	st    *store.PG
	clock *movingClock
}

func deliverNewEnv(t *testing.T, publicURL string) *deliverEnv {
	t.Helper()
	st := testdb.Store(t)
	clock := &movingClock{t: now}
	log := slog.New(slog.DiscardHandler)
	s := New(Options{Store: st, Registry: registry.New(st, time.Minute, log), Client: &http.Client{}, Clock: clock,
		Log: log, Config: config.Config{PublicURL: publicURL}})
	return &deliverEnv{s: s, st: st, clock: clock}
}

// add stores a family.moved notice of project demo made now, with subject family:swift unless n sets one, and one
// pending delivery per channel, as Notify makes it.
func (e *deliverEnv) add(t *testing.T, n core.Notice, channels ...string) core.Notice {
	t.Helper()
	n.Project = "demo"
	if n.Type == "" {
		n.Type = "family.moved"
	}
	if n.Subject == "" {
		n.Subject = "family:swift"
	}
	if n.Text == "" {
		n.Text = "swift moved to swift-3"
	}
	n.CreatedAt, n.Delivery = e.clock.Now(), "off"
	if len(channels) > 0 {
		n.Delivery, n.NextAttemptAt = "pending", n.CreatedAt
		n.Deliveries = map[string]core.NoticeDelivery{}
		for _, ch := range channels {
			n.Deliveries[ch] = core.NoticeDelivery{State: "pending"}
		}
	}
	got, err := e.st.AddNotice(context.Background(), n)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (e *deliverEnv) deliver(t *testing.T, r *deliverRecorder) {
	t.Helper()
	if err := e.s.Deliver(context.Background(), r); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
}

func (e *deliverEnv) get(t *testing.T, id int64) core.Notice {
	t.Helper()
	n, err := e.st.GetNotice(context.Background(), "demo", id)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestDeliverSendsOneNotificationPerChannel(t *testing.T) {
	for _, subject := range []string{"family:swift", "swift", "family:swift:acme/swift-4"} {
		t.Run(subject, func(t *testing.T) {
			e := deliverNewEnv(t, "https://bobr.example/")
			text := "  swift moved to swift-3  \n\nIt follows acme/swift. Revert with bobr family revert swift."
			n := e.add(t, core.Notice{Subject: subject, Text: text, Data: json.RawMessage(`{"to": "swift-3", "from": "swift-2"}`)},
				"pager", "ops")
			r := &deliverRecorder{}
			e.deliver(t, r)

			if got := r.channels(0); !reflect.DeepEqual(got, []string{"ops", "pager"}) {
				t.Fatalf("sent to %v, want ops then pager", got)
			}
			wantData := fmt.Sprintf(`{"id":%d,"type":"family.moved","subject":%q,"data":{"to":"swift-3","from":"swift-2"}}`,
				n.ID, subject)
			for _, c := range r.calls {
				got := c.n
				if c.project != "demo" || got.Kind != "catalog" || got.Title != "swift moved to swift-3" || got.Text != text ||
					got.Severity != "info" || !got.At.Equal(n.CreatedAt) || got.Link != "https://bobr.example/#/families/swift" {
					t.Errorf("%s got %+v", c.channel, got)
				}
				if string(got.Data) != wantData {
					t.Errorf("%s data %s, want %s", c.channel, got.Data, wantData)
				}
			}

			after := e.get(t, n.ID)
			want := map[string]core.NoticeDelivery{"ops": {State: "sent", Attempts: 1, SentAt: now},
				"pager": {State: "sent", Attempts: 1, SentAt: now}}
			if after.Delivery != "sent" || !after.NextAttemptAt.IsZero() || !reflect.DeepEqual(after.Deliveries, want) {
				t.Errorf("after the round: delivery %q, next %v, deliveries %+v; want sent, none, %+v",
					after.Delivery, after.NextAttemptAt, after.Deliveries, want)
			}
		})
	}
}

func TestDeliverSeverityAndLink(t *testing.T) {
	tests := []struct{ typ, severity, link string }{
		{"family.moved", "info", "/#/families/swift"},
		{"family.reverted", "info", "/#/families/swift"},
		{"family.waiting", "info", "/#/families/swift"},
		{"family.held", "warning", "/#/families/swift"},
		{"family.eval_reported", "info", "/#/families/swift"},
		{"family.measured", "info", "/#/families/swift"},
		{"price.changed", "info", "/#/catalog"},
		{"price.drift", "warning", "/#/catalog"},
		{"model.retiring", "warning", "/#/catalog"},
		{"model.gone", "warning", "/#/catalog"},
		{"catalog.guarded", "warning", "/#/review"},
		{"catalog.stale", "warning", "/#/catalog"},
		{"review.opened", "info", "/#/review"},
		{"something.new", "info", "/#/catalog"},
	}
	for _, tc := range tests {
		subject := "model:swift-2"
		if strings.HasPrefix(tc.typ, "family.") {
			subject = "family:swift"
		}
		n := core.Notice{ID: 1, Type: tc.typ, Subject: subject, Text: "x"}
		got := noticeNotification(n, "https://bobr.example")
		if got.Severity != tc.severity || got.Link != "https://bobr.example"+tc.link {
			t.Errorf("%s: severity %q, link %q; want %q, %q", tc.typ, got.Severity, got.Link, tc.severity, "https://bobr.example"+tc.link)
		}
		if got := noticeNotification(n, ""); got.Link != "" {
			t.Errorf("%s with no public URL: link %q, want none", tc.typ, got.Link)
		}
	}
}

func TestDeliverKeepsNotFoundWithoutRetry(t *testing.T) {
	e := deliverNewEnv(t, "")
	n := e.add(t, core.Notice{}, "ops")
	r := &deliverRecorder{answer: func(ch string) error {
		return core.Errorf(core.ErrNotFound, "channel %s does not exist: this server has no notification channels", ch)
	}}
	e.deliver(t, r)

	after := e.get(t, n.ID)
	d := after.Deliveries["ops"]
	if d.State != "failed" || d.Attempts != 1 || !strings.Contains(d.LastError, "ops") || !d.SentAt.IsZero() {
		t.Errorf("ops: %+v, want failed once with an error naming ops", d)
	}
	if after.Delivery != "failed" || !after.NextAttemptAt.IsZero() {
		t.Errorf("delivery %q, next %v; want failed, none", after.Delivery, after.NextAttemptAt)
	}
	e.clock.Add(2 * time.Hour)
	e.deliver(t, r)
	if c := r.count(); c != 1 {
		t.Errorf("%d calls after a second round, want 1: a channel that does not exist is not retried", c)
	}
}

func TestDeliverRetriesWithDoublingWaits(t *testing.T) {
	e := deliverNewEnv(t, "")
	n := e.add(t, core.Notice{}, "ops")
	r := &deliverRecorder{answer: func(string) error { return errors.New("the channel answered 503") }}
	limit := n.CreatedAt.Add(24 * time.Hour)

	var waits []time.Duration
	var after core.Notice
	for round := 1; ; round++ {
		if round > 100 {
			t.Fatal("still pending after 100 rounds")
		}
		e.deliver(t, r)
		after = e.get(t, n.ID)
		d := after.Deliveries["ops"]
		if r.count() != round || d.Attempts != round || d.LastError != "the channel answered 503" {
			t.Fatalf("round %d: %d calls, ops %+v", round, r.count(), d)
		}
		if after.Delivery != "pending" {
			break
		}
		if d.State != "pending" || after.NextAttemptAt.After(limit) {
			t.Fatalf("round %d: ops %+v, next %v; a pending retry is never after %v", round, d, after.NextAttemptAt, limit)
		}
		waits = append(waits, after.NextAttemptAt.Sub(e.clock.Now()))
		e.clock.Add(waits[len(waits)-1])
	}

	want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute,
		32 * time.Minute, time.Hour, time.Hour}
	if len(waits) < len(want) || !reflect.DeepEqual(waits[:len(want)], want) {
		t.Fatalf("waits %v, want them to start %v", waits, want)
	}
	for i, w := range waits[len(want):] {
		if w != time.Hour {
			t.Errorf("wait %d is %v, want 1h", len(want)+i+1, w)
		}
	}
	// Tries at 0, 1, 3, 7, 15, 31 and 63 minutes, then hourly; the 29th, at 23h03m, would retry at 24h03m.
	d := after.Deliveries["ops"]
	if d.State != "failed" || d.Attempts != 29 || after.Delivery != "failed" || !after.NextAttemptAt.IsZero() {
		t.Errorf("at the end: delivery %q, next %v, ops %+v; want failed after 29 attempts", after.Delivery, after.NextAttemptAt, d)
	}
	if !e.clock.Now().Add(time.Hour).After(limit) {
		t.Errorf("failed at %v, while a retry at %v was still within 24 hours", e.clock.Now(), e.clock.Now().Add(time.Hour))
	}
	calls := r.count()
	e.clock.Add(2 * time.Hour)
	e.deliver(t, r)
	if r.count() != calls {
		t.Errorf("a failed channel was sent again")
	}
}

func TestDeliverFirstAttemptOfAnOldNotice(t *testing.T) {
	e := deliverNewEnv(t, "")
	n := e.add(t, core.Notice{}, "ops")
	e.clock.Add(30 * time.Hour)
	r := &deliverRecorder{answer: func(string) error { return errors.New("the channel answered 503") }}
	e.deliver(t, r)
	after := e.get(t, n.ID)
	if r.count() != 1 || after.Delivery != "failed" || after.Deliveries["ops"].Attempts != 1 {
		t.Errorf("%d calls, delivery %q, ops %+v; want one attempt, then failed", r.count(), after.Delivery, after.Deliveries["ops"])
	}
}

func TestDeliverMixedChannels(t *testing.T) {
	t.Run("retry then sent", func(t *testing.T) {
		e := deliverNewEnv(t, "")
		n := e.add(t, core.Notice{}, "ops", "pager")
		failures := 1
		r := &deliverRecorder{answer: func(ch string) error {
			if ch == "pager" && failures > 0 {
				failures--
				return errors.New("pager answered 500")
			}
			return nil
		}}
		e.deliver(t, r)
		after := e.get(t, n.ID)
		if after.Delivery != "pending" || !after.NextAttemptAt.Equal(now.Add(time.Minute)) {
			t.Fatalf("delivery %q, next %v; want pending at now+1m", after.Delivery, after.NextAttemptAt)
		}
		if ops, pager := after.Deliveries["ops"], after.Deliveries["pager"]; ops.State != "sent" ||
			pager.State != "pending" || pager.Attempts != 1 || pager.LastError != "pager answered 500" {
			t.Fatalf("ops %+v, pager %+v", ops, pager)
		}

		e.clock.Add(time.Minute)
		e.deliver(t, r)
		if got := r.channels(2); !reflect.DeepEqual(got, []string{"pager"}) {
			t.Errorf("the second round sent to %v, want only pager", got)
		}
		after = e.get(t, n.ID)
		if pager := after.Deliveries["pager"]; after.Delivery != "sent" || !after.NextAttemptAt.IsZero() ||
			pager.State != "sent" || pager.Attempts != 2 || pager.LastError != "" || !pager.SentAt.Equal(now.Add(time.Minute)) {
			t.Errorf("delivery %q, next %v, pager %+v; want sent", after.Delivery, after.NextAttemptAt, pager)
		}
	})
	t.Run("not found", func(t *testing.T) {
		e := deliverNewEnv(t, "")
		n := e.add(t, core.Notice{}, "ops", "pager")
		r := &deliverRecorder{answer: func(ch string) error {
			if ch == "pager" {
				return core.Errorf(core.ErrNotFound, "channel pager does not exist")
			}
			return nil
		}}
		e.deliver(t, r)
		after := e.get(t, n.ID)
		if ops, pager := after.Deliveries["ops"], after.Deliveries["pager"]; after.Delivery != "failed" ||
			!after.NextAttemptAt.IsZero() || ops.State != "sent" || ops.Attempts != 1 || pager.State != "failed" {
			t.Errorf("delivery %q, next %v, ops %+v, pager %+v; want failed with ops sent", after.Delivery,
				after.NextAttemptAt, ops, pager)
		}
	})
}

func TestDeliverStopLeavesChannelPending(t *testing.T) {
	e := deliverNewEnv(t, "")
	n := e.add(t, core.Notice{}, "ops", "pager")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := &deliverRecorder{answer: func(ch string) error {
		if ch == "pager" {
			cancel()
			return context.Canceled
		}
		return nil
	}}
	if err := e.s.Deliver(ctx, r); err != nil {
		t.Fatalf("Deliver at a stop: %v", err)
	}
	after := e.get(t, n.ID)
	ops, pager := after.Deliveries["ops"], after.Deliveries["pager"]
	if ops.State != "sent" || ops.Attempts != 1 {
		t.Errorf("ops %+v, want sent", ops)
	}
	if pager != (core.NoticeDelivery{State: "pending"}) {
		t.Errorf("pager %+v, want pending with no attempt", pager)
	}
	if after.Delivery != "pending" || !after.NextAttemptAt.Equal(now) {
		t.Errorf("delivery %q, next %v; want pending, due now", after.Delivery, after.NextAttemptAt)
	}

	r.answer = nil
	e.deliver(t, r)
	if got := r.channels(2); !reflect.DeepEqual(got, []string{"pager"}) {
		t.Errorf("the next round sent to %v, want only pager", got)
	}
	if after := e.get(t, n.ID); after.Delivery != "sent" {
		t.Errorf("delivery %q after the next round, want sent", after.Delivery)
	}
}

func TestDeliverNeverCarriesMoreThanTheNotice(t *testing.T) {
	n := core.Notice{ID: 7, Project: "demo", Type: "price.changed", Subject: "model:swift-2", Text: "swift-2 costs more",
		Data: json.RawMessage(`{"model":"swift-2"}`), CreatedAt: now, Delivery: "pending", NextAttemptAt: now,
		Deliveries: map[string]core.NoticeDelivery{"ops": {State: "pending", LastError: "boom"}}}
	var data map[string]json.RawMessage
	if err := json.Unmarshal(noticeNotification(n, "").Data, &data); err != nil {
		t.Fatal(err)
	}
	if keys := slices.Sorted(maps.Keys(data)); !reflect.DeepEqual(keys, []string{"data", "id", "subject", "type"}) {
		t.Errorf("data keys %v, want id, type, subject and data", keys)
	}
	n.Data = nil
	if got := string(noticeNotification(n, "").Data); got != `{"id":7,"type":"price.changed","subject":"model:swift-2","data":null}` {
		t.Errorf("data of a notice with none: %s", got)
	}
}

func TestDeliverTitle(t *testing.T) {
	long := strings.Repeat("é", 150) // 300 bytes
	if got := noticeNotification(core.Notice{Text: long + "\nmore"}, "").Title; got != strings.Repeat("é", 100) {
		t.Errorf("title of %d bytes, want 200 cut on a rune boundary", len(got))
	}
	if got := noticeCut("aé", 2); got != "a" {
		t.Errorf("noticeCut cut %q, want %q", got, "a")
	}
}

func TestDeliverTakesSeveralBatches(t *testing.T) {
	e := deliverNewEnv(t, "")
	for range 105 {
		e.add(t, core.Notice{}, "ops")
	}
	r := &deliverRecorder{}
	e.deliver(t, r)
	if c := r.count(); c != 100 {
		t.Fatalf("one round sent %d, want 100 (5 batches of 20)", c)
	}
	e.deliver(t, r)
	if c := r.count(); c != 105 {
		t.Fatalf("two rounds sent %d, want 105", c)
	}
}

// deliverStubStore is a store whose notices are not built yet, or answer err.
type deliverStubStore struct {
	core.Store
	err error
}

func (f deliverStubStore) NextNotices(context.Context, time.Time, int) ([]core.Notice, error) {
	return nil, f.err
}

func TestDeliverStoreErrors(t *testing.T) {
	for _, tc := range []struct {
		err     error
		wantErr bool
	}{{store.ErrNotBuilt, false}, {errors.New("connection refused"), true}} {
		st := deliverStubStore{err: tc.err}
		s := New(Options{Store: st, Registry: registry.New(st, time.Minute, slog.New(slog.DiscardHandler)), Client: &http.Client{}})
		if err := s.Deliver(context.Background(), &deliverRecorder{}); (err != nil) != tc.wantErr {
			t.Errorf("store answering %v: Deliver %v", tc.err, err)
		}
	}
}

func TestDeliverLastError(t *testing.T) {
	t.Run("NUL bytes are dropped", func(t *testing.T) {
		e := deliverNewEnv(t, "")
		n := e.add(t, core.Notice{}, "ops")
		e.deliver(t, &deliverRecorder{answer: func(string) error { return errors.New("bo\x00om\x00") }})
		if d := e.get(t, n.ID).Deliveries["ops"]; d.Attempts != 1 || d.LastError != "boom" {
			t.Errorf("ops %+v, want one attempt recorded with last error boom", d)
		}
	})
	t.Run("cut to 500 bytes on a rune boundary", func(t *testing.T) {
		e := deliverNewEnv(t, "")
		n := e.add(t, core.Notice{}, "ops")
		long := strings.Repeat("a", 499) + "é" + strings.Repeat("b", 99) // é takes bytes 500 and 501
		e.deliver(t, &deliverRecorder{answer: func(string) error { return errors.New(long) }})
		d := e.get(t, n.ID).Deliveries["ops"]
		if d.LastError != strings.Repeat("a", 499) || !utf8.ValidString(d.LastError) {
			t.Errorf("last error of %d bytes (valid UTF-8 %v), want the first 499", len(d.LastError), utf8.ValidString(d.LastError))
		}
	})
}

func TestDeliverRetriesASendTimeout(t *testing.T) {
	e := deliverNewEnv(t, "")
	n := e.add(t, core.Notice{}, "ops", "pager")
	r := &deliverRecorder{}
	var limit time.Duration
	notifier := deliverFunc(func(ctx context.Context, project, ch string, msg core.Notification) error {
		_ = r.Notify(ctx, project, ch, msg)
		if ch == "ops" {
			deadline, _ := ctx.Deadline()
			limit = time.Until(deadline)
			return fmt.Errorf("send to ops: %w", context.DeadlineExceeded) // the one send ran out of time
		}
		return nil
	})
	if err := e.s.Deliver(context.Background(), notifier); err != nil {
		t.Fatal(err)
	}
	if limit <= 0 || limit > 30*time.Second {
		t.Errorf("a send had %v left, want a limit of at most 30s", limit)
	}
	if got := r.channels(0); !reflect.DeepEqual(got, []string{"ops", "pager"}) {
		t.Fatalf("sent to %v, want ops then pager: a send timeout is not a stop", got)
	}
	after := e.get(t, n.ID)
	ops := after.Deliveries["ops"]
	if ops.State != "pending" || ops.Attempts != 1 || after.Delivery != "pending" || !after.NextAttemptAt.Equal(now.Add(time.Minute)) {
		t.Errorf("delivery %q, next %v, ops %+v; want ops retried in a minute", after.Delivery, after.NextAttemptAt, ops)
	}
}

// deliverFunc is a notifier from a function.
type deliverFunc func(ctx context.Context, project, channel string, n core.Notification) error

func (f deliverFunc) Notify(ctx context.Context, project, channel string, n core.Notification) error {
	return f(ctx, project, channel, n)
}

// deliverMarkStore fails MarkNotice for the notice with id failID.
type deliverMarkStore struct {
	core.Store
	failID int64
}

func (s deliverMarkStore) MarkNotice(ctx context.Context, n core.Notice) error {
	if n.ID == s.failID {
		return errors.New("connection reset")
	}
	return s.Store.MarkNotice(ctx, n)
}

func TestDeliverGoesOnAfterAMarkFailure(t *testing.T) {
	e := deliverNewEnv(t, "")
	first := e.add(t, core.Notice{}, "ops")
	second := e.add(t, core.Notice{}, "ops")
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
	st := deliverMarkStore{Store: e.st, failID: first.ID}
	s := New(Options{Store: st, Registry: registry.New(st, time.Minute, log), Client: &http.Client{}, Clock: e.clock, Log: log})
	r := &deliverRecorder{}
	if err := s.Deliver(context.Background(), r); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if c := r.count(); c != 2 {
		t.Fatalf("%d sends, want 2: the round goes on after a failed mark", c)
	}
	if got := e.get(t, second.ID); got.Delivery != "sent" {
		t.Errorf("the second notice is %q, want sent", got.Delivery)
	}
	if got := e.get(t, first.ID); got.Delivery != "pending" {
		t.Errorf("the first notice is %q, want still pending: its result was not recorded", got.Delivery)
	}
	if !strings.Contains(logs.String(), "not recorded") || !strings.Contains(logs.String(), fmt.Sprintf("notice=%d", first.ID)) {
		t.Errorf("log %q, want a warning naming notice %d", logs.String(), first.ID)
	}
}

func TestDeliverReadsTheClockForEachBatch(t *testing.T) {
	e := deliverNewEnv(t, "")
	var ids []int64
	for range 21 {
		ids = append(ids, e.add(t, core.Notice{}, "ops").ID)
	}
	// Each send takes a minute, so the second batch is taken 20 minutes after the first.
	r := &deliverRecorder{answer: func(string) error { e.clock.Add(time.Minute); return nil }}
	e.deliver(t, r)
	if got := e.get(t, ids[0]).Deliveries["ops"].SentAt; !got.Equal(now) {
		t.Errorf("first batch sent at %v, want %v", got, now)
	}
	if got := e.get(t, ids[20]).Deliveries["ops"].SentAt; !got.Equal(now.Add(20 * time.Minute)) {
		t.Errorf("second batch sent at %v, want %v: its lease starts when it is taken", got, now.Add(20*time.Minute))
	}
}
