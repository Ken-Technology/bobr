// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// calibrationFit is a fit of demo's vendor model at computed.
func calibrationFit(project, vendor, model string, replicas int, computed time.Time) core.CacheCalibration {
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	return core.CacheCalibration{Project: project, Vendor: vendor, VendorModel: model, Replicas: replicas, Stickiness: 0.8,
		Error: 0.0125, Calls: 600, WindowStart: start, WindowEnd: start.Add(7 * 24 * time.Hour), ComputedAt: computed}
}

func TestPutCacheCalibrationReturnsID(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	// A time in another zone comes back as the same instant in UTC.
	computed := time.Date(2026, 11, 8, 3, 0, 0, 0, time.FixedZone("x", 2*3600))
	fit := calibrationFit("demo", "fake-a", "m1", 4, computed)
	first, err := st.PutCacheCalibration(ctx, fit)
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.PutCacheCalibration(ctx, calibrationFit("demo", "fake-a", "m2", 8, computed))
	if err != nil {
		t.Fatal(err)
	}
	if first <= 0 || second <= 0 || first == second {
		t.Fatalf("ids %d and %d, want two different ids above 0", first, second)
	}

	got, err := st.ListCacheCalibrations(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	want := fit
	want.ID, want.ComputedAt = first, computed.UTC()
	if len(got) != 2 || !reflect.DeepEqual(got[0], want) {
		t.Fatalf("fits %+v\nwant first %+v", got, want)
	}
	if got[1].ID != second || got[1].Replicas != 8 {
		t.Errorf("second fit %+v, want id %d with replicas 8", got[1], second)
	}
}

func TestListCacheCalibrationsNewestPerModel(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()

	got, err := st.ListCacheCalibrations(ctx, "demo")
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("no fits: %v %v, want an empty slice", got, err)
	}

	day := time.Date(2026, 11, 8, 3, 0, 0, 0, time.UTC)
	put := func(c core.CacheCalibration) int64 {
		t.Helper()
		id, err := st.PutCacheCalibration(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	// fake-a/m1: three fits; the newest is the one of day+2, and its twin at the same time with the higher id wins.
	put(calibrationFit("demo", "fake-a", "m1", 1, day))
	put(calibrationFit("demo", "fake-a", "m1", 2, day.Add(48*time.Hour)))
	newestM1 := put(calibrationFit("demo", "fake-a", "m1", 4, day.Add(48*time.Hour)))
	put(calibrationFit("demo", "fake-a", "m1", 16, day.Add(24*time.Hour)))
	m2 := put(calibrationFit("demo", "fake-a", "m2", 8, day))
	b := put(calibrationFit("demo", "fake-b", "m1", 32, day))
	put(calibrationFit("other", "fake-a", "m1", 2, day.Add(72*time.Hour)))

	got, err = st.ListCacheCalibrations(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("fits %+v, want 3", got)
	}
	for i, w := range []struct {
		id            int64
		vendor, model string
		replicas      int
		computed      time.Time
	}{
		{newestM1, "fake-a", "m1", 4, day.Add(48 * time.Hour)},
		{m2, "fake-a", "m2", 8, day},
		{b, "fake-b", "m1", 32, day},
	} {
		g := got[i]
		if g.ID != w.id || g.Project != "demo" || g.Vendor != w.vendor || g.VendorModel != w.model || g.Replicas != w.replicas ||
			!g.ComputedAt.Equal(w.computed) {
			t.Errorf("fit %d: %+v, want id %d %s/%s replicas %d at %v", i, g, w.id, w.vendor, w.model, w.replicas, w.computed)
		}
		for name, at := range map[string]time.Time{"computed_at": g.ComputedAt, "window_start": g.WindowStart, "window_end": g.WindowEnd} {
			if at.Location() != time.UTC {
				t.Errorf("fit %d: %s in %v, want UTC", i, name, at.Location())
			}
		}
	}
}
