// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// cacheAlertDay is the day the store tests claim their events on.
var cacheAlertDay = time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)

// cacheAlertBody reads back the stored body of one event as JSON text.
func cacheAlertBody(t *testing.T, alerts []core.CacheAlert, id int64) string {
	t.Helper()
	for _, a := range alerts {
		if a.ID == id {
			return string(a.Body)
		}
	}
	t.Fatalf("event %d is not listed", id)
	return ""
}

func TestClaimCacheAlert(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	ev := core.CacheAlert{Project: "demo", Type: core.AlertBelowPrediction, Operation: "support.reply", Variant: "",
		Vendor: "fake-a", Day: cacheAlertDay, Body: json.RawMessage(`{"calls": 600}`), CreatedAt: now}
	id, claimed, err := st.ClaimCacheAlert(ctx, ev)
	if err != nil || id <= 0 || !claimed {
		t.Fatalf("first claim: %d %v %v, want an id above 0 and claimed", id, claimed, err)
	}

	again := ev
	again.Body = json.RawMessage(`{"calls": 900}`)
	again.Day = cacheAlertDay.Add(15 * time.Hour) // the same UTC day
	if id2, claimed2, err := st.ClaimCacheAlert(ctx, again); err != nil || id2 != 0 || claimed2 {
		t.Fatalf("second claim: %d %v %v, want 0, false, nil", id2, claimed2, err)
	}
	list, err := st.ListCacheAlerts(ctx, "demo", "", time.Time{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || cacheAlertBody(t, list, id) != `{"calls": 600}` || list[0].Vendor != "fake-a" {
		t.Fatalf("after the second claim: %+v, want the one first event with its body and vendor", list)
	}

	for name, other := range map[string]core.CacheAlert{
		"another day":     {Project: "demo", Type: ev.Type, Operation: ev.Operation, Day: cacheAlertDay.AddDate(0, 0, 1)},
		"another variant": {Project: "demo", Type: ev.Type, Operation: ev.Operation, Variant: "b", Day: cacheAlertDay},
		"another type":    {Project: "demo", Type: core.AlertTierChanged, Operation: ev.Operation, Day: cacheAlertDay},
		"another project": {Project: "other", Type: ev.Type, Operation: ev.Operation, Day: cacheAlertDay},
		"another vendor":  {Project: "demo", Type: ev.Type, Operation: ev.Operation, Vendor: "fake-b", Day: cacheAlertDay},
	} {
		other.CreatedAt = now
		if id, claimed, err := st.ClaimCacheAlert(ctx, other); err != nil || id <= 0 || !claimed {
			t.Errorf("%s: %d %v %v, want it claimed", name, id, claimed, err)
		}
	}

	nilBody := core.CacheAlert{Project: "demo", Type: core.AlertPlanChanged, Operation: "support.long", Day: cacheAlertDay, CreatedAt: now}
	id, claimed, err = st.ClaimCacheAlert(ctx, nilBody)
	if err != nil || !claimed {
		t.Fatalf("nil body: %d %v %v", id, claimed, err)
	}
	list, err = st.ListCacheAlerts(ctx, "demo", "support.long", time.Time{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := cacheAlertBody(t, list, id); got != `{}` {
		t.Errorf("nil body stored as %s, want {}", got)
	}
}

func TestSetCacheAlertDelivered(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 20, 15, 4, 5, 123456789, time.UTC)
	id, _, err := st.ClaimCacheAlert(ctx, core.CacheAlert{Project: "demo", Type: core.AlertTierChanged,
		Operation: "support.reply", Day: cacheAlertDay, Body: json.RawMessage(`{}`), CreatedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	delivered := map[string]core.CacheAlertDelivery{
		"ops":  {State: "sent", At: at},
		"hook": {State: "not_found", Error: "channel hook does not exist", At: at},
	}
	if err := st.SetCacheAlertDelivered(ctx, id, delivered); err != nil {
		t.Fatal(err)
	}
	list, err := st.ListCacheAlerts(ctx, "demo", "", time.Time{}, 0)
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %+v %v", list, err)
	}
	got := list[0].Delivered
	if len(got) != 2 {
		t.Fatalf("delivered %+v, want ops and hook", got)
	}
	for ch, want := range delivered {
		g := got[ch]
		if g.State != want.State || g.Error != want.Error || g.At.Sub(want.At).Abs() >= time.Microsecond {
			t.Errorf("delivered[%s] = %+v, want %+v (to the microsecond)", ch, g, want)
		}
	}

	if err := st.SetCacheAlertDelivered(ctx, id+1000, delivered); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("unknown id: %v, want an error wrapping ErrNotFound", err)
	}
}

func TestListCacheAlerts(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 20, 18, 0, 0, 0, time.UTC)
	type event struct {
		op      string
		typ     core.CacheAlertType
		created time.Time
	}
	events := []event{
		{"support.reply", core.AlertBelowPrediction, now.Add(-3 * time.Hour)},
		{"support.long", core.AlertTierChanged, now.Add(-2 * time.Hour)},
		{"support.reply", core.AlertTierChanged, now.Add(-time.Hour)},
		{"support.long", core.AlertBelowPrediction, now},
	}
	ids := make([]int64, len(events))
	for i, e := range events {
		id, claimed, err := st.ClaimCacheAlert(ctx, core.CacheAlert{Project: "demo", Type: e.typ, Operation: e.op,
			Variant: "b", Day: e.created, Body: json.RawMessage(`{"calls":600}`), CreatedAt: e.created})
		if err != nil || !claimed {
			t.Fatalf("claim %d: %v %v", i, claimed, err)
		}
		ids[i] = id
	}
	if _, _, err := st.ClaimCacheAlert(ctx, core.CacheAlert{Project: "other", Type: core.AlertTierChanged,
		Operation: "support.reply", Day: now, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}

	all, err := st.ListCacheAlerts(ctx, "demo", "", time.Time{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 4 {
		t.Fatalf("no filter: %d events, want 4", len(all))
	}
	for i, a := range all {
		e, id := events[3-i], ids[3-i]
		if a.ID != id || a.Project != "demo" || a.Type != e.typ || a.Operation != e.op || a.Variant != "b" ||
			!a.Day.Equal(cacheAlertDay) || a.Day.Location() != time.UTC || !a.CreatedAt.Equal(e.created) ||
			string(a.Body) != `{"calls": 600}` {
			t.Errorf("event %d: %+v, want %+v with id %d, newest first", i, a, e, id)
		}
		if a.Delivered == nil || len(a.Delivered) != 0 {
			t.Errorf("event %d: delivered %#v, want an empty map", i, a.Delivered)
		}
	}

	if got, err := st.ListCacheAlerts(ctx, "demo", "support.reply", time.Time{}, 0); err != nil ||
		len(got) != 2 || got[0].ID != ids[2] || got[1].ID != ids[0] {
		t.Errorf("operation support.reply: %+v %v, want its two events", got, err)
	}
	if got, err := st.ListCacheAlerts(ctx, "demo", "", now.Add(-90*time.Minute), 0); err != nil ||
		len(got) != 2 || got[0].ID != ids[3] || got[1].ID != ids[2] {
		t.Errorf("since t-90m: %+v %v, want the two newest", got, err)
	}
	if got, err := st.ListCacheAlerts(ctx, "demo", "", time.Time{}, 1); err != nil || len(got) != 1 || got[0].ID != ids[3] {
		t.Errorf("limit 1: %+v %v, want the newest", got, err)
	}
	if got, err := st.ListCacheAlerts(ctx, "nobody", "", time.Time{}, 0); err != nil || got == nil || len(got) != 0 {
		t.Errorf("no events: %#v %v, want an empty slice", got, err)
	}
}

func TestListCacheAlertsDefaultLimit(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range 105 {
		day := start.AddDate(0, 0, i)
		if _, _, err := st.ClaimCacheAlert(ctx, core.CacheAlert{Project: "demo", Type: core.AlertTierChanged,
			Operation: "support.reply", Day: day, CreatedAt: day}); err != nil {
			t.Fatal(err)
		}
	}
	for _, limit := range []int{0, -1} {
		if got, err := st.ListCacheAlerts(ctx, "demo", "", time.Time{}, limit); err != nil || len(got) != 100 {
			t.Errorf("limit %d: %d events %v, want 100", limit, len(got), err)
		}
	}
}
