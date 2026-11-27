// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"context"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// nodesJob is the budget.nodes job of s; the test fails when there is none.
func nodesJob(t *testing.T, s *Service) api.Job {
	t.Helper()
	for _, j := range s.Jobs() {
		if j.Name == "budget.nodes" {
			return j
		}
	}
	t.Fatal("no budget.nodes job in Jobs()")
	return api.Job{}
}

func TestNodesJobIsRegistered(t *testing.T) {
	j := nodesJob(t, New(Options{Store: &fakeStore{}, Node: "n1"}))
	if j.Every != 10*time.Second || !j.PerProcess {
		t.Errorf("budget.nodes: every %v, per process %v; want 10s, true", j.Every, j.PerProcess)
	}
}

func TestNodesJobHeartbeats(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	s := New(Options{Store: st, Node: "n1"})
	if err := nodesJob(t, s).Run(ctx, nil); err != nil {
		t.Fatal(err)
	}
	live, err := st.LiveNodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(live) != 1 || live[0].ID != "n1" || live[0].Version == "" {
		t.Fatalf("live nodes after one round %+v, want n1 with a version", live)
	}
	if live[0].Version != buildVersion() {
		t.Errorf("n1 version %q, want the build's %q", live[0].Version, buildVersion())
	}

	s.Close(ctx)
	if live, err = st.LiveNodes(ctx); err != nil {
		t.Fatal(err)
	}
	if len(live) != 0 {
		t.Fatalf("live nodes after Close %+v, want none", live)
	}
}

// The binary's version, given in Options, is what the node saves.
func TestNodesJobSavesTheGivenVersion(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	if err := nodesJob(t, New(Options{Store: st, Node: "n1", Version: "v1.2.3"})).Run(ctx, nil); err != nil {
		t.Fatal(err)
	}
	live, err := st.LiveNodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(live) != 1 || live[0].Version != "v1.2.3" {
		t.Errorf("live nodes %+v, want n1 with version v1.2.3", live)
	}
}
