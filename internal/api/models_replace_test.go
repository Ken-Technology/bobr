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
	Refusal   string                `json:"refusal"`
	Warnings  []core.CheckResult    `json:"warnings"`
	Digest    string                `json:"digest"`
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
		"small-1: 1/2 USD per million tokens in/out; context unknown; thinking low, medium, high; vendors fake-a -> fake-b",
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
	// The note is optional, but one given is checked: a note over the limit refuses the whole replace.
	resp, body = srv.Do(t, "POST", "/admin/v1/models/replace", all, core.HeaderReason, longNote)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", tooLongNote)

	// A place that cannot take the model: the preview names it and writes nothing; the apply refuses.
	put(t, srv, "operation", "support.classify", `{"group":"support","type":"chat","settings":{"model":"small-1","vendors":["fake-b"]}}`)
	classify := "operation/support.classify#/settings/model"
	ans = ok(replace("?dry_run=true", all))
	i := slices.IndexFunc(ans.Refs, func(r modelops.ReplaceRef) bool { return r.ID == classify })
	if i < 0 || ans.Refs[i].Problem != "large-1 is routed to none of the vendors this setting orders: fake-b" ||
		ans.ChangeSet != nil || len(ans.Changes) != 0 || ans.Refusal != classify+": large-1 is routed to none of the vendors this setting orders: fake-b" {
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

// Two models replaced at once, one named twice: the set's title names each once, a place naming neither is refused
// with both names, and a model the replace adds is written for real in the same set as the place it fills.
func TestReplaceModelTwoModelsAndAdd(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	put(t, srv, "model", "small-2", `{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},`+
		`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-2"}]}]}`)
	put(t, srv, "model", "large-1", `{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},`+
		`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"large-1"}]}]}`)
	put(t, srv, "budget", "team-cap", `{"match":{"model":["small-2"]},"limit":10}`)
	ctx := context.Background()
	replace := func(query, body string) (*http.Response, []byte) {
		return srv.Do(t, "POST", "/admin/v1/models/replace"+query, body, core.HeaderReason, "move")
	}
	ok := func(resp *http.Response, body []byte) replaceAnswer {
		t.Helper()
		var ans replaceAnswer
		if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &ans) != nil {
			t.Fatalf("replace: %d %s", resp.StatusCode, body)
		}
		return ans
	}

	ans := ok(replace("", `{"from":["small-1","small-2","small-1"],"to":"large-1"}`))
	if len(ans.Compare.From) != 2 || ans.ChangeSet == nil || ans.ChangeSet.Title != "Replace small-1, small-2 with large-1" ||
		ans.ChangeSet.Size != 2 || ans.Created != nil {
		t.Fatalf("two models: compare %+v, set %+v, created %v", ans.Compare.From, ans.ChangeSet, ans.Created)
	}
	var budget core.BudgetSpec
	if obj, err := srv.Store.GetObject(ctx, srv.Project, core.KindBudget, "team-cap"); err != nil || json.Unmarshal(obj.Spec, &budget) != nil ||
		!slices.Equal(budget.Match.Model, []string{"small-2", "large-1"}) {
		t.Fatalf("budget match %v %v", budget.Match.Model, err)
	}
	resp, body := replace("", `{"from":["small-1","small-2"],"to":"large-1","refs":["override/t9#/settings/model"]}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "override/t9#/settings/model does not name small-1 or small-2")

	// An empty list of places changes none: nothing is written, and the answer says so.
	before, err := srv.Store.GetObject(ctx, srv.Project, core.KindBudget, "team-cap")
	if err != nil {
		t.Fatal(err)
	}
	ans = ok(replace("", `{"from":["large-1"],"to":"small-1","refs":[]}`))
	if ans.ChangeSet != nil || ans.Changes == nil || len(ans.Changes) != 0 || ans.Created != nil || len(ans.Refs) == 0 || ans.Refs[0].Ticked {
		t.Fatalf("no places: %+v", ans)
	}
	if after, err := srv.Store.GetObject(ctx, srv.Project, core.KindBudget, "team-cap"); err != nil || after.Version != before.Version {
		t.Fatalf("a replace of no places wrote budget team-cap: %+v %v", after, err)
	}

	// The added model and the place it fills land in one set, for real.
	ans = ok(replace("", `{"from":["large-1"],"to":"large-2","refs":["budget/team-cap#/match/model/1"],"create":{"catalog":"acme/large-2"}}`))
	if ans.Created == nil || ans.Created.Name != "large-2" || ans.Created.Version != 1 || ans.Compare.To.Exists ||
		ans.ChangeSet == nil || ans.ChangeSet.ID == 0 || ans.ChangeSet.Size != 2 {
		t.Fatalf("add: created %+v, set %+v", ans.Created, ans.ChangeSet)
	}
	_, changes, err := srv.Store.GetChangeSet(ctx, srv.Project, ans.ChangeSet.ID)
	if err != nil || len(changes) != 2 || !slices.ContainsFunc(changes, func(c core.Change) bool { return c.Kind == core.KindModel && c.Name == "large-2" }) {
		t.Fatalf("stored set: %+v %v", changes, err)
	}
	resp, body = replace("", `{"from":["large-1"],"to":"large-2","create":{"catalog":"acme/large-2"}}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "model large-2 exists: leave out create")
}

