// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/signin"
)

// startedExperiment is the slice with support.reply split default 90 and concise 10 (small-1 on both) and the
// experiment exp1 on it, started through the start route. It returns the server and a change key named agent.
func startedExperiment(t *testing.T) (*servertest.Server, string) {
	t.Helper()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), fakevendor.Start(t))
	put(t, srv, "operation", "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1"},"variants":[`+
		`{"name":"default","weight":90,"settings":{"model":"small-1"}},{"name":"concise","weight":10,"settings":{"model":"small-1"}}]}`)
	put(t, srv, "experiment", "exp1", `{"operation":"support.reply","primary":{"metric":"cost_per_call"}}`)
	key, _ := rolesNewKey(t, srv, "agent", core.RoleChange)
	if status, v := abPost(t, srv, "/admin/v1/experiments/exp1/start", "", rolesAs(key)...); status != http.StatusOK {
		t.Fatalf("start exp1: %d %v", status, v)
	}
	return srv, key
}

// changesSince returns the changes of project demo after change id, oldest first.
func changesSince(t *testing.T, srv *servertest.Server, id int64) []core.Change {
	t.Helper()
	chs, err := srv.Store.ListChanges(context.Background(), "demo", "", "", 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	var out []core.Change
	for i := len(chs) - 1; i >= 0; i-- {
		if chs[i].ID > id {
			out = append(out, chs[i])
		}
	}
	return out
}

// opWeights reads the variant weights of operation name, by variant.
func opWeights(t *testing.T, srv *servertest.Server, name string) map[string]int {
	t.Helper()
	obj, err := srv.Store.GetObject(context.Background(), "demo", core.KindOperation, name)
	if err != nil {
		t.Fatal(err)
	}
	var op core.OperationSpec
	if err := json.Unmarshal(obj.Spec, &op); err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, v := range op.Variants {
		out[v.Name] = v.Weight
	}
	return out
}

func TestStopExperiment(t *testing.T) {
	srv, key := startedExperiment(t)
	before := lastChange(t, srv)
	status, v := abPost(t, srv, "/admin/v1/experiments/exp1/stop", "", rolesAs(key)...)
	if status != http.StatusOK {
		t.Fatalf("stop: %d %v", status, v)
	}
	if w := abWriteOf(t, v); len(w.Objects) != 1 || len(w.Changes) != 1 || w.Changes[0].Kind != core.KindExperiment {
		t.Fatalf("stop answered %+v, want the experiment's object and change", w)
	}

	d := experimentDetail(t, srv, "exp1")
	if d.Spec.State != core.ExperimentStopped || d.Spec.EndedAt == nil || d.Spec.EndReason != "stopped by agent" || d.Spec.Shipped != "" {
		t.Fatalf("after the stop: %+v, want stopped by agent with ended_at", d.Spec)
	}
	if w := opWeights(t, srv, "support.reply"); w["default"] != 90 || w["concise"] != 10 {
		t.Fatalf("after the stop the weights are %v, want default 90 and concise 10", w)
	}
	chs := changesSince(t, srv, before)
	if len(chs) != 1 || chs[0].Kind != core.KindExperiment || chs[0].Name != "exp1" || chs[0].Reason != "test" || chs[0].Actor != "agent" {
		t.Fatalf("the stop wrote %+v, want one change of experiment exp1 with reason test by agent", chs)
	}

	resp, body := srv.Do(t, "GET", "/admin/v1/resolve?operation=support.reply&unit=u1", "")
	if r := decode(t, body); resp.StatusCode != http.StatusOK || r["experiment"] != nil {
		t.Fatalf("resolve after the stop: %d %s, want no experiment", resp.StatusCode, body)
	}
}

func TestStopRefusals(t *testing.T) {
	srv, key := startedExperiment(t)
	put(t, srv, "experiment", "exp2", `{"operation":"support.reply","primary":{"metric":"cost_per_call"}}`)
	readKey, _ := rolesNewKey(t, srv, "reader", core.RoleRead)
	before := lastChange(t, srv)

	status, v := abPost(t, srv, "/admin/v1/experiments/exp2/stop", "", rolesAs(key)...)
	wantPrefix(t, status, v, http.StatusConflict, "conflict", "draft: experiment exp2 is draft, not running")
	status, v = abPost(t, srv, "/admin/v1/experiments/nope/stop", "", rolesAs(key)...)
	wantPrefix(t, status, v, http.StatusNotFound, "not_found", "")
	status, v = abPost(t, srv, "/admin/v1/experiments/exp1/stop", "", rolesAs(readKey)...)
	wantPrefix(t, status, v, http.StatusForbidden, "forbidden", "")
	resp, body := srv.Do(t, "POST", "/admin/v1/experiments/exp1/stop", "", rolesAs(key, core.HeaderReason, longNote)...)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", tooLongNote)
	if after := lastChange(t, srv); after != before {
		t.Fatalf("the refusals wrote changes %d to %d", before, after)
	}

	if status, v := abPost(t, srv, "/admin/v1/experiments/exp1/stop", "", rolesAs(key)...); status != http.StatusOK {
		t.Fatalf("stop: %d %v", status, v)
	}
	before = lastChange(t, srv)
	status, v = abPost(t, srv, "/admin/v1/experiments/exp1/stop", "", rolesAs(key)...)
	wantPrefix(t, status, v, http.StatusConflict, "conflict", "stopped: experiment exp1 is stopped, not running")
	if after := lastChange(t, srv); after != before {
		t.Fatalf("the second stop wrote changes %d to %d", before, after)
	}
}

// A signed-in user's email can be longer than end_reason's 256 bytes: the stop still goes through, with the
// email cut at a rune boundary.
func TestStopLongName(t *testing.T) {
	srv, idp := signInServer(t, "example.com")
	srv.RegisterSlice(t, fakevendor.Start(t), fakevendor.Start(t))
	setMembers(t, srv, `{"@example.com":"change"}`)
	put(t, srv, "operation", "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1"},"variants":[`+
		`{"name":"default","weight":90},{"name":"concise","weight":10}]}`)
	put(t, srv, "experiment", "exp1", `{"operation":"support.reply","primary":{"metric":"cost_per_call"}}`)
	if status, v := abPost(t, srv, "/admin/v1/experiments/exp1/start", ""); status != http.StatusOK {
		t.Fatalf("start exp1: %d %v", status, v)
	}
	email := strings.Repeat("é", 130) + "@example.com" // 272 bytes
	session := cookieNamed(signIn(t, srv, idp, email), signin.SessionCookie)
	if session == nil {
		t.Fatal("sign-in gave no session cookie")
	}
	status, v := abPost(t, srv, "/admin/v1/experiments/exp1/stop", "", "Authorization", "", "Cookie", signin.SessionCookie+"="+session.Value)
	if status != http.StatusOK {
		t.Fatalf("stop by %d bytes of email: %d %v", len(email), status, v)
	}
	want := "stopped by " + strings.Repeat("é", 122) // 255 bytes: one more é would be 257
	if got := experimentDetail(t, srv, "exp1").Spec.EndReason; got != want {
		t.Fatalf("end_reason %q (%d bytes), want %q", got, len(got), want)
	}
}

