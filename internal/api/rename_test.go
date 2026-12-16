// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// renameSlice is the usual slice plus operation support.classify on small-1, override acme-reply of support.reply
// for tenant t-acme on small-1, and budget support-month on support.reply.
func renameSlice(t *testing.T) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	srv.MustCLI(t, "op", "add", "support.classify", "--group", "support", "--model", "small-1")
	for path, spec := range map[string]string{
		"override/acme-reply":  `{"tenant":"t-acme","operation":"support.reply","settings":{"model":"small-1"}}`,
		"budget/support-month": `{"match":{"operation":["support.reply"]},"limit":100}`,
	} {
		if resp, got := srv.Do(t, "PUT", "/admin/v1/objects/"+path, `{"spec":`+spec+`}`, core.HeaderReason, "rename test"); resp.StatusCode != http.StatusOK {
			t.Fatalf("put %s: %d %s", path, resp.StatusCode, got)
		}
	}
	return srv
}

type renameAnswer struct {
	ChangeSet *core.ChangeSet    `json:"change_set"`
	Changes   []core.Change      `json:"changes"`
	Warnings  []core.CheckResult `json:"warnings"`
}

// rename posts {"to": to} to the rename route of kind/name, with a reason, and decodes a 200 answer.
func rename(t *testing.T, srv *servertest.Server, kind, name, to, query string) (int, renameAnswer, string) {
	t.Helper()
	path := "/admin/v1/objects/" + kind + "/" + url.PathEscape(name) + "/rename"
	if query != "" {
		path += "?" + query
	}
	resp, got := srv.Do(t, "POST", path, `{"to":`+strconv.Quote(to)+`}`, core.HeaderReason, "clearer name")
	var ans renameAnswer
	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(got, &ans); err != nil {
			t.Fatalf("answer %s: %v", got, err)
		}
	}
	return resp.StatusCode, ans, string(got)
}

// specOf is the live spec of kind/name, decoded into v.
func specOf(t *testing.T, srv *servertest.Server, kind core.Kind, name string, v any) {
	t.Helper()
	obj, err := srv.Store.GetObject(context.Background(), "demo", kind, name)
	if err != nil {
		t.Fatalf("%s %s: %v", kind, name, err)
	}
	if err := json.Unmarshal(obj.Spec, v); err != nil {
		t.Fatal(err)
	}
}

func TestRenameOperationEverywhere(t *testing.T) {
	srv := renameSlice(t)
	before, err := srv.Store.GetObject(context.Background(), "demo", core.KindOperation, "support.reply")
	if err != nil {
		t.Fatal(err)
	}
	code, ans, raw := rename(t, srv, "operation", "support.reply", "support.answer", "")
	if code != http.StatusOK || ans.ChangeSet == nil || ans.ChangeSet.Title != "Rename operation support.reply to support.answer" ||
		ans.ChangeSet.Note != "clearer name" {
		t.Fatalf("rename: %d %s", code, raw)
	}
	if len(ans.Changes) != 3 || ans.Changes[0].Kind != core.KindOperation || ans.Changes[0].Name != "support.answer" ||
		ans.Changes[0].RenamedFrom != "support.reply" || ans.Changes[0].Version != before.Version+1 {
		t.Fatalf("the rename's own change comes first: %s", raw)
	}
	byName := map[string]core.Change{}
	for _, c := range ans.Changes {
		byName[string(c.Kind)+" "+c.Name] = c
		if c.ChangeSet == nil || *c.ChangeSet != ans.ChangeSet.ID {
			t.Fatalf("a change outside the set: %+v", c)
		}
	}
	for _, k := range []string{"budget support-month", "override acme-reply"} {
		if c, ok := byName[k]; !ok || c.RenamedFrom != "" {
			t.Fatalf("%s was not rewritten: %s", k, raw)
		}
	}
	_, got := srv.Do(t, "GET", "/admin/v1/objects/budget/support-month", "")
	if !strings.Contains(string(got), `"operation":["support.answer"]`) || !strings.Contains(string(got), `"former_names":{"operation":{"support.reply":"support.answer"}}`) {
		t.Fatalf("budget after the rename: %s", got)
	}
	var ov core.OverrideSpec
	if specOf(t, srv, core.KindOverride, "acme-reply", &ov); ov.Operation != "support.answer" {
		t.Fatalf("override after the rename: %+v", ov)
	}
	// The operation's history moved: every change before the rename and the rename, under the new name; none left
	// under the old.
	_, got = srv.Do(t, "GET", "/admin/v1/changes?kind=operation&name=support.answer", "")
	if strings.Count(string(got), `"kind":"operation"`) != int(before.Version)+1 {
		t.Fatalf("the operation's history did not move: %s", got)
	}
	if _, got = srv.Do(t, "GET", "/admin/v1/changes?kind=operation&name=support.reply", ""); strings.Contains(string(got), `"kind":"operation"`) {
		t.Fatalf("history left under the old name: %s", got)
	}
	// The renamed object lists its former name.
	if _, got = srv.Do(t, "GET", "/admin/v1/objects/operation/support.answer", ""); !strings.Contains(string(got), `"former_names":["support.reply"]`) {
		t.Fatalf("the renamed operation: %s", got)
	}
}