// A replace that adds a model for a vendor's newer id closes, as bobr, the open inbox item that offered that id; an
// item about another id stays open.
func TestReplaceModelClosesItsItems(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	ctx := context.Background()
	for _, it := range []core.InboxItem{
		{ID: "new_version:fake-b/small-1-1214:small-1", Kind: core.InboxNewVersion, Vendor: "fake-b", Model: "small-1", VendorModel: "small-1-1214"},
		{ID: "new_model:fake-a/swift-1", Kind: core.InboxNewModel, Vendor: "fake-a", VendorModel: "swift-1"},
	} {
		it.Title = "an upstream change"
		if _, _, err := srv.Store.AddInboxItem(ctx, srv.Project, it); err != nil {
			t.Fatal(err)
		}
	}
	resp, body := srv.Do(t, "POST", "/admin/v1/models/replace",
		`{"from":["small-1"],"to":"small-1-1214","create":{"vendor_models":{"fake-b":"small-1-1214"}}}`, core.HeaderReason, "move")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("replace: %d %s", resp.StatusCode, body)
	}
	items, err := srv.Store.ListInboxItems(ctx, core.InboxQuery{Project: srv.Project, Kinds: []string{core.InboxNewVersion, core.InboxNewModel}})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, it := range items {
		got[it.ID] = it.State + "/" + it.ResolvedBy
	}
	if got["new_version:fake-b/small-1-1214:small-1"] != "dismissed/" || got["new_model:fake-a/swift-1"] != "open/" {
		t.Fatalf("items %v: want the version item dismissed by bobr and swift-1 open", got)
	}
}