func TestStopDryRun(t *testing.T) {
	srv, key := startedExperiment(t)
	before := lastChange(t, srv)
	status, v := abPost(t, srv, "/admin/v1/experiments/exp1/stop?dry_run=true", "", rolesAs(key)...)
	if w := abWriteOf(t, v); status != http.StatusOK || len(w.Changes) != 1 || w.Changes[0].ID != 0 {
		t.Fatalf("dry run: %d %v, want one change with id 0", status, v)
	}
	if d := experimentDetail(t, srv, "exp1"); d.Spec.State != core.ExperimentRunning || d.Spec.EndedAt != nil {
		t.Fatalf("after the dry run: %+v, want it still running", d.Spec)
	}
	if after := lastChange(t, srv); after != before {
		t.Fatalf("the dry run wrote changes %d to %d", before, after)
	}
}

func TestConcludeFromRunning(t *testing.T) {
	srv, key := startedExperiment(t)
	before := lastChange(t, srv)
	status, v := abPost(t, srv, "/admin/v1/experiments/exp1/conclude", `{"ship":"concise"}`, rolesAs(key)...)
	if status != http.StatusOK {
		t.Fatalf("conclude: %d %v", status, v)
	}
	if w := abWriteOf(t, v); len(w.Changes) != 2 || w.Changes[0].Kind != core.KindOperation || w.Changes[1].Kind != core.KindExperiment {
		t.Fatalf("conclude answered %+v, want the operation's change then the experiment's", w.Changes)
	}
	if w := opWeights(t, srv, "support.reply"); w["concise"] != 100 || w["default"] != 0 {
		t.Fatalf("after the conclude the weights are %v, want concise 100 and default 0", w)
	}
	d := experimentDetail(t, srv, "exp1")
	if d.Spec.State != core.ExperimentConcluded || d.Spec.Shipped != "concise" || d.Spec.EndedAt == nil || d.Spec.EndReason != "concluded" {
		t.Fatalf("after the conclude: %+v, want concluded, shipped concise, end_reason concluded", d.Spec)
	}
	chs := changesSince(t, srv, before)
	if len(chs) != 2 || chs[0].Reason != "test" || chs[1].Reason != "test" {
		t.Fatalf("the conclude wrote %+v, want two changes with reason test", chs)
	}
}

