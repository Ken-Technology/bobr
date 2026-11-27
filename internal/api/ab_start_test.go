// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// A stopped experiment never starts again: testing again means a new experiment.
func TestStartStopped(t *testing.T) {
	srv := startSlice(t)
	start := "/admin/v1/experiments/draft-concise/start"
	if status, v := abPost(t, srv, start, `{"weights":{"default":90,"concise":10}}`); status != http.StatusOK {
		t.Fatalf("start: %d %v", status, v)
	}
	if status, v := abPost(t, srv, "/admin/v1/experiments/draft-concise/stop", ""); status != http.StatusOK {
		t.Fatalf("stop: %d %v", status, v)
	}
	before := lastChange(t, srv)
	status, v := abPost(t, srv, start, "")
	wantPrefix(t, status, v, http.StatusConflict, "conflict", "stopped: experiment draft-concise was stopped; create a new one to test again")
	if after := lastChange(t, srv); after != before {
		t.Fatalf("the refusal wrote changes %d to %d", before, after)
	}
}

// abStartRaceStore answers GetObject as if a write had landed between the experiment's write and its start: operation
// support.gone is deleted, and operation support.racy has lost its variants. The store's reference rules refuse
// either write while the experiment is a draft, so only such a race reaches the start's own checks.
type abStartRaceStore struct{ core.Store }

func (s abStartRaceStore) GetObject(ctx context.Context, project string, kind core.Kind, name string) (*core.Object, error) {
	obj, err := s.Store.GetObject(ctx, project, kind, name)
	if err != nil || kind != core.KindOperation {
		return obj, err
	}
	switch name {
	case "support.gone":
		return nil, core.Errorf(core.ErrNotFound, "operation %s does not exist", name)
	case "support.racy":
		o := *obj
		o.Spec = json.RawMessage(`{"group":"support","type":"chat","settings":{"model":"small-1"}}`)
		return &o, nil
	}
	return obj, nil
}

// A start refuses an experiment whose operation, or whose control, is gone, with 409 naming what is missing.
func TestStartRaces(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.Store = abStartRaceStore{p.Store} })
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	variants := `{"group":"support","type":"chat","settings":{"model":"small-1"},"variants":[{"name":"default","weight":90},{"name":"c","weight":10}]}`
	put(t, srv, "operation", "support.gone", variants)
	put(t, srv, "operation", "support.racy", variants)
	put(t, srv, "experiment", "gone-test", `{"operation":"support.gone","primary":{"metric":"cost_per_call"}}`)
	put(t, srv, "experiment", "racy-test", `{"operation":"support.racy","control":"c","primary":{"metric":"cost_per_call"}}`)
	before := lastChange(t, srv)

	status, v := abPost(t, srv, "/admin/v1/experiments/gone-test/start", "")
	wantPrefix(t, status, v, http.StatusConflict, "conflict", "operation: experiment gone-test names operation support.gone, which does not exist")
	status, v = abPost(t, srv, "/admin/v1/experiments/racy-test/start", "")
	wantPrefix(t, status, v, http.StatusConflict, "conflict", "control: operation support.racy has no variant c")
	if after := lastChange(t, srv); after != before {
		t.Fatalf("the refusals wrote changes %d to %d", before, after)
	}
}

// Phases come from the operation's change rows, read 500 at a time: an experiment whose operation changed more often
// than that still shows every phase.
func TestPhasesPastOnePage(t *testing.T) {
	srv := startSlice(t)
	if status, v := abPost(t, srv, "/admin/v1/experiments/draft-concise/start", `{"weights":{"default":90,"concise":10}}`); status != http.StatusOK {
		t.Fatalf("start: %d %v", status, v)
	}
	const changes = 501
	for i := 1; i <= changes; i++ {
		concise := 10 + 10*(i%2) // 20, 10, 20, ...: each change moves a weight, so each starts a phase
		spec := fmt.Sprintf(`{"group":"support","type":"chat","variants":[{"name":"default","weight":90,"settings":{"model":"draft-a"}},`+
			`{"name":"concise","weight":%d,"settings":{"model":"draft-b","max_tokens":256}}]}`, concise)
		if _, _, err := srv.Store.Put(context.Background(), core.PutObject{Project: "demo", Kind: core.KindOperation, Name: "support.draft",
			Spec: json.RawMessage(spec), Reason: "test", Actor: "test", ActorKind: "system"}); err != nil {
			t.Fatalf("change %d: %v", i, err)
		}
	}
	d := experimentDetail(t, srv, "draft-concise")
	if n := len(d.Phases); n != changes+1 {
		t.Fatalf("%d phases, want %d", n, changes+1)
	}
	first, last := d.Phases[0], d.Phases[changes]
	if first.Number != 1 || first.Weights["concise"] != 10 || last.Number != changes+1 || last.Weights["concise"] != 20 || last.End != nil {
		t.Fatalf("first phase %+v, last %+v; want phase 1 at concise 10, and phase %d at concise 20, still open", first, last, changes+1)
	}
}
