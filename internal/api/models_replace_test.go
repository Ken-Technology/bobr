// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/modelops"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

type replaceAnswer struct {
	Compare   modelops.Compare      `json:"compare"`
	Refs      []modelops.ReplaceRef `json:"refs"`
	Created   *core.Object          `json:"created"`
	ChangeSet *core.ChangeSet       `json:"change_set"`
	Changes   []core.Change         `json:"changes"`
	Warnings  []core.CheckResult    `json:"warnings"`
}

func TestReplaceModelOneSetOneUndo(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	put(t, srv, "model", "large-1", `{"types":["chat"],"capabilities":{"thinking_levels":["medium","high"],"context_window":200000},`+
		`"price":{"input":3,"output":15},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"large-1"}]}]}`)
	put(t, srv, "budget", "team-cap", `{"match":{"model":["small-1"]},"limit":10}`)
	ctx := context.Background()
	replace := func(query, body string, header ...string) (*http.Response, []byte) {
		return srv.Do(t, "POST", "/admin/v1/models/replace"+query, body,
			append([]string{core.HeaderReason, "move to large-1"}, header...)...)
	}
	ok := func(resp *http.Response, body []byte) replaceAnswer {
		t.Helper()
		var ans replaceAnswer
		if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &ans) != nil {
			t.Fatalf("replace: %d %s", resp.StatusCode, body)
		}
		return ans
	}
	stored := func(kind core.Kind, name string) *core.Object {
		t.Helper()
		obj, err := srv.Store.GetObject(ctx, srv.Project, kind, name)
		if err != nil {
			t.Fatalf("%s %s: %v", kind, name, err)
		}
		return obj
	}
	all := `{"from":["small-1"],"to":"large-1"}`
	reply := "operation/support.reply#/settings/model"

	// The preview: both places, the level low maps to on large-1, and nothing written.
	ans := ok(replace("?dry_run=true", all))
	var ids []string
	for _, r := range ans.Refs {
		ids = append(ids, r.ID)
	}
	if !slices.Equal(ids, []string{"budget/team-cap#/match/model/0", reply}) || !ans.Refs[0].Ticked || !ans.Refs[1].Ticked {
		t.Fatalf("refs %+v", ans.Refs)
	}
	if r := ans.Refs[1]; r.Thinking != "low" || r.NewThinking != "medium" || r.ThinkingNote != "low is not a level of large-1: it will use medium" {
		t.Fatalf("thinking %+v", r)
	}
	if !ans.Compare.To.Exists || ans.Compare.To.PriceOutput != 15 || ans.Compare.From[0].Name != "small-1" || ans.Created != nil {
		t.Fatalf("compare %+v, created %v", ans.Compare, ans.Created)
	}
	if ans.ChangeSet == nil || ans.ChangeSet.ID != 0 || ans.ChangeSet.Size != 2 || len(ans.Changes) != 2 {
		t.Fatalf("dry run set %+v, %d changes", ans.ChangeSet, len(ans.Changes))
	}
	if v := stored(core.KindBudget, "team-cap").Version; v != 1 {
		t.Fatalf("a dry run wrote budget team-cap: version %d", v)
	}

	// The CLI's preview, against the route: the outcome, each model compared, the places, then the note.
	out := srv.MustCLI(t, "model", "replace", "small-1", "--with", "large-1", "--dry-run")
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	wantOut := []string{
		"dry run: replacing small-1 with large-1 would change 2 objects; nothing was written",
		"small-1: 1/2 USD per million tokens in/out; context unknown; thinking low, medium, high; vendors fake-a, fake-b",
		"large-1: 3/15 USD per million tokens in/out; context 200000; thinking medium, high; vendors fake-a",
		"PLACE FIELD CHANGE THINKING",
		"budget/team-cap#/match/model/0 match models add",
		"operation/support.reply#/settings/model model swap low -> medium",
		"note: operation/support.reply#/settings/model: low is not a level of large-1: it will use medium",
	}
	if len(lines) != len(wantOut) {
		t.Fatalf("bobr model replace --dry-run: %d lines, want %d:\n%s", len(lines), len(wantOut), out)
	}
	for i, want := range wantOut {
		if !slices.Equal(strings.Fields(lines[i]), strings.Fields(want)) { // columns are padded, so compare the words
			t.Fatalf("bobr model replace --dry-run, line %d: want %q in\n%s", i+1, want, out)
		}
	}

	// Below admin: the budget needs the admin role; the operation alone is one change, with no set.
	opVersion := stored(core.KindOperation, "support.reply").Version
	changeKey := []string{"Authorization", "Bearer " + tenancyKey(t, srv, "ops-1", core.RoleChange), core.HeaderOnBehalf, "OPS-1"}
	resp, body := replace("?dry_run=true", all, changeKey...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "this change to budget team-cap needs the admin role")
	resp, body = replace("", all, changeKey...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "this change to budget team-cap needs the admin role")
	ans = ok(replace("?dry_run=true", `{"from":["small-1"],"to":"large-1","refs":["`+reply+`"]}`, changeKey...))
	if ans.ChangeSet != nil || len(ans.Changes) != 1 || ans.Refs[0].Ticked {
		t.Fatalf("one place: set %+v, %d changes, budget ticked %v", ans.ChangeSet, len(ans.Changes), ans.Refs[0].Ticked)
	}
	if v := stored(core.KindOperation, "support.reply").Version; v != opVersion {
		t.Fatalf("a refused or dry replace wrote operation support.reply: version %d", v)
	}

	// One apply: one change set holding both changes.
	ans = ok(replace("", all))
	if ans.ChangeSet == nil || ans.ChangeSet.ID == 0 || ans.ChangeSet.Size != 2 || ans.ChangeSet.Title != "Replace small-1 with large-1" {
		t.Fatalf("set %+v", ans.ChangeSet)
	}
	set, changes, err := srv.Store.GetChangeSet(ctx, srv.Project, ans.ChangeSet.ID)
	if err != nil || set.Note != "move to large-1" || len(changes) != 2 {
		t.Fatalf("stored set %+v, %d changes, %v", set, len(changes), err)
	}
	for _, c := range changes {
		if c.ChangeSet == nil || *c.ChangeSet != set.ID {
			t.Fatalf("change %d is not in set %d", c.ID, set.ID)
		}
	}
	var op core.OperationSpec
	if err := json.Unmarshal(stored(core.KindOperation, "support.reply").Spec, &op); err != nil ||
		op.Settings.Model != "large-1" || op.Settings.Thinking != "medium" || op.Settings.MaxTokens != 512 {
		t.Fatalf("operation %+v %v", op.Settings, err)
	}
	var budget core.BudgetSpec
	if err := json.Unmarshal(stored(core.KindBudget, "team-cap").Spec, &budget); err != nil ||
		!slices.Equal(budget.Match.Model, []string{"small-1", "large-1"}) {
		t.Fatalf("budget match %v %v", budget.Match.Model, err)
	}

	// Refusals.
	resp, body = replace("", `{"from":["nope-9"],"to":"large-1"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "model nope-9 does not exist")
	resp, body = replace("", `{"from":["small-1"],"to":"large-1","refs":["override/t9#/settings/model"]}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "override/t9#/settings/model does not name small-1")
	resp, body = replace("", `{"from":["small-1"],"to":"large-1","colour":"red"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	resp, body = srv.Do(t, "POST", "/admin/v1/models/replace", all)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", core.HeaderReason+" is required")

	// A place that cannot take the model: the preview names it and writes nothing; the apply refuses.
	put(t, srv, "operation", "support.classify", `{"group":"support","type":"chat","settings":{"model":"small-1","vendors":["fake-b"]}}`)
	classify := "operation/support.classify#/settings/model"
	ans = ok(replace("?dry_run=true", all))
	i := slices.IndexFunc(ans.Refs, func(r modelops.ReplaceRef) bool { return r.ID == classify })
	if i < 0 || ans.Refs[i].Problem != "large-1 is routed to none of the vendors this setting orders: fake-b" ||
		ans.ChangeSet != nil || len(ans.Changes) != 0 {
		t.Fatalf("problem preview %+v", ans)
	}
	resp, body = replace("", all)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", classify+": large-1 is routed to none of the vendors this setting orders: fake-b")

	// A model not there yet is added as a copy, in the same set.
	ans = ok(replace("?dry_run=true", `{"from":["small-1"],"to":"small-3","refs":["budget/team-cap#/match/model/0"],"create":{"catalog":"acme/small-3"}}`))
	if ans.Created == nil || ans.Created.Name != "small-3" || ans.Compare.To.Exists || ans.ChangeSet == nil || ans.ChangeSet.Size != 2 ||
		!slices.Contains(ans.Warnings, core.CheckResult{Name: "replace", Message: "the prices and capabilities are small-1's: check them for acme/small-3",
			Advisory: true}) {
		t.Fatalf("create %+v", ans)
	}
	if _, err := srv.Store.GetObject(ctx, srv.Project, core.KindModel, "small-3"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("a dry run added small-3: %v", err)
	}
}

// replaceRacer is a store whose next PutMany, once armed, first writes budget team-cap with limit 20: a write that
// lands between the replace's read and its own.
type replaceRacer struct {
	core.Store
	armed atomic.Bool
}

func (s *replaceRacer) PutMany(ctx context.Context, puts []core.PutObject) ([]core.Object, []core.Change, error) {
	if s.armed.CompareAndSwap(true, false) {
		if _, _, err := s.Store.Put(ctx, core.PutObject{Project: puts[0].Project, Kind: core.KindBudget, Name: "team-cap",
			Spec: json.RawMessage(`{"match":{"model":["small-1"]},"limit":20}`), Reason: "race", Actor: "racer", ActorKind: "system"}); err != nil {
			return nil, nil, err
		}
	}
	return s.Store.PutMany(ctx, puts)
}

// Each write of a replace expects the version the plan read: a write made in between answers 409, and the replace
// writes nothing, so the write in between stands.
func TestReplaceModelPinsVersions(t *testing.T) {
	racer := &replaceRacer{}
	srv := servertest.Start(t, func(p *api.Parts) { racer.Store, p.Store = p.Store, racer })
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	put(t, srv, "model", "large-1", `{"types":["chat"],"capabilities":{"thinking_levels":["medium","high"]},`+
		`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"large-1"}]}]}`)
	put(t, srv, "budget", "team-cap", `{"match":{"model":["small-1"]},"limit":10}`)
	ctx := context.Background()
	opBefore, err := srv.Store.GetObject(ctx, srv.Project, core.KindOperation, "support.reply")
	if err != nil {
		t.Fatal(err)
	}

	racer.armed.Store(true)
	resp, body := srv.Do(t, "POST", "/admin/v1/models/replace", `{"from":["small-1"],"to":"large-1"}`, core.HeaderReason, "move")
	wantError(t, resp, body, http.StatusConflict, "conflict", "")
	if racer.armed.Load() {
		t.Fatal("the write in between never landed")
	}
	var budget core.BudgetSpec
	if obj, err := srv.Store.GetObject(ctx, srv.Project, core.KindBudget, "team-cap"); err != nil || json.Unmarshal(obj.Spec, &budget) != nil ||
		budget.Limit != 20 || !slices.Equal(budget.Match.Model, []string{"small-1"}) {
		t.Fatalf("budget team-cap %+v %v, want the write in between", budget, err)
	}
	if op, err := srv.Store.GetObject(ctx, srv.Project, core.KindOperation, "support.reply"); err != nil || op.Version != opBefore.Version {
		t.Fatalf("operation support.reply %+v %v: a refused replace wrote it", op, err)
	}
}