func TestConcludeFromStoppedKeepsEnd(t *testing.T) {
	srv, key := startedExperiment(t)
	if status, v := abPost(t, srv, "/admin/v1/experiments/exp1/stop", "", rolesAs(key)...); status != http.StatusOK {
		t.Fatalf("stop: %d %v", status, v)
	}
	stopped := experimentDetail(t, srv, "exp1").Spec
	status, v := abPost(t, srv, "/admin/v1/experiments/exp1/conclude", `{"ship":"default"}`, rolesAs(key)...)
	if status != http.StatusOK {
		t.Fatalf("conclude: %d %v", status, v)
	}
	d := experimentDetail(t, srv, "exp1")
	if d.Spec.State != core.ExperimentConcluded || d.Spec.Shipped != "default" || d.Spec.EndedAt == nil ||
		!d.Spec.EndedAt.Equal(*stopped.EndedAt) || d.Spec.EndReason != "stopped by agent" {
		t.Fatalf("after the conclude: %+v, want concluded with the stop's ended_at %s and end_reason", d.Spec, stopped.EndedAt)
	}
	if w := opWeights(t, srv, "support.reply"); w["default"] != 100 || w["concise"] != 0 {
		t.Fatalf("after the conclude the weights are %v, want default 100 and concise 0", w)
	}
	if n := len(d.Phases); n != 1 || d.Phases[0].End == nil || !d.Phases[0].End.Equal(*stopped.EndedAt) {
		t.Fatalf("phases %+v, want one that ends at the stop", d.Phases)
	}
}

