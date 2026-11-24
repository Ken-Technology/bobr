// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

func init() {
	addText("test.kind", func(n core.Notice) string { return "test notice about " + n.Subject })
}

// fakeStore serves one project's snapshot and keeps the notices it is given. Any other method panics.
type fakeStore struct {
	core.Store
	settings core.SettingsSpec
	notices  []core.Notice
}

func (f *fakeStore) LoadSnapshot(_ context.Context, project string) (*core.Snapshot, error) {
	if project != "demo" {
		return nil, core.Errorf(core.ErrNotFound, "project %s does not exist", project)
	}
	return &core.Snapshot{Project: project, Settings: f.settings}, nil
}

func (f *fakeStore) AddNotice(_ context.Context, n core.Notice) (core.Notice, error) {
	n.ID = int64(len(f.notices) + 1)
	f.notices = append(f.notices, n)
	return n, nil
}

type fakeClock struct{ t time.Time }

func (c fakeClock) Now() time.Time { return c.t }

var now = time.Date(2026, 11, 20, 9, 30, 0, 0, time.UTC)

// newTestService builds a service on a fake store whose project demo has the given notify channels.
func newTestService(t *testing.T, notify ...string) (*Service, *fakeStore) {
	t.Helper()
	st := &fakeStore{settings: core.SettingsSpec{Catalog: core.CatalogSettings{Notify: notify}}}
	s := New(Options{Store: st, Registry: registry.New(st, time.Minute, slog.New(slog.DiscardHandler)),
		Client: &http.Client{}, Clock: fakeClock{now}})
	return s, st
}

func TestNotifyDeliversToEachChannel(t *testing.T) {
	s, st := newTestService(t, "ops", "alerts")
	got, err := s.Notify(context.Background(), core.Notice{Project: "demo", Type: "test.kind", Subject: "family:swift"})
	if err != nil {
		t.Fatal(err)
	}
	if len(st.notices) != 1 || !reflect.DeepEqual(st.notices[0], got) {
		t.Fatalf("stored %+v, returned %+v", st.notices, got)
	}
	if got.Text != "test notice about family:swift" {
		t.Errorf("Text = %q, want the registered text", got.Text)
	}
	if !got.CreatedAt.Equal(now) || !got.NextAttemptAt.Equal(got.CreatedAt) || got.Delivery != "pending" {
		t.Errorf("CreatedAt %v, NextAttemptAt %v, Delivery %q", got.CreatedAt, got.NextAttemptAt, got.Delivery)
	}
	want := map[string]core.NoticeDelivery{"ops": {State: "pending"}, "alerts": {State: "pending"}}
	if !reflect.DeepEqual(got.Deliveries, want) {
		t.Errorf("Deliveries = %+v, want %+v", got.Deliveries, want)
	}
}

func TestNotifyWithoutChannelsIsOff(t *testing.T) {
	s, _ := newTestService(t)
	got, err := s.Notify(context.Background(), core.Notice{Project: "demo", Type: "test.kind", Subject: "family:swift"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Delivery != "off" || len(got.Deliveries) != 0 || !got.NextAttemptAt.IsZero() {
		t.Errorf("Delivery %q, Deliveries %+v, NextAttemptAt %v; want off and none", got.Delivery, got.Deliveries, got.NextAttemptAt)
	}
}

func TestNotifyPlainFallback(t *testing.T) {
	s, _ := newTestService(t)
	got, err := s.Notify(context.Background(), core.Notice{Project: "demo", Type: "other.kind", Subject: "family:swift"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "other.kind: family:swift" {
		t.Errorf("Text = %q, want %q", got.Text, "other.kind: family:swift")
	}
}

func TestNotifyKeepsGivenText(t *testing.T) {
	s, _ := newTestService(t)
	at := now.Add(-time.Hour)
	got, err := s.Notify(context.Background(), core.Notice{Project: "demo", Type: "test.kind", Subject: "family:swift",
		Text: "swift moved to swift-3", CreatedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "swift moved to swift-3" || !got.CreatedAt.Equal(at) {
		t.Errorf("Text %q, CreatedAt %v; want the given ones", got.Text, got.CreatedAt)
	}
}

func TestNotifyUnknownProject(t *testing.T) {
	s, st := newTestService(t)
	if _, err := s.Notify(context.Background(), core.Notice{Project: "nope", Type: "test.kind"}); err == nil {
		t.Fatal("a notice for a project that does not exist was stored")
	}
	if len(st.notices) != 0 {
		t.Errorf("stored %+v", st.notices)
	}
}

func TestNewDefaults(t *testing.T) {
	saved := newEstimator
	newEstimator = nil
	t.Cleanup(func() { newEstimator = saved })

	s, _ := newTestService(t)
	est, err := s.Estimator.Estimate(context.Background(), core.EstimateQuery{Project: "demo", From: "swift-2", To: "swift-3"})
	if err != nil || est.Unknown != "monthly change unknown" || est.From != "swift-2" || est.To != "swift-3" || est.DeltaMonthlyUSD != nil {
		t.Errorf("Estimate = %+v, %v; want Unknown %q and no error", est, err, "monthly change unknown")
	}
	if s.Evaluator != nil {
		t.Errorf("Evaluator = %v, want nil", s.Evaluator)
	}
	if s.clock == nil || s.log == nil {
		t.Errorf("clock %v, log %v: want defaults", s.clock, s.log)
	}

	st := &fakeStore{}
	reg := registry.New(st, time.Minute, slog.New(slog.DiscardHandler))
	for _, c := range []struct {
		name string
		o    Options
	}{
		{"Store", Options{Registry: reg, Client: &http.Client{}}},
		{"Registry", Options{Store: st, Client: &http.Client{}}},
		{"Client", Options{Store: st, Registry: reg}},
	} {
		func() {
			defer func() {
				msg, _ := recover().(string)
				if !strings.Contains(msg, c.name) {
					t.Errorf("New without %s: panic %q, want it to name %s", c.name, msg, c.name)
				}
			}()
			New(c.o)
		}()
	}
}

func TestRegisterTwicePanics(t *testing.T) {
	saved := newEstimator
	newEstimator = nil
	t.Cleanup(func() { newEstimator = saved })
	registerEstimator(func(*Service) core.Estimator { return unknownEstimator{} })
	for name, f := range map[string]func(){
		"registerEstimator": func() { registerEstimator(func(*Service) core.Estimator { return nil }) },
		"addText":           func() { addText("test.kind", func(core.Notice) string { return "" }) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("a second %s did not panic", name)
				}
			}()
			f()
		}()
	}
}