// An operation that takes its model from its group's default is listed, but a replace that does not name it leaves it
// as it is: it keeps following the group, which now runs the new model.
func TestReplaceModelLeavesFollowersAlone(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	put(t, srv, "model", "large-1", `{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},`+
		`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"large-1"}]}]}`)
	put(t, srv, "group", "support", `{"settings":{"model":"small-1"}}`)
	put(t, srv, "operation", "agents.plan", `{"group":"support","type":"chat"}`)
	ctx := context.Background()
	opBefore, err := srv.Store.GetObject(ctx, srv.Project, core.KindOperation, "agents.plan")
	if err != nil {
		t.Fatal(err)
	}

	resp, body := srv.Do(t, "POST", "/admin/v1/models/replace", `{"from":["small-1"],"to":"large-1"}`, core.HeaderReason, "move")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("replace: %d %s", resp.StatusCode, body)
	}
	var ans replaceAnswer
	if err := json.Unmarshal(body, &ans); err != nil {
		t.Fatal(err)
	}
	follower := "operation/agents.plan#/settings/model"
	i := slices.IndexFunc(ans.Refs, func(r modelops.ReplaceRef) bool { return r.ID == follower })
	if i < 0 || ans.Refs[i].Role != "follows" || ans.Refs[i].Action != "set" || ans.Refs[i].Ticked {
		t.Fatalf("follower %s: %+v", follower, ans.Refs)
	}
	for _, c := range ans.Changes {
		if c.Kind == core.KindOperation && c.Name == "agents.plan" {
			t.Fatalf("the replace changed operation agents.plan: %+v", c)
		}
	}
	if op, err := srv.Store.GetObject(ctx, srv.Project, core.KindOperation, "agents.plan"); err != nil || op.Version != opBefore.Version {
		t.Fatalf("operation agents.plan %+v %v: written by a replace that did not name it", op, err)
	}
	var group core.GroupSpec
	if obj, err := srv.Store.GetObject(ctx, srv.Project, core.KindGroup, "support"); err != nil || json.Unmarshal(obj.Spec, &group) != nil ||
		group.Settings.Model != "large-1" {
		t.Fatalf("group support %+v %v", group.Settings, err)
	}
}

// Below admin, what the project's admin_only setting locks is refused first, worded as apply words it, and the
// replace writes nothing.
func TestReplaceModelAdminOnly(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	put(t, srv, "model", "large-1", `{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},`+
		`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"large-1"}]}]}`)
	put(t, srv, "settings", "project", `{"admin_only":["support.reply"]}`)
	ctx := context.Background()
	before, err := srv.Store.GetObject(ctx, srv.Project, core.KindOperation, "support.reply")
	if err != nil {
		t.Fatal(err)
	}
	key := "Bearer " + tenancyKey(t, srv, "ops-1", core.RoleChange)
	for _, query := range []string{"?dry_run=true", ""} {
		resp, body := srv.Do(t, "POST", "/admin/v1/models/replace"+query, `{"from":["small-1"],"to":"large-1"}`,
			core.HeaderReason, "move", core.HeaderOnBehalf, "ops-1", "Authorization", key)
		wantError(t, resp, body, http.StatusForbidden, "forbidden", "operation support.reply is admin-only (project setting admin_only)")
	}
	if after, err := srv.Store.GetObject(ctx, srv.Project, core.KindOperation, "support.reply"); err != nil || after.Version != before.Version {
		t.Fatalf("a refused replace wrote operation support.reply: %+v %v", after, err)
	}
}

// replaceFollower sets up group support on small-1 with operation agents.plan following it, its own vendor order
// vendors, and large-1 routed to fake-a alone.
func replaceFollower(t *testing.T, vendors string) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	put(t, srv, "model", "large-1", `{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},`+
		`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"large-1"}]}]}`)
	put(t, srv, "group", "support", `{"settings":{"model":"small-1"}}`)
	put(t, srv, "operation", "agents.plan", `{"group":"support","type":"chat","settings":{"vendors":`+vendors+`}}`)
	return srv
}