func TestRenameOldNameStillAnswers(t *testing.T) {
	srv := renameSlice(t)
	if code, _, raw := rename(t, srv, "operation", "support.reply", "support.answer", ""); code != http.StatusOK {
		t.Fatalf("rename: %d %s", code, raw)
	}
	resp, body := srv.Do(t, "POST", "/v1/calls", `{"operation":"support.reply",`+formerNamesTurn+`}`)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderRenamed) != "operation support.reply is now support.answer" {
		t.Fatalf("call to the old name: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/operation/support.reply", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("the old name was registered again: %d", resp.StatusCode)
	}
	if n := callsOf(t, srv, "support.answer"); n != 1 {
		t.Fatalf("support.answer has %d calls, want 1", n)
	}
	// The old name cannot be given to a new operation while the renamed one is live.
	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/operation/support.reply", `{"spec":{"group":"support","type":"chat"}}`, core.HeaderReason, "new")
	if resp.StatusCode != http.StatusConflict ||
		!strings.Contains(string(body), "operation support.reply is a former name of operation support.answer, and calls to it run there; pick another name") {
		t.Fatalf("create under the old name: %d %s", resp.StatusCode, body)
	}
}

func TestRenameModelKeepsBudgetCounting(t *testing.T) {
	srv := renameSlice(t)
	putBudget(t, srv, "small-spend", `{"match":{"model":["small-1"]},"limit":100}`)
	putBudget(t, srv, "by-model", `{"split_by":["model"],"limit":100}`)
	resp, body := srv.Do(t, "POST", "/v1/calls", `{"operation":"support.reply",`+formerNamesTurn+`}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("call: %d %s", resp.StatusCode, body)
	}
	rows := callRows(t, srv, resp)
	if len(rows) != 1 || !(rows[0].CostUSD > 0) {
		t.Fatalf("call rows %+v, want one that cost something", rows)
	}
	spent := rows[0].CostUSD
	explainCounted(t, srv, "small-spend", spent)

	code, ans, raw := rename(t, srv, "model", "small-1", "small-2", "")
	if code != http.StatusOK || ans.ChangeSet == nil {
		t.Fatalf("rename: %d %s", code, raw)
	}
	for _, c := range ans.Changes {
		if c.Kind == core.KindBudget && c.Name == "support-month" {
			t.Fatalf("a budget that does not count models changed: %s", raw)
		}
	}
	// The budget names the new model, remembers the old one, and counts the call made before the rename.
	var b core.BudgetSpec
	if specOf(t, srv, core.KindBudget, "small-spend", &b); len(b.Match.Model) != 1 || b.Match.Model[0] != "small-2" ||
		b.FormerNames["model"]["small-1"] != "small-2" {
		t.Fatalf("budget small-spend after the rename: %+v", b)
	}
	explainCounted(t, srv, "small-spend", spent)
	// A budget split by model counts every model, so it remembers the rename too.
	if specOf(t, srv, core.KindBudget, "by-model", &b); b.FormerNames["model"]["small-1"] != "small-2" {
		t.Fatalf("budget by-model after the rename: %+v", b)
	}
	// Every setting that named the model names the new one.
	var op core.OperationSpec
	if specOf(t, srv, core.KindOperation, "support.reply", &op); op.Settings.Model != "small-2" {
		t.Fatalf("support.reply runs on %q", op.Settings.Model)
	}
	var ov core.OverrideSpec
	if specOf(t, srv, core.KindOverride, "acme-reply", &ov); ov.Settings.Model != "small-2" {
		t.Fatalf("override acme-reply runs on %q", ov.Settings.Model)
	}
	// A call that names the old model runs on the new one.
	resp, body = srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.classify")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderModel) != "small-2" {
		t.Fatalf("call naming the old model: %d %s %s", resp.StatusCode, resp.Header.Get(core.HeaderModel), body)
	}
	wantRenamed(t, "call naming the old model", resp, "model small-1 is now small-2")
}

func TestRenamePromptKeepsVersions(t *testing.T) {
	srv := renameSlice(t)
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Fgreeting", `{"spec":{"type":"text","text":"Hello."}}`)
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Fgreeting", `{"spec":{"type":"text","text":"Hello again."}}`)
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt_labels/support%2Fgreeting", `{"spec":{"labels":{"production":2}}}`)
	promptWrite(t, srv, "PATCH", "/admin/v1/objects/operation/support.reply",
		`{"patch":{"settings":{"prompt":{"name":"support/greeting","version":1}}}}`)

	code, ans, raw := rename(t, srv, "prompt", "support/greeting", "support/welcome", "")
	if code != http.StatusOK || ans.ChangeSet == nil || len(ans.Changes) != 3 {
		t.Fatalf("rename: %d %s", code, raw)
	}
	for i, want := range []core.Kind{core.KindPrompt, core.KindPromptLabels} {
		if c := ans.Changes[i]; c.Kind != want || c.Name != "support/welcome" || c.RenamedFrom != "support/greeting" {
			t.Fatalf("change %d: %+v", i, c)
		}
	}
	if ans.Changes[0].Version != 3 {
		t.Fatalf("the prompt's versions do not continue: %+v", ans.Changes[0])
	}
	// The pin on version 1 keeps working under the new name.
	resp, body := srv.Do(t, "GET", "/v1/prompts/support%2Fwelcome?version=1", "")
	if p := fetched(t, body); resp.StatusCode != http.StatusOK || p.Text != "Hello." || p.Version != 1 {
		t.Fatalf("version 1 under the new name: %d %s", resp.StatusCode, body)
	}
	var op core.OperationSpec
	if specOf(t, srv, core.KindOperation, "support.reply", &op); op.Settings.Prompt == nil ||
		*op.Settings.Prompt != (core.PromptRef{Name: "support/welcome", Version: 1}) {
		t.Fatalf("the binding after the rename: %+v", op.Settings.Prompt)
	}
	// The old name answers the current prompt, at its production label, and says so.
	resp, body = srv.Do(t, "GET", "/v1/prompts/support%2Fgreeting", "")
	if p := fetched(t, body); resp.StatusCode != http.StatusOK || p.Name != "support/welcome" || p.Text != "Hello again." {
		t.Fatalf("the old name: %d %s", resp.StatusCode, body)
	}
	wantRenamed(t, "the old name", resp, "prompt support/greeting is now support/welcome")
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/prompt_labels/support%2Fgreeting", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("the old name's labels are still there: %d", resp.StatusCode)
	}

	// The undo renames the prompt and its labels back, with every version, and puts the binding back.
	if code, back, raw := undo(t, srv, ans.ChangeSet.ID, ""); code != http.StatusOK || len(back.Changes) != 3 {
		t.Fatalf("undo: %d %s", code, raw)
	}
	resp, body = srv.Do(t, "GET", "/v1/prompts/support%2Fgreeting?version=1", "")
	if p := fetched(t, body); resp.StatusCode != http.StatusOK || p.Name != "support/greeting" || p.Text != "Hello." {
		t.Fatalf("version 1 after the undo: %d %s", resp.StatusCode, body)
	}
	wantRenamed(t, "the name after the undo", resp)
	resp, body = srv.Do(t, "GET", "/v1/prompts/support%2Fgreeting?label=production", "")
	if p := fetched(t, body); resp.StatusCode != http.StatusOK || p.Version != 2 {
		t.Fatalf("label production after the undo: %d %s", resp.StatusCode, body)
	}
	if specOf(t, srv, core.KindOperation, "support.reply", &op); op.Settings.Prompt == nil ||
		*op.Settings.Prompt != (core.PromptRef{Name: "support/greeting", Version: 1}) {
		t.Fatalf("the binding after the undo: %+v", op.Settings.Prompt)
	}
}

func TestRenameUndo(t *testing.T) {
	srv := renameSlice(t)
	before, err := srv.Store.GetObject(context.Background(), "demo", core.KindOperation, "support.reply")
	if err != nil {
		t.Fatal(err)
	}
	code, ans, raw := rename(t, srv, "operation", "support.reply", "support.answer", "")
	if code != http.StatusOK || ans.ChangeSet == nil {
		t.Fatalf("rename: %d %s", code, raw)
	}
	renameChange := ans.Changes[0]
	// The rename's own change belongs to its set: alone, it would leave the budget and the override behind.
	resp, body := srv.Do(t, "POST", fmt.Sprintf("/admin/v1/changes/%d/revert", renameChange.ID), "", core.HeaderReason, "undo")
	if want := fmt.Sprintf("change %d renamed operation support.reply; undo its change set %d to rename it back", renameChange.ID, ans.ChangeSet.ID); resp.StatusCode != http.StatusBadRequest ||
		!strings.Contains(string(body), want) {
		t.Fatalf("revert of the rename change: %d %s", resp.StatusCode, body)
	}
	if resp, body := srv.Do(t, "POST", "/admin/v1/objects/operation/support.answer/revert", "", core.HeaderReason, "undo"); resp.StatusCode != http.StatusBadRequest ||
		!strings.Contains(string(body), "undo its change set") {
		t.Fatalf("revert of the renamed object: %d %s", resp.StatusCode, body)
	}

	code, undone, raw := undo(t, srv, ans.ChangeSet.ID, "")
	if code != http.StatusOK || undone.ChangeSet == nil || len(undone.Changes) != 3 || undone.Changes[0].RenamedFrom != "support.answer" ||
		undone.Changes[0].Name != "support.reply" {
		t.Fatalf("undo: %d %s", code, raw)
	}
	after, err := srv.Store.GetObject(context.Background(), "demo", core.KindOperation, "support.reply")
	if err != nil || !jsonEqual(t, after.Spec, before.Spec) || after.Version != before.Version+2 {
		t.Fatalf("support.reply after the undo: %+v %v", after, err)
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/operation/support.answer", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("support.answer after the undo: %d", resp.StatusCode)
	}
	var b core.BudgetSpec
	if specOf(t, srv, core.KindBudget, "support-month", &b); len(b.Match.Operation) != 1 || b.Match.Operation[0] != "support.reply" ||
		b.FormerNames["operation"]["support.answer"] != "support.reply" || b.FormerNames["operation"]["support.reply"] != "" {
		t.Fatalf("budget after the undo: %+v", b)
	}
	var ov core.OverrideSpec
	if specOf(t, srv, core.KindOverride, "acme-reply", &ov); ov.Operation != "support.reply" {
		t.Fatalf("override after the undo: %+v", ov)
	}
	// The history is back under the old name, versions continuing.
	if hist, err := srv.Store.ListChanges(context.Background(), "demo", core.KindOperation, "support.reply", 0, 50); err != nil ||
		len(hist) != int(before.Version)+2 || hist[0].Version != before.Version+2 {
		t.Fatalf("history after the undo: %d %v", len(hist), err)
	}

	// A rename that changed nothing else has no set: reverting its change renames it back.
	code, ans, raw = rename(t, srv, "operation", "support.classify", "support.triage", "")
	if code != http.StatusOK || ans.ChangeSet != nil || len(ans.Changes) != 1 {
		t.Fatalf("lone rename: %d %s", code, raw)
	}
	resp, body = srv.Do(t, "POST", fmt.Sprintf("/admin/v1/changes/%d/revert", ans.Changes[0].ID), "", core.HeaderReason, "undo")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"renamed_from":"support.triage"`) {
		t.Fatalf("revert of a lone rename: %d %s", resp.StatusCode, body)
	}
	if _, err := srv.Store.GetObject(context.Background(), "demo", core.KindOperation, "support.classify"); err != nil {
		t.Fatalf("support.classify after the revert: %v", err)
	}
}