func TestConcludeRefusals(t *testing.T) {
	srv, key := startedExperiment(t)
	put(t, srv, "experiment", "exp2", `{"operation":"support.reply","primary":{"metric":"cost_per_call"}}`)
	readKey, _ := rolesNewKey(t, srv, "reader", core.RoleRead)
	conclude := "/admin/v1/experiments/exp1/conclude"
	before := lastChange(t, srv)

	status, v := abPost(t, srv, conclude, `{}`, rolesAs(key)...)
	wantPrefix(t, status, v, http.StatusBadRequest, "invalid", "ship is required")
	status, v = abPost(t, srv, conclude, `{"ship":"nope"}`, rolesAs(key)...)
	wantPrefix(t, status, v, http.StatusBadRequest, "invalid", "operation support.reply has no variant nope")
	status, v = abPost(t, srv, "/admin/v1/experiments/exp2/conclude", `{"ship":"default"}`, rolesAs(key)...)
	wantPrefix(t, status, v, http.StatusConflict, "conflict", "draft: experiment exp2 has not started")
	status, v = abPost(t, srv, conclude, `{"ship":"default"}`, rolesAs(readKey)...)
	wantPrefix(t, status, v, http.StatusForbidden, "forbidden", "")
	resp, body := srv.Do(t, "POST", conclude, `{"ship":"default"}`, rolesAs(key, core.HeaderReason, longNote)...)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", tooLongNote)
	status, v = abPost(t, srv, conclude+"?dry_run=true", `{"ship":"concise"}`, rolesAs(key)...)
	if w := abWriteOf(t, v); status != http.StatusOK || len(w.Changes) != 2 || w.Changes[0].ID != 0 || w.Changes[1].ID != 0 {
		t.Fatalf("dry run: %d %v, want two changes with id 0", status, v)
	}
	if d := experimentDetail(t, srv, "exp1"); d.Spec.State != core.ExperimentRunning || d.Spec.Shipped != "" {
		t.Fatalf("after the dry run: %+v, want it still running", d.Spec)
	}
	if w := opWeights(t, srv, "support.reply"); w["default"] != 90 || w["concise"] != 10 {
		t.Fatalf("after the dry run the weights are %v, want default 90 and concise 10", w)
	}
	if after := lastChange(t, srv); after != before {
		t.Fatalf("the refusals and the dry run wrote changes %d to %d", before, after)
	}

	if status, v := abPost(t, srv, conclude, `{"ship":"default"}`, rolesAs(key)...); status != http.StatusOK {
		t.Fatalf("conclude: %d %v", status, v)
	}
	before = lastChange(t, srv)
	status, v = abPost(t, srv, conclude, `{"ship":"default"}`, rolesAs(key)...)
	wantPrefix(t, status, v, http.StatusConflict, "conflict", "concluded: experiment exp1 is already concluded; create a new one")
	status, v = abPost(t, srv, "/admin/v1/experiments/exp1/start", "", rolesAs(key)...)
	wantPrefix(t, status, v, http.StatusConflict, "conflict", "concluded")
	status, v = abPost(t, srv, "/admin/v1/experiments/exp1/stop", "", rolesAs(key)...)
	wantPrefix(t, status, v, http.StatusConflict, "conflict", "concluded: experiment exp1 is concluded, not running")
	if after := lastChange(t, srv); after != before {
		t.Fatalf("the refusals after the conclude wrote changes %d to %d", before, after)
	}
}

func TestConcludeOperationGone(t *testing.T) {
	srv, key := startedExperiment(t)
	if status, v := abPost(t, srv, "/admin/v1/experiments/exp1/stop", "", rolesAs(key)...); status != http.StatusOK {
		t.Fatalf("stop: %d %v", status, v)
	}
	if resp, body := srv.Do(t, "DELETE", "/admin/v1/objects/operation/support.reply", "", core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("delete support.reply: %d %s", resp.StatusCode, body)
	}
	status, v := abPost(t, srv, "/admin/v1/experiments/exp1/conclude", `{"ship":"default"}`, rolesAs(key)...)
	wantPrefix(t, status, v, http.StatusNotFound, "not_found", "operation support.reply does not exist")
}

func TestStopShowsEvent(t *testing.T) {
	srv, key := startedExperiment(t)
	if status, v := abPost(t, srv, "/admin/v1/experiments/exp1/stop", "", rolesAs(key)...); status != http.StatusOK {
		t.Fatalf("stop: %d %v", status, v)
	}
	d := experimentDetail(t, srv, "exp1")
	if len(d.Events) != 1 {
		t.Fatalf("events %+v, want one stop", d.Events)
	}
	if e := d.Events[0]; e.Type != core.EventStop || e.Kind != core.KindExperiment || e.Name != "exp1" || e.Phase != 1 || e.ChangeID == 0 || e.Detail != "" {
		t.Fatalf("event %+v, want a stop of experiment exp1 in phase 1", e)
	}
}
