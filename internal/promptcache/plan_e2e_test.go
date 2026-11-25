// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// sourceInsertPlan inserts an active cache plan for demo's operation, variant default, and returns its id.
func sourceInsertPlan(t *testing.T, srv *servertest.Server, operation, plan string) int64 {
	t.Helper()
	var id int64
	err := srv.Store.Pool().QueryRow(context.Background(), `
		INSERT INTO cache_plans (project, operation, variant, plan, expected_read_share, saving_usd_day, active, created_at)
		VALUES ($1, $2, 'default', $3, 0.5, 1, true, now()) RETURNING id`, srv.Project, operation, plan).Scan(&id)
	if err != nil {
		t.Fatalf("insert cache plan: %v", err)
	}
	return id
}

// sourceRunJob runs the job cache.plan_source of the server once.
func sourceRunJob(t *testing.T, srv *servertest.Server) {
	t.Helper()
	for _, job := range srv.Parts.Jobs {
		if job.Name == "cache.plan_source" {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := job.Run(ctx, nil); err != nil {
				t.Fatalf("cache.plan_source: %v", err)
			}
			return
		}
	}
	t.Fatal("no job cache.plan_source")
}

// sourceChat sends one chat call on operation as tenant, wants a 200 and returns the call id.
func sourceChat(t *testing.T, srv *servertest.Server, operation, tenant, body string) string {
	t.Helper()
	resp, out := srv.Do(t, "POST", "/v1/chat/completions", body, core.HeaderOperation, operation, core.HeaderTenant, tenant)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chat as %s: %d %s", tenant, resp.StatusCode, out)
	}
	return resp.Header.Get(core.HeaderCallID)
}

// sourceBodies decodes the JSON body of every request v received.
func sourceBodies(t *testing.T, v *fakevendor.Vendor) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, r := range v.Requests() {
		var m map[string]any
		if err := json.Unmarshal(r.Body, &m); err != nil {
			t.Fatalf("vendor body %s: %v", r.Body, err)
		}
		out = append(out, m)
	}
	return out
}