func TestRenameRefusalsAPI(t *testing.T) {
	srv := renameSlice(t)
	for _, tc := range []struct {
		kind, name, to string
		code           int
		want           string
	}{
		{"vendor", "fake-a", "fake-z", http.StatusBadRequest, "a vendor cannot be renamed yet"},
		{"override", "acme-reply", "acme-help", http.StatusBadRequest, "an override cannot be renamed yet"},
		{"operation", "support.reply", "Bad Name", http.StatusBadRequest, `operation name \"Bad Name\" must be 1-128 characters`},
		{"operation", "support.reply", "support.reply", http.StatusBadRequest, "operation support.reply is already named support.reply"},
		{"operation", "support.ghost", "support.answer", http.StatusNotFound, "operation support.ghost does not exist"},
		{"operation", "support.reply", "support.classify", http.StatusConflict, "operation support.classify already exists"},
	} {
		code, _, raw := rename(t, srv, tc.kind, tc.name, tc.to, "")
		if code != tc.code || !strings.Contains(raw, tc.want) {
			t.Errorf("%s %s -> %s: %d %s, want %d %q", tc.kind, tc.name, tc.to, code, raw, tc.code, tc.want)
		}
	}
	// A deleted name keeps its history: it cannot be taken.
	srv.MustCLI(t, "op", "add", "support.old", "--group", "support", "--model", "small-1")
	if resp, got := srv.Do(t, "DELETE", "/admin/v1/objects/operation/support.old", "", core.HeaderReason, "gone"); resp.StatusCode != http.StatusOK {
		t.Fatalf("delete: %d %s", resp.StatusCode, got)
	}
	if code, _, raw := rename(t, srv, "operation", "support.reply", "support.old", ""); code != http.StatusConflict ||
		!strings.Contains(raw, "operation support.old was deleted, and its history keeps the name; pick another name") {
		t.Fatalf("rename onto a deleted name: %d %s", code, raw)
	}
	// A former name of another live operation cannot be taken.
	if code, _, raw := rename(t, srv, "operation", "support.classify", "support.sort", ""); code != http.StatusOK {
		t.Fatalf("rename: %d %s", code, raw)
	}
	if code, _, raw := rename(t, srv, "operation", "support.reply", "support.classify", ""); code != http.StatusConflict ||
		!strings.Contains(raw, "operation support.classify is a former name of operation support.sort, and calls to it run there; pick another name") {
		t.Fatalf("rename onto a former name of another operation: %d %s", code, raw)
	}
	// A rename back to the object's own former name is allowed.
	if code, _, raw := rename(t, srv, "operation", "support.sort", "support.classify", ""); code != http.StatusOK {
		t.Fatalf("rename back: %d %s", code, raw)
	}
	// A dry run answers the changes with ids 0 and writes nothing.
	code, ans, raw := rename(t, srv, "operation", "support.reply", "support.answer", "dry_run=true")
	if code != http.StatusOK || ans.ChangeSet == nil || ans.ChangeSet.ID != 0 || len(ans.Changes) != 3 || ans.Changes[0].ID != 0 {
		t.Fatalf("dry run: %d %s", code, raw)
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/operation/support.answer", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("the dry run wrote support.answer: %d", resp.StatusCode)
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/operation/support.reply", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("the dry run moved support.reply: %d", resp.StatusCode)
	}
}

