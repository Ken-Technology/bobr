// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// heartbeatAgo moves a run's heartbeat back by d, on the database's clock.
func heartbeatAgo(t *testing.T, st *store.PG, id string, d time.Duration) {
	t.Helper()
	if _, err := st.Pool().Exec(context.Background(), `UPDATE eval_runs SET heartbeat_at = now() - make_interval(secs => $2) WHERE id = $1`,
		id, d.Seconds()); err != nil {
		t.Fatal(err)
	}
}

func runLeaseOf(t *testing.T, st *store.PG, id string) (string, time.Time) {
	t.Helper()
	r, err := st.GetEvalRun(context.Background(), "demo", id)
	if err != nil {
		t.Fatal(err)
	}
	if r.HeartbeatAt == nil {
		return r.Owner, time.Time{}
	}
	return r.Owner, *r.HeartbeatAt
}

func TestClaimRunStale(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	stale := reuseRun(t, st, "demo")
	heartbeatAgo(t, st, stale.ID, 2*time.Minute)
	if ok, err := st.ClaimRun(ctx, "other", stale.ID, "b", time.Minute); err != nil || ok {
		t.Fatalf("ClaimRun in another project: %v, %v; want false", ok, err)
	}
	if ok, err := st.ClaimRun(ctx, "demo", stale.ID, "a", time.Minute); err != nil || ok {
		t.Fatalf("ClaimRun by its own owner: %v, %v; want false", ok, err)
	}
	ok, err := st.ClaimRun(ctx, "demo", stale.ID, "b", time.Minute)
	if err != nil || !ok {
		t.Fatalf("ClaimRun of a run 2 minutes stale: %v, %v; want true", ok, err)
	}
	if owner, beat := runLeaseOf(t, st, stale.ID); owner != "b" || time.Since(beat) > 30*time.Second {
		t.Fatalf("after the claim: owner %q, heartbeat %s; want b, now", owner, beat)
	}
	if ok, err := st.ClaimRun(ctx, "demo", stale.ID, "c", time.Minute); err != nil || ok {
		t.Fatalf("ClaimRun right after another claim: %v, %v; want false", ok, err)
	}

	fresh := reuseRun(t, st, "demo")
	heartbeatAgo(t, st, fresh.ID, 10*time.Second)
	if ok, err := st.ClaimRun(ctx, "demo", fresh.ID, "b", time.Minute); err != nil || ok {
		t.Fatalf("ClaimRun of a run 10 seconds fresh: %v, %v; want false", ok, err)
	}
	if owner, _ := runLeaseOf(t, st, fresh.ID); owner != "a" {
		t.Fatalf("the refused claim changed the owner to %q", owner)
	}

	done := reuseRun(t, st, "demo")
	done.Status = core.RunDone
	if err := st.UpdateRun(ctx, done); err != nil {
		t.Fatal(err)
	}
	heartbeatAgo(t, st, done.ID, 2*time.Minute)
	if ok, err := st.ClaimRun(ctx, "demo", done.ID, "b", time.Minute); err != nil || ok {
		t.Fatalf("ClaimRun of a done run: %v, %v; want false", ok, err)
	}

	client := reuseRun(t, st, "demo")
	if _, err := st.Pool().Exec(ctx, `UPDATE eval_runs SET executor = 'client', heartbeat_at = NULL WHERE id = $1`, client.ID); err != nil {
		t.Fatal(err)
	}
	if ok, err := st.ClaimRun(ctx, "demo", client.ID, "b", time.Minute); err != nil || ok {
		t.Fatalf("ClaimRun of a client run: %v, %v; want false", ok, err)
	}

	never := reuseRun(t, st, "demo")
	if _, err := st.Pool().Exec(ctx, `UPDATE eval_runs SET heartbeat_at = NULL WHERE id = $1`, never.ID); err != nil {
		t.Fatal(err)
	}
	if ok, err := st.ClaimRun(ctx, "demo", never.ID, "b", time.Minute); err != nil || !ok {
		t.Fatalf("ClaimRun of a run with no heartbeat: %v, %v; want true", ok, err)
	}
	if ok, err := st.ClaimRun(ctx, "demo", "not-a-uuid", "b", time.Minute); err != nil || ok {
		t.Fatalf("ClaimRun of an id that is not a UUID: %v, %v; want false", ok, err)
	}
}

func TestHeartbeat(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	run := reuseRun(t, st, "demo")
	heartbeatAgo(t, st, run.ID, 30*time.Second)
	_, before := runLeaseOf(t, st, run.ID)
	held, err := st.HeartbeatRun(ctx, "demo", run.ID, "a")
	if err != nil || !held {
		t.Fatalf("the owner's HeartbeatRun: %v, %v; want true", held, err)
	}
	if _, after := runLeaseOf(t, st, run.ID); !after.After(before.Add(20 * time.Second)) {
		t.Fatalf("the heartbeat moved from %s to %s, want about 30 seconds on", before, after)
	}
	for name, owner := range map[string]string{"another owner": "b", "no owner": ""} {
		if held, err := st.HeartbeatRun(ctx, "demo", run.ID, owner); err != nil || held {
			t.Errorf("HeartbeatRun by %s: %v, %v; want false", name, held, err)
		}
	}
	if held, err := st.HeartbeatRun(ctx, "other", run.ID, "a"); err != nil || held {
		t.Errorf("HeartbeatRun in another project: %v, %v; want false", held, err)
	}
	run.Status = core.RunDone
	if err := st.UpdateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	if held, err := st.HeartbeatRun(ctx, "demo", run.ID, "a"); err != nil || held {
		t.Errorf("HeartbeatRun of a done run: %v, %v; want false", held, err)
	}
}