// An operation left out that follows a default the replace moves, with a vendor the new model lacks in its own
// order, blocks the replace: the preview answers 200 with the refusal and the operation's problem, the apply refuses
// with the same sentence, and ticking the operation too lets it through with the vendors that fit.
func TestReplaceModelPreviewRefusesForAFollower(t *testing.T) {
	srv := replaceFollower(t, `["fake-a","fake-b"]`)
	group, follower := "group/support#/settings/model", "operation/agents.plan#/settings/model"
	wantProblem := "it takes its model from group support, which moves to large-1, and its vendor order names fake-b, " +
		"which large-1 is not routed to; change it too, so it keeps only the vendors large-1 is routed to, or leave group support out"
	wantRefusal := follower + ": " + wantProblem
	body := `{"from":["small-1"],"to":"large-1","refs":["` + group + `"]}`

	resp, raw := srv.Do(t, "POST", "/admin/v1/models/replace?dry_run=true", body, core.HeaderReason, "move")
	var ans replaceAnswer
	if resp.StatusCode != http.StatusOK || json.Unmarshal(raw, &ans) != nil {
		t.Fatalf("dry run: %d %s, want 200", resp.StatusCode, raw)
	}
	if ans.Refusal != wantRefusal || len(ans.Changes) != 0 || ans.ChangeSet != nil {
		t.Fatalf("dry run refusal %q, %d changes, set %v; want %q", ans.Refusal, len(ans.Changes), ans.ChangeSet, wantRefusal)
	}
	i := slices.IndexFunc(ans.Refs, func(r modelops.ReplaceRef) bool { return r.ID == follower })
	if i < 0 || ans.Refs[i].Ticked || ans.Refs[i].Problem != wantProblem {
		t.Fatalf("follower %+v", ans.Refs)
	}

	resp, raw = srv.Do(t, "POST", "/admin/v1/models/replace", body, core.HeaderReason, "move")
	wantError(t, resp, raw, http.StatusBadRequest, "invalid", wantRefusal)

	both := `{"from":["small-1"],"to":"large-1","refs":["` + group + `","` + follower + `"]}`
	resp, raw = srv.Do(t, "POST", "/admin/v1/models/replace?dry_run=true", both, core.HeaderReason, "move")
	ans = replaceAnswer{}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(raw, &ans) != nil || ans.Refusal != "" || len(ans.Changes) != 2 {
		t.Fatalf("both ticked, dry run: %d %s", resp.StatusCode, raw)
	}
	if resp, raw = srv.Do(t, "POST", "/admin/v1/models/replace", both, core.HeaderReason, "move"); resp.StatusCode != http.StatusOK {
		t.Fatalf("both ticked: %d %s", resp.StatusCode, raw)
	}
	var op core.OperationSpec
	if obj, err := srv.Store.GetObject(context.Background(), srv.Project, core.KindOperation, "agents.plan"); err != nil ||
		json.Unmarshal(obj.Spec, &op) != nil || op.Settings.Model != "large-1" || !slices.Equal(op.Settings.Vendors, []string{"fake-a"}) {
		t.Fatalf("agents.plan %+v %v", op.Settings, err)
	}
}

// A follower none of whose vendors the new model is routed to can only be fixed by leaving its default out.
func TestReplaceModelPreviewRefusesForAFollowerWithNoVendor(t *testing.T) {
	srv := replaceFollower(t, `["fake-b"]`)
	follower := "operation/agents.plan#/settings/model"
	want := follower + ": it takes its model from group support, which moves to large-1, and large-1 is routed to none " +
		"of the vendors it orders: fake-b; leave group support out, or change its vendor order first"
	body := `{"from":["small-1"],"to":"large-1","refs":["group/support#/settings/model"]}`
	resp, raw := srv.Do(t, "POST", "/admin/v1/models/replace?dry_run=true", body, core.HeaderReason, "move")
	var ans replaceAnswer
	if resp.StatusCode != http.StatusOK || json.Unmarshal(raw, &ans) != nil || ans.Refusal != want {
		t.Fatalf("dry run: %d %s, want refusal %q", resp.StatusCode, raw, want)
	}
	resp, raw = srv.Do(t, "POST", "/admin/v1/models/replace", body, core.HeaderReason, "move")
	wantError(t, resp, raw, http.StatusBadRequest, "invalid", want)
}