// Below admin, each write of a rename meets the rule a single write meets: a change key renames an operation, but
// not one a budget names, nor a model the project defaults name, since those rewrite a budget or the settings
// object, which need admin.
func TestRenameAdminRule(t *testing.T) {
	srv := renameSlice(t)
	if resp, got := srv.Do(t, "PUT", "/admin/v1/objects/settings/project",
		`{"spec":{"defaults":{"model":"small-1"},"admin_only":["support.locked"]}}`,
		core.HeaderReason, "defaults"); resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d %s", resp.StatusCode, got)
	}
	keys := rolesKeys(t, srv)
	post := func(key, kind, name, to string) (*http.Response, []byte) {
		return srv.Do(t, "POST", "/admin/v1/objects/"+kind+"/"+name+"/rename", `{"to":"`+to+`"}`,
			rolesAs(key, core.HeaderReason, "clearer name")...)
	}
	if resp, got := post(keys[core.RoleRead], "operation", "support.reply", "support.answer"); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a read key renamed: %d %s", resp.StatusCode, got)
	}
	// A change key names who the rename is for, as every change-role write does.
	if resp, got := srv.Do(t, "POST", "/admin/v1/objects/operation/support.classify/rename", `{"to":"support.sort"}`,
		"Authorization", "Bearer "+keys[core.RoleChange]); resp.StatusCode != http.StatusBadRequest ||
		!strings.Contains(string(got), core.HeaderOnBehalf+" is required for a change key") {
		t.Fatalf("a change key with no on-behalf-of: %d %s", resp.StatusCode, got)
	}
	resp, got := post(keys[core.RoleChange], "model", "small-1", "small-2")
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(got), "this change to settings project needs the admin role") {
		t.Fatalf("a change key renamed a model the defaults name: %d %s", resp.StatusCode, got)
	}
	if _, err := srv.Store.GetObject(context.Background(), "demo", core.KindModel, "small-1"); err != nil {
		t.Fatalf("the refused rename wrote: %v", err)
	}
	resp, got = post(keys[core.RoleChange], "operation", "support.reply", "support.answer")
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(got), "this change to budget support-month needs the admin role") {
		t.Fatalf("a change key renamed an operation a budget names: %d %s", resp.StatusCode, got)
	}
	resp, got = post(keys[core.RoleChange], "operation", "support.classify", "support.locked")
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(got), "operation support.locked is admin-only") {
		t.Fatalf("a change key renamed an operation into a locked name: %d %s", resp.StatusCode, got)
	}
	resp, got = post(keys[core.RoleChange], "operation", "support.classify", "support.sort")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(got), `"on_behalf_of":"OPS-1"`) {
		t.Fatalf("a change key renames an operation: %d %s", resp.StatusCode, got)
	}
}