// sourcePlanIDs reads cache_plan_id of every ledger row of a call.
func sourcePlanIDs(t *testing.T, srv *servertest.Server, callID string) []int64 {
	t.Helper()
	srv.Settle(t)
	rows, err := srv.Store.Pool().Query(context.Background(),
		`SELECT cache_plan_id FROM calls WHERE call_id = $1 ORDER BY attempt`, callID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(out) == 0 {
		t.Fatalf("call %s has no ledger row", callID)
	}
	return out
}

// sourceWantPlanID checks that every row of each call has cache_plan_id want.
func sourceWantPlanID(t *testing.T, srv *servertest.Server, want int64, callIDs ...string) {
	t.Helper()
	for _, id := range callIDs {
		for _, got := range sourcePlanIDs(t, srv, id) {
			if got != want {
				t.Errorf("call %s: cache_plan_id %d, want %d", id, got, want)
			}
		}
	}
}

const sourceHello = `{"model":"small-1","messages":[{"role":"system","content":"You answer support mail."},` +
	`{"role":"user","content":"Say hi to Ana"}]}`

func TestPlanReachesTheVendor(t *testing.T) {
	srv := servertest.Start(t)
	a := fakevendor.Start(t)
	srv.RegisterSlice(t, a, nil)
	planID := sourceInsertPlan(t, srv, "support.reply", `{"affinity":"tenant","affinity_split":1}`)
	sourceRunJob(t, srv)

	calls := []string{
		sourceChat(t, srv, "support.reply", "t1", sourceHello),
		sourceChat(t, srv, "support.reply", "t1", sourceHello),
		sourceChat(t, srv, "support.reply", "t1", sourceHello),
		sourceChat(t, srv, "support.reply", "t2", sourceHello),
	}
	bodies := sourceBodies(t, a)
	if len(bodies) != 4 {
		t.Fatalf("fake-a received %d requests, want 4", len(bodies))
	}
	keys := make([]string, 4)
	for i, b := range bodies {
		keys[i], _ = b["prompt_cache_key"].(string)
	}
	if !strings.HasPrefix(keys[0], "bobr-ten-") || keys[1] != keys[0] || keys[2] != keys[0] {
		t.Errorf("t1 keys %q, want one tenant key", keys[:3])
	}
	if !strings.HasPrefix(keys[3], "bobr-ten-") || keys[3] == keys[0] {
		t.Errorf("t2 key %q, want another tenant key than %q", keys[3], keys[0])
	}
	for _, k := range keys {
		if strings.Contains(k, "t1") || strings.Contains(k, "t2") {
			t.Errorf("key %q holds a tenant name", k)
		}
	}
	sourceWantPlanID(t, srv, planID, calls...)

	// The caller's own key goes as sent.
	own := sourceChat(t, srv, "support.reply", "t1", `{"model":"small-1","prompt_cache_key":"mine",`+
		`"messages":[{"role":"user","content":"Say hi to Ana"}]}`)
	bodies = sourceBodies(t, a)
	if got := bodies[len(bodies)-1]["prompt_cache_key"]; got != "mine" {
		t.Errorf("prompt_cache_key %v, want the caller's mine", got)
	}
	sourceWantPlanID(t, srv, 0, own)
}

func TestPlanMarksTheSystemBlock(t *testing.T) {
	srv := servertest.Start(t)
	a, b := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, a, b)
	srv.MustCLI(t, "model", "add", "small-b", "--tier", "fake-b", "--price-input", "1", "--price-output", "2")
	srv.MustCLI(t, "op", "add", "support.long", "--group", "support", "--model", "small-b", "--max-tokens", "512")
	planID := sourceInsertPlan(t, srv, "support.long", `{"ttl":"long","breakpoints":["system"],"affinity_split":1}`)
	sourceRunJob(t, srv)

	system, _ := json.Marshal(strings.Repeat("You answer support mail for a small shop. ", 120)) // over 5,000 bytes
	call := sourceChat(t, srv, "support.long", "t1", `{"model":"small-b","messages":[{"role":"system","content":`+
		string(system)+`},{"role":"user","content":"Say hi to Ana"}]}`)
	bodies := sourceBodies(t, b)
	if len(bodies) != 1 {
		t.Fatalf("fake-b received %d requests, want 1", len(bodies))
	}
	blocks, _ := bodies[0]["system"].([]any)
	if len(blocks) == 0 {
		t.Fatalf("fake-b body has no system blocks: %v", bodies[0])
	}
	last, _ := blocks[len(blocks)-1].(map[string]any)
	if cc, _ := last["cache_control"].(map[string]any); cc["type"] != "ephemeral" || cc["ttl"] != "1h" {
		t.Errorf("last system block cache_control %v, want ephemeral 1h", last["cache_control"])
	}
	if msgs, _ := bodies[0]["messages"].([]any); strings.Contains(string(sourceMustJSON(t, msgs)), "cache_control") {
		t.Errorf("a message carries a breakpoint the plan did not name: %v", msgs)
	}
	if len(a.Requests()) != 0 {
		t.Errorf("fake-a received %d requests, want 0", len(a.Requests()))
	}
	sourceWantPlanID(t, srv, planID, call)
}

func TestNoPlanAfterEnd(t *testing.T) {
	srv := servertest.Start(t)
	a := fakevendor.Start(t)
	srv.RegisterSlice(t, a, nil)
	planID := sourceInsertPlan(t, srv, "support.reply", `{"affinity":"tenant","affinity_split":1}`)
	sourceRunJob(t, srv)
	first := sourceChat(t, srv, "support.reply", "t1", sourceHello)
	sourceWantPlanID(t, srv, planID, first)

	if _, err := srv.Store.Pool().Exec(context.Background(),
		`UPDATE cache_plans SET active = false, ended_at = now(), end_reason = 'off' WHERE id = $1`, planID); err != nil {
		t.Fatal(err)
	}
	sourceRunJob(t, srv)
	next := sourceChat(t, srv, "support.reply", "t1", sourceHello)
	bodies := sourceBodies(t, a)
	if len(bodies) != 2 {
		t.Fatalf("fake-a received %d requests, want 2", len(bodies))
	}
	if k, ok := bodies[0]["prompt_cache_key"]; !ok {
		t.Errorf("the call under the plan carried no key")
	} else if k2, ok := bodies[1]["prompt_cache_key"]; ok {
		t.Errorf("the call after the plan ended carried key %v (was %v)", k2, k)
	}
	sourceWantPlanID(t, srv, 0, next)
}

// sourceMustJSON marshals v or fails the test.
func sourceMustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