// A refusal only the store's check finds, on an object the replace does not list, still reaches the preview as a
// sentence instead of failing it.
func TestReplaceModelPreviewCarriesTheStoreRefusal(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	put(t, srv, "model", "large-1", `{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},`+
		`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"large-1"}]}]}`)
	put(t, srv, "override", "t1", `{"tenant":"t1","operation":"support.reply","settings":{"vendors":["fake-b"]}}`)
	want := "override t1: vendors names fake-b, which is not in the route of model large-1"
	body := `{"from":["small-1"],"to":"large-1","refs":["operation/support.reply#/settings/model"]}`

	resp, raw := srv.Do(t, "POST", "/admin/v1/models/replace?dry_run=true", body, core.HeaderReason, "move")
	var ans replaceAnswer
	if resp.StatusCode != http.StatusOK || json.Unmarshal(raw, &ans) != nil {
		t.Fatalf("dry run: %d %s, want 200", resp.StatusCode, raw)
	}
	if ans.Refusal != want || len(ans.Changes) != 0 || ans.ChangeSet != nil {
		t.Fatalf("dry run refusal %q, %d changes; want %q", ans.Refusal, len(ans.Changes), want)
	}
	resp, raw = srv.Do(t, "POST", "/admin/v1/models/replace", body, core.HeaderReason, "move")
	wantError(t, resp, raw, http.StatusBadRequest, "invalid", want)
}

// An operation that takes its vendor order from a group with no model, while the project default moves, is not
// blamed: the preview carries the store's refusal, which names the group, and ticking the operation would not mend
// it.
func TestReplaceModelPreviewNamesTheGroupWhoseOrderBreaks(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	put(t, srv, "model", "large-1", `{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},`+
		`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"large-1"}]}]}`)
	put(t, srv, "settings", "project", `{"defaults":{"model":"small-1"}}`)
	put(t, srv, "group", "agents", `{"settings":{"vendors":["fake-a","fake-b"]}}`)
	put(t, srv, "operation", "agents.plan", `{"group":"agents","type":"chat"}`)
	follower := "operation/agents.plan#/settings/model"
	want := "group agents: vendors names fake-b, which is not in the route of model large-1"
	body := `{"from":["small-1"],"to":"large-1","refs":["settings/project#/defaults/model"]}`

	resp, raw := srv.Do(t, "POST", "/admin/v1/models/replace?dry_run=true", body, core.HeaderReason, "move")
	var ans replaceAnswer
	if resp.StatusCode != http.StatusOK || json.Unmarshal(raw, &ans) != nil || ans.Refusal != want {
		t.Fatalf("dry run: %d %s, want refusal %q", resp.StatusCode, raw, want)
	}
	if i := slices.IndexFunc(ans.Refs, func(r modelops.ReplaceRef) bool { return r.ID == follower }); i < 0 || ans.Refs[i].Problem != "" {
		t.Fatalf("follower %+v", ans.Refs)
	}
	resp, raw = srv.Do(t, "POST", "/admin/v1/models/replace", body, core.HeaderReason, "move")
	wantError(t, resp, raw, http.StatusBadRequest, "invalid", want)
}

// Below admin, an apply runs the store's dry run first too: a refusal there still answers 400 and writes nothing,
// as before; only a dry run carries it in refusal. An apply that goes through carries none.
func TestReplaceModelBelowAdminApplyStillRefuses(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	put(t, srv, "model", "large-1", `{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},`+
		`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"large-1"}]}]}`)
	put(t, srv, "override", "t1", `{"tenant":"t1","operation":"support.reply","settings":{"vendors":["fake-b"]}}`)
	ctx := context.Background()
	before, err := srv.Store.GetObject(ctx, srv.Project, core.KindOperation, "support.reply")
	if err != nil {
		t.Fatal(err)
	}
	key := "Bearer " + tenancyKey(t, srv, "ops-1", core.RoleChange)
	want := "override t1: vendors names fake-b, which is not in the route of model large-1"
	body := `{"from":["small-1"],"to":"large-1","refs":["operation/support.reply#/settings/model"]}`
	replace := func(query string) (*http.Response, []byte) {
		return srv.Do(t, "POST", "/admin/v1/models/replace"+query, body,
			core.HeaderReason, "move", core.HeaderOnBehalf, "ops-1", "Authorization", key)
	}

	resp, raw := replace("?dry_run=true")
	var ans replaceAnswer
	if resp.StatusCode != http.StatusOK || json.Unmarshal(raw, &ans) != nil || ans.Refusal != want {
		t.Fatalf("dry run below admin: %d %s, want refusal %q", resp.StatusCode, raw, want)
	}
	resp, raw = replace("")
	wantError(t, resp, raw, http.StatusBadRequest, "invalid", want)
	if after, err := srv.Store.GetObject(ctx, srv.Project, core.KindOperation, "support.reply"); err != nil || after.Version != before.Version {
		t.Fatalf("a refused replace wrote operation support.reply: %+v %v", after, err)
	}

	if resp, raw := srv.Do(t, "DELETE", "/admin/v1/objects/override/t1", "", core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("delete override t1: %d %s", resp.StatusCode, raw)
	}
	resp, raw = replace("")
	ans = replaceAnswer{}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(raw, &ans) != nil || ans.Refusal != "" || len(ans.Changes) != 1 ||
		strings.Contains(string(raw), `"refusal"`) {
		t.Fatalf("apply below admin: %d %s", resp.StatusCode, raw)
	}
}