// TestRenameRunningExperiment: a running experiment follows its operation to the new name and keeps running, since
// it still tests the same operation; the undo moves it back. A model it uses renames too.
func TestRenameRunningExperiment(t *testing.T) {
	srv, _ := startedExperiment(t)
	status, ans, got := rename(t, srv, "operation", "support.reply", "support.answer", "")
	if status != http.StatusOK || ans.ChangeSet == nil {
		t.Fatalf("rename the operation of a running experiment: %d %s", status, got)
	}
	if d := experimentDetail(t, srv, "exp1"); d.Spec.Operation != "support.answer" || d.Spec.State != core.ExperimentRunning {
		t.Fatalf("the experiment after the rename: %+v", d.Spec)
	}
	if code, _, raw := undo(t, srv, ans.ChangeSet.ID, ""); code != http.StatusOK {
		t.Fatalf("undo: %d %s", code, raw)
	}
	if d := experimentDetail(t, srv, "exp1"); d.Spec.Operation != "support.reply" || d.Spec.State != core.ExperimentRunning {
		t.Fatalf("the experiment after the undo: %+v", d.Spec)
	}
	status, _, got = rename(t, srv, "model", "small-1", "small-2", "")
	if status != http.StatusOK {
		t.Fatalf("rename a model of a running experiment: %d %s", status, got)
	}
	var op struct {
		Variants []struct {
			Settings struct {
				Model string `json:"model"`
			} `json:"settings"`
		} `json:"variants"`
	}
	specOf(t, srv, core.KindOperation, "support.reply", &op)
	for _, v := range op.Variants {
		if v.Settings.Model != "small-2" {
			t.Fatalf("a variant kept the old model: %+v", op.Variants)
		}
	}
	if d := experimentDetail(t, srv, "exp1"); d.Spec.State != core.ExperimentRunning {
		t.Fatalf("the experiment stopped: %+v", d)
	}
}

