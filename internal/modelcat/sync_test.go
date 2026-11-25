// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
)

func TestSyncOncePerMinute(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	res, err := e.s.Sync(ctx, "demo", []string{"demo"}, RunOptions{})
	if err != nil || len(res.Runs) != 1 || res.Runs[0].Status != "ok" || res.Running == nil || res.Moves == nil || res.Notices == nil {
		t.Fatalf("first sync: %+v %v", res, err)
	}

	e.clock.Add(20 * time.Second)
	_, err = e.s.Sync(ctx, "demo", []string{"demo"}, RunOptions{})
	var lim *LimitedError
	if !errors.As(err, &lim) || lim.Source != "demo" || lim.RetryAfter != 40*time.Second {
		t.Fatalf("a second sync 20s later: %v, want *LimitedError with 40s to wait", err)
	}
	if want := "catalog source demo ran less than a minute ago; try again in 40s"; err.Error() != want {
		t.Errorf("error %q, want %q", err, want)
	}
	if n := e.count(t, "catalog_runs", ""); n != 1 {
		t.Fatalf("%d runs after a limited sync, want 1", n)
	}

	e.clock.Add(40 * time.Second)
	res, err = e.s.Sync(ctx, "demo", []string{"demo"}, RunOptions{})
	if err != nil || len(res.Runs) != 1 || res.Runs[0].Status != "not_modified" {
		t.Fatalf("a minute later: %+v %v", res, err)
	}
}

func TestSyncEveryEnabledSource(t *testing.T) {
	// Offline, so the public sources that are on by default (litellm, modelsdev) are skipped: a test never fetches.
	e := newDBEnv(t, config.Config{CatalogOffline: true})
	res, err := e.s.Sync(context.Background(), "demo", nil, RunOptions{})
	if err != nil || len(res.Runs) != 2 || res.Runs[0].Source != "demo" || res.Runs[1].Source != "vendors" || res.Runs[1].Project != "demo" {
		t.Fatalf("every source: %+v %v, want demo then vendors", res.Runs, err)
	}
}