// TestReplaceModelAppliesThePreview: an apply that sends the preview's digest writes what the preview showed; one
// sent after another edit added a place answers 409 conflict and writes nothing; previewed again, it applies.
func TestReplaceModelAppliesThePreview(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	put(t, srv, "model", "large-1", `{"types":["chat"],"price":{"input":3,"output":15},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"large-1"}]}]}`)
	replace := func(query, body string) (*http.Response, []byte) {
		return srv.Do(t, "POST", "/admin/v1/models/replace"+query, body, core.HeaderReason, "move to large-1")
	}
	preview := func() string {
		t.Helper()
		resp, body := replace("?dry_run=true", `{"from":["small-1"],"to":"large-1"}`)
		var ans replaceAnswer
		if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &ans) != nil || ans.Digest == "" {
			t.Fatalf("preview: %d %s, want a digest", resp.StatusCode, body)
		}
		return ans.Digest
	}
	seen := preview()
	put(t, srv, "budget", "late-cap", `{"match":{"model":["small-1"]},"limit":3}`)
	resp, body := replace("", `{"from":["small-1"],"to":"large-1","expect":"`+seen+`"}`)
	wantError(t, resp, body, http.StatusConflict, "conflict", "the places changed after the preview: preview again, then apply")
	if b, err := srv.Store.GetObject(context.Background(), srv.Project, core.KindBudget, "late-cap"); err != nil || b.Version != 1 {
		t.Fatalf("late-cap after the refused apply: %+v %v, want it unwritten", b, err)
	}
	if resp, body := replace("", `{"from":["small-1"],"to":"large-1","expect":"`+preview()+`"}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("apply after a new preview: %d %s", resp.StatusCode, body)
	}
}

// TestReplaceModelContextFromCatalog: a model that sets no context window compares at its catalog identity's.
func TestReplaceModelContextFromCatalog(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	if _, err := srv.Store.Pool().Exec(context.Background(), `INSERT INTO catalog_models (id, lab, name, status, context_window, source, first_seen_run, last_seen_run, updated_run)
		VALUES ('acme/large-1', 'acme', 'large-1', 'ga', 200000, 'test', 0, 0, 0)
		ON CONFLICT (id) DO UPDATE SET context_window = 200000`); err != nil {
		t.Fatal(err)
	}
	put(t, srv, "model", "large-1", `{"catalog":"acme/large-1","types":["chat"],"price":{"input":3,"output":15},`+
		`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"large-1"}]}]}`)
	resp, body := srv.Do(t, "POST", "/admin/v1/models/replace?dry_run=true", `{"from":["small-1"],"to":"large-1"}`, core.HeaderReason, "test")
	var ans replaceAnswer
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &ans) != nil || ans.Compare.To.ContextWindow != 200000 {
		t.Fatalf("replace: %d %s, want large-1 at its catalog's 200000", resp.StatusCode, body)
	}
}