// TestRenameMovesBucketLimits: a budget or rate limit split by operation keeps the renamed operation's own limit,
// under its new name, and the set's undo puts it back under the old one.
func TestRenameMovesBucketLimits(t *testing.T) {
	srv := renameSlice(t)
	for path, spec := range map[string]string{
		"budget/op-split":     `{"split_by":["operation"],"limit":100,"bucket_limits":{"support.reply":5,"support.classify":7}}`,
		"rate_limit/op-rpm":   `{"split_by":["operation"],"rpm":60,"bucket_limits":{"support.reply":0}}`,
		"rate_limit/by-model": `{"split_by":["model"],"rpm":60,"bucket_limits":{"support.reply":3}}`,
	} {
		if resp, got := srv.Do(t, "PUT", "/admin/v1/objects/"+path, `{"spec":`+spec+`}`, core.HeaderReason, "rename test"); resp.StatusCode != http.StatusOK {
			t.Fatalf("put %s: %d %s", path, resp.StatusCode, got)
		}
	}
	code, ans, raw := rename(t, srv, "operation", "support.reply", "support.answer", "")
	if code != http.StatusOK || ans.ChangeSet == nil {
		t.Fatalf("rename: %d %s", code, raw)
	}
	var b core.BudgetSpec
	if specOf(t, srv, core.KindBudget, "op-split", &b); b.BucketLimits["support.answer"] != 5 || b.BucketLimits["support.classify"] != 7 ||
		len(b.BucketLimits) != 2 || b.LimitFor("operation=support.answer") != 5 {
		t.Fatalf("budget after the rename: %+v", b)
	}
	var rl core.RateLimitSpec
	if specOf(t, srv, core.KindRateLimit, "op-rpm", &rl); len(rl.BucketLimits) != 1 {
		t.Fatalf("rate limit after the rename: %+v", rl)
	} else if v, ok := rl.BucketLimits["support.answer"]; !ok || v != 0 {
		t.Fatalf("rate limit after the rename: %+v", rl)
	}
	// A limit split by another dimension keeps a key that only looks like the name.
	var other core.RateLimitSpec
	if specOf(t, srv, core.KindRateLimit, "by-model", &other); other.BucketLimits["support.reply"] != 3 {
		t.Fatalf("a model split moved: %+v", other)
	}
	if code, _, raw := undo(t, srv, ans.ChangeSet.ID, ""); code != http.StatusOK {
		t.Fatalf("undo: %d %s", code, raw)
	}
	b, rl = core.BudgetSpec{}, core.RateLimitSpec{}
	if specOf(t, srv, core.KindBudget, "op-split", &b); b.BucketLimits["support.reply"] != 5 || len(b.BucketLimits) != 2 {
		t.Fatalf("budget after the undo: %+v", b)
	}
	if specOf(t, srv, core.KindRateLimit, "op-rpm", &rl); len(rl.BucketLimits) != 1 {
		t.Fatalf("rate limit after the undo: %+v", rl)
	} else if _, ok := rl.BucketLimits["support.reply"]; !ok {
		t.Fatalf("rate limit after the undo: %+v", rl)
	}
}

