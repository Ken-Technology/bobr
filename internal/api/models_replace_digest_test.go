// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestReplaceModelDigestOnlyPinsAnApply: the same plan answers the same digest; a dry run is never refused for a
// stale expect; and an apply without expect writes the plan it makes now, a place added since the preview included,
// as before the digest (the CLI sends none).
func TestReplaceModelDigestOnlyPinsAnApply(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	put(t, srv, "model", "large-1", `{"types":["chat"],"price":{"input":3,"output":15},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"large-1"}]}]}`)
	replace := func(query, body string) (*http.Response, replaceAnswer, []byte) {
		t.Helper()
		resp, raw := srv.Do(t, "POST", "/admin/v1/models/replace"+query, body, core.HeaderReason, "move to large-1")
		var ans replaceAnswer
		if err := json.Unmarshal(raw, &ans); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		return resp, ans, raw
	}
	_, first, _ := replace("?dry_run=true", `{"from":["small-1"],"to":"large-1"}`)
	_, again, _ := replace("?dry_run=true", `{"from":["small-1"],"to":"large-1"}`)
	if first.Digest == "" || first.Digest != again.Digest {
		t.Fatalf("two previews of one plan: %q and %q, want one digest", first.Digest, again.Digest)
	}
	put(t, srv, "budget", "late-cap", `{"match":{"model":["small-1"]},"limit":3}`)
	resp, dry, raw := replace("?dry_run=true", `{"from":["small-1"],"to":"large-1","expect":"`+first.Digest+`"}`)
	if resp.StatusCode != http.StatusOK || dry.Digest == first.Digest || len(dry.Changes) != len(first.Changes)+1 {
		t.Fatalf("a dry run with a stale expect: %d %s, want the new plan with a new digest", resp.StatusCode, raw)
	}
	if resp, _, raw := replace("", `{"from":["small-1"],"to":"large-1"}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("an apply without expect: %d %s", resp.StatusCode, raw)
	}
	b, err := srv.Store.GetObject(context.Background(), srv.Project, core.KindBudget, "late-cap")
	if err != nil || b.Version != 2 {
		t.Fatalf("late-cap after an apply without expect: %+v %v, want it written", b, err)
	}
}

// TestReplaceModelAddedModelContextFromCatalog: the model a replace adds compares at the context window of the
// catalog identity the copy is given.
func TestReplaceModelAddedModelContextFromCatalog(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	if _, err := srv.Store.Pool().Exec(context.Background(), `INSERT INTO catalog_models (id, lab, name, status, context_window, source, first_seen_run, last_seen_run, updated_run)
		VALUES ('acme/large-9', 'acme', 'large-9', 'ga', 300000, 'test', 0, 0, 0)
		ON CONFLICT (id) DO UPDATE SET context_window = 300000`); err != nil {
		t.Fatal(err)
	}
	resp, body := srv.Do(t, "POST", "/admin/v1/models/replace?dry_run=true", `{"from":["small-1"],"to":"large-9","create":{"catalog":"acme/large-9"}}`,
		core.HeaderReason, "test")
	var ans replaceAnswer
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &ans) != nil || ans.Compare.To.Exists || ans.Compare.To.ContextWindow != 300000 {
		t.Fatalf("replace: %d %s, want large-9 added at its catalog's 300000", resp.StatusCode, body)
	}
}