// TestRenamePromptKeepsItsLock: a lock on a prompt by its exact name follows it to the new name; a prefix lock stays.
func TestRenamePromptKeepsItsLock(t *testing.T) {
	srv := renameSlice(t)
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Fgreeting", `{"spec":{"type":"text","text":"Hello."}}`)
	promptWrite(t, srv, "PUT", "/admin/v1/objects/settings/project", `{"spec":{"prompts":{"locked":["support/greeting","drafts/"]}}}`)
	code, ans, raw := rename(t, srv, "prompt", "support/greeting", "support/welcome", "")
	if code != http.StatusOK || len(ans.Changes) != 2 {
		t.Fatalf("rename: %d %s", code, raw)
	}
	var s core.SettingsSpec
	if specOf(t, srv, core.KindSettings, "project", &s); s.Prompts == nil ||
		!slices.Equal(s.Prompts.Locked, []string{"support/welcome", "drafts/"}) {
		t.Fatalf("settings after the rename: %+v", s.Prompts)
	}
}

// TestRenameRevertedTwice: a lone rename reverted renames the object back, and its change then reads the object's
// own name; reverting that change again is a plain revert, not a rename to the same name.
func TestRenameRevertedTwice(t *testing.T) {
	srv := renameSlice(t)
	code, ans, raw := rename(t, srv, "operation", "support.classify", "support.sort", "")
	if code != http.StatusOK || ans.ChangeSet != nil || len(ans.Changes) != 1 {
		t.Fatalf("rename: %d %s", code, raw)
	}
	first := ans.Changes[0].ID
	for i := range 2 {
		resp, body := srv.Do(t, "POST", fmt.Sprintf("/admin/v1/changes/%d/revert", first), "", core.HeaderReason, "undo")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("revert %d of the rename: %d %s", i+1, resp.StatusCode, body)
		}
		if _, err := srv.Store.GetObject(context.Background(), "demo", core.KindOperation, "support.classify"); err != nil {
			t.Fatalf("after revert %d: %v", i+1, err)
		}
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/operation/support.sort", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("support.sort after the reverts: %d", resp.StatusCode)
	}
}

// TestRenameKeepsTheCallLog: the call log is history, so a rename rewrites none of its rows: a call made before keeps
// the operation and model it ran with, while reads follow the former names.
func TestRenameKeepsTheCallLog(t *testing.T) {
	srv := renameSlice(t)
	if resp, body := srv.Do(t, "POST", "/v1/calls", `{"operation":"support.reply",`+formerNamesTurn+`}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("call: %d %s", resp.StatusCode, body)
	}
	for _, r := range [][3]string{{"operation", "support.reply", "support.answer"}, {"model", "small-1", "small-2"}} {
		if code, _, raw := rename(t, srv, r[0], r[1], r[2], ""); code != http.StatusOK {
			t.Fatalf("rename %s: %d %s", r[1], code, raw)
		}
	}
	// The calls list filtered by the new name finds the call, which reads the name it was made with.
	resp, body := srv.Do(t, "GET", "/admin/v1/calls?operation=support.answer", "")
	if resp.StatusCode != http.StatusOK || strings.Count(string(body), `"operation":"support.reply"`) != 1 {
		t.Fatalf("calls of support.answer: %d %s", resp.StatusCode, body)
	}
	rows, err := srv.Store.Pool().Query(context.Background(), `SELECT operation, model FROM calls WHERE project = 'demo'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var op, model string
		if err := rows.Scan(&op, &model); err != nil {
			t.Fatal(err)
		}
		if n++; op != "support.reply" || model != "small-1" {
			t.Fatalf("a call row reads operation %q, model %q after the renames", op, model)
		}
	}
	if n == 0 {
		t.Fatal("no call row")
	}
}
