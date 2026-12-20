// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

type changeSetAnswer struct {
	ChangeSet *core.ChangeSet  `json:"change_set"`
	Changes   []core.Change    `json:"changes"`
	Unchanged []string         `json:"unchanged"`
	Warnings  []map[string]any `json:"warnings"`
}

func postChangeSet(t *testing.T, srv *servertest.Server, query, body string, header ...string) (int, changeSetAnswer, string) {
	t.Helper()
	path := "/admin/v1/change-sets"
	if query != "" {
		path += "?" + query
	}
	resp, got := srv.Do(t, "POST", path, body, append([]string{core.HeaderReason, "try the larger model"}, header...)...)
	var ans changeSetAnswer
	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(got, &ans); err != nil {
			t.Fatalf("answer %s: %v", got, err)
		}
	}
	return resp.StatusCode, ans, string(got)
}

// changeSetSlice is the usual slice plus model large-1 and operation support.classify.
func changeSetSlice(t *testing.T) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	srv.MustCLI(t, "model", "add", "large-1", "--tier", "fake-a", "--price-input", "3", "--price-output", "6",
		"--thinking-levels", "low,medium,high")
	srv.MustCLI(t, "op", "add", "support.classify", "--group", "support", "--model", "small-1")
	return srv
}

func TestChangeSetWrite(t *testing.T) {
	srv := changeSetSlice(t)
	body := `{"title":"Move 2 operations to large-1","writes":[
		{"kind":"operation","name":"support.reply","patch":{"settings":{"model":"large-1","thinking":"medium"}}},
		{"kind":"operation","name":"support.classify","patch":{"settings":{"model":"large-1"}}},
		{"kind":"group","name":"billing","spec":{}}]}`

	// A dry run: the set it would write, and nothing written.
	code, dry, raw := postChangeSet(t, srv, "dry_run=true", body)
	if code != http.StatusOK || dry.ChangeSet == nil || dry.ChangeSet.ID != 0 || dry.ChangeSet.Size != 3 || len(dry.Changes) != 3 {
		t.Fatalf("dry run: %d %s", code, raw)
	}
	for _, c := range dry.Changes {
		if c.ID != 0 || c.ChangeSet != nil {
			t.Fatalf("dry run change %+v has an id or a set", c)
		}
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/group/billing", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("a dry run wrote group billing: %d", resp.StatusCode)
	}

	code, ans, raw := postChangeSet(t, srv, "", body)
	if code != http.StatusOK || ans.ChangeSet == nil || ans.ChangeSet.ID == 0 || ans.ChangeSet.Size != 3 ||
		ans.ChangeSet.Title != "Move 2 operations to large-1" || ans.ChangeSet.Note != "try the larger model" || len(ans.Changes) != 3 {
		t.Fatalf("write: %d %s", code, raw)
	}
	if ans.Unchanged == nil || len(ans.Unchanged) != 0 || ans.Warnings == nil {
		t.Fatalf("write: unchanged and warnings must be empty lists: %s", raw)
	}
	for _, c := range ans.Changes {
		if c.ChangeSet == nil || *c.ChangeSet != ans.ChangeSet.ID || c.Reason != "try the larger model" {
			t.Fatalf("change %+v is not in set %d", c, ans.ChangeSet.ID)
		}
	}
	resp, got := srv.Do(t, "GET", fmt.Sprintf("/admin/v1/change-sets/%d", ans.ChangeSet.ID), "")
	var detail struct {
		ChangeSet core.ChangeSet `json:"change_set"`
		Changes   []core.Change  `json:"changes"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(got, &detail) != nil || detail.ChangeSet.ID != ans.ChangeSet.ID || len(detail.Changes) != 3 {
		t.Fatalf("GET set: %d %s", resp.StatusCode, got)
	}
	for i := 1; i < len(detail.Changes); i++ {
		if detail.Changes[i-1].ID >= detail.Changes[i].ID {
			t.Fatalf("GET set: changes are not in id order: %s", got)
		}
	}
	if resp, got := srv.Do(t, "GET", "/admin/v1/change-sets/999999", ""); resp.StatusCode != http.StatusNotFound ||
		!strings.Contains(string(got), "change set 999999 does not exist") {
		t.Fatalf("missing set: %d %s", resp.StatusCode, got)
	}
	if resp, got := srv.Do(t, "GET", "/admin/v1/change-sets/abc", ""); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("set id abc: %d %s", resp.StatusCode, got)
	}

	// The same writes again change nothing: no set, every write unchanged.
	code, again, raw := postChangeSet(t, srv, "", body)
	if code != http.StatusOK || again.ChangeSet != nil || len(again.Changes) != 0 || len(again.Unchanged) != 3 ||
		again.Unchanged[0] != "operation support.reply" {
		t.Fatalf("again: %d %s", code, raw)
	}

	// One change: a plain change, no set. Without a title the store names the set; none is made here.
	code, one, raw := postChangeSet(t, srv, "", `{"writes":[{"kind":"group","name":"billing","spec":{"owners":["ops@example.com"]}},
		{"kind":"group","name":"support","patch":{}}]}`)
	if code != http.StatusOK || one.ChangeSet != nil || len(one.Changes) != 1 || one.Changes[0].ChangeSet != nil ||
		len(one.Unchanged) != 1 || one.Unchanged[0] != "group support" {
		t.Fatalf("one change: %d %s", code, raw)
	}

	// A blank title: the store's default, and a delete in the set.
	code, deflt, raw := postChangeSet(t, srv, "", `{"title":"  ","writes":[{"kind":"group","name":"billing","delete":true},
		{"kind":"group","name":"sales","spec":{}}]}`)
	if code != http.StatusOK || deflt.ChangeSet == nil || deflt.ChangeSet.Title != "Edit 2 groups" {
		t.Fatalf("default title: %d %s", code, raw)
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/group/billing", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("the set did not delete group billing: %d", resp.StatusCode)
	}
}

func TestChangeSetRefusesWhole(t *testing.T) {
	srv := changeSetSlice(t)
	for _, tc := range []struct {
		name, body string
		code       int
		want       string
	}{
		{"no writes", `{"writes":[]}`, 400, "writes must name at least one object"},
		{"not json", `{"writes":`, 400, "the body is not the JSON this route takes"},
		{"null spec", `{"writes":[{"kind":"group","name":"a","spec":null}]}`, 400, "write 1: spec must be a JSON object"},
		{"unknown field", `{"writes":[{"kind":"group","name":"a","spec":{},"specs":{}}]}`, 400, "specs"},
		{"two forms", `{"writes":[{"kind":"group","name":"a","spec":{},"delete":true}]}`, 400, "write 1: give one of spec, patch or delete"},
		{"no form", `{"writes":[{"kind":"group","name":"a"}]}`, 400, "write 1: give one of spec, patch or delete"},
		{"bad kind", `{"writes":[{"kind":"widget","name":"a","spec":{}}]}`, 400, `write 1: unknown kind "widget"`},
		{"bad name", `{"writes":[{"kind":"group","name":"A b","spec":{}}]}`, 400, `write 1: group name "A b" must be 1-128 characters`},
		{"settings name", `{"writes":[{"kind":"settings","name":"other","spec":{}}]}`, 400, `write 1: the settings object is named project, not "other"`},
		{"twice", `{"writes":[{"kind":"group","name":"a","spec":{}},{"kind":"group","name":"a","spec":{}}]}`, 400, "group a is written twice"},
		{"patch not object", `{"writes":[{"kind":"group","name":"support","patch":[1]}]}`, 400, "write 1: patch must be a JSON object"},
		{"bad title", `{"title":"a\u0007b","writes":[{"kind":"group","name":"a","spec":{}}]}`, 400, "title must be at most 200 bytes"},
		{"long title", `{"title":"` + strings.Repeat("t", 201) + `","writes":[{"kind":"group","name":"a","spec":{}}]}`, 400, "title must be at most 200 bytes"},
		{"bad spec", `{"writes":[{"kind":"group","name":"a","spec":{}},{"kind":"group","name":"b","spec":{"nope":1}}]}`, 400, "group b"},
		{"dangling", `{"writes":[{"kind":"group","name":"a","spec":{}},{"kind":"operation","name":"support.reply","patch":{"group":"nowhere"}}]}`, 400, "nowhere"},
		{"missing", `{"writes":[{"kind":"group","name":"a","spec":{}},{"kind":"group","name":"ghost","patch":{}}]}`, 404, "group ghost does not exist"},
		{"delete missing", `{"writes":[{"kind":"group","name":"a","spec":{}},{"kind":"group","name":"ghost","delete":true}]}`, 404, "group ghost does not exist"},
		{"stale", `{"writes":[{"kind":"group","name":"a","spec":{}},{"kind":"group","name":"support","spec":{},"expected_version":9}]}`, 409, "expected version 9"},
		{"still used", `{"writes":[{"kind":"group","name":"a","spec":{}},{"kind":"model","name":"small-1","delete":true}]}`, 409, "model small-1 is still used by"},
	} {
		code, _, raw := postChangeSet(t, srv, "", tc.body)
		var e struct {
			Error struct{ Message string } `json:"error"`
		}
		_ = json.Unmarshal([]byte(raw), &e)
		if code != tc.code || !strings.Contains(e.Error.Message, tc.want) {
			t.Errorf("%s: %d %s, want %d with %q", tc.name, code, raw, tc.code, tc.want)
		}
	}
	// Nothing of a refused set was written: group a does not exist.
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/group/a", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("a refused set wrote group a: %d", resp.StatusCode)
	}
	many := make([]string, core.MaxChangeSetWrites+1)
	for i := range many {
		many[i] = fmt.Sprintf(`{"kind":"group","name":"g%d","spec":{}}`, i)
	}
	if code, _, raw := postChangeSet(t, srv, "", `{"writes":[`+strings.Join(many, ",")+`]}`); code != 400 ||
		!strings.Contains(raw, "a change set holds at most 1000 writes, not 1001") {
		t.Fatalf("1001 writes: %d %s", code, raw)
	}
	// The usual audited headers: a note that is given is checked, and a set with one over 1,000 bytes writes nothing.
	resp, got := srv.Do(t, "POST", "/admin/v1/change-sets", `{"writes":[{"kind":"group","name":"a","spec":{}}]}`,
		core.HeaderReason, longNote)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(got), tooLongNote) {
		t.Fatalf("a note over 1,000 bytes: %d %s", resp.StatusCode, got)
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/group/a", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("a set refused for its note wrote group a: %d", resp.StatusCode)
	}
}

func TestChangeSetChangeKey(t *testing.T) {
	srv := changeSetSlice(t)
	key := tbNewKey(t, srv, `{"name":"agent","role":"change"}`)
	as := []string{"Authorization", "Bearer " + key, core.HeaderOnBehalf, "ops@example.com"}
	// A vendor write needs admin: the whole set is refused, the operation write too.
	code, _, raw := postChangeSet(t, srv, "", `{"writes":[
		{"kind":"operation","name":"support.reply","patch":{"settings":{"model":"large-1"}}},
		{"kind":"vendor","name":"fake-b","patch":{"base_url":"http://127.0.0.1:9/v2"}}]}`, as...)
	if code != http.StatusForbidden || !strings.Contains(raw, "this change to vendor fake-b needs the admin role") {
		t.Fatalf("change key, vendor write: %d %s", code, raw)
	}
	_, got := srv.Do(t, "GET", "/admin/v1/objects/operation/support.reply", "")
	if strings.Contains(string(got), "large-1") {
		t.Fatal("a refused set changed support.reply")
	}
	// A dry run is held to the same rule.
	if code, _, raw := postChangeSet(t, srv, "dry_run=true", `{"writes":[
		{"kind":"group","name":"billing","spec":{}},
		{"kind":"vendor","name":"fake-b","delete":true}]}`, as...); code != http.StatusForbidden {
		t.Fatalf("change key, dry run of a vendor delete: %d %s", code, raw)
	}
	// A change key must name who the write is for.
	if code, _, raw := postChangeSet(t, srv, "", `{"writes":[{"kind":"group","name":"billing","spec":{}}]}`,
		"Authorization", "Bearer "+key); code != http.StatusBadRequest || !strings.Contains(raw, core.HeaderOnBehalf) {
		t.Fatalf("change key without on behalf of: %d %s", code, raw)
	}
	// Below admin, a write expecting another version than the live one is refused whole.
	if code, _, raw := postChangeSet(t, srv, "", `{"writes":[
		{"kind":"group","name":"billing","spec":{}},
		{"kind":"operation","name":"support.classify","patch":{"settings":{"model":"large-1"}},"expected_version":7}]}`, as...); code != http.StatusConflict ||
		!strings.Contains(raw, "expected version 7") {
		t.Fatalf("change key, stale write: %d %s", code, raw)
	}
	// Operations only: a change key may write them.
	code, ans, raw := postChangeSet(t, srv, "", `{"writes":[
		{"kind":"operation","name":"support.reply","patch":{"settings":{"model":"large-1"}}},
		{"kind":"operation","name":"support.classify","patch":{"settings":{"model":"large-1"}}}]}`, as...)
	if code != http.StatusOK || ans.ChangeSet == nil || ans.ChangeSet.Actor != "agent" || ans.ChangeSet.OnBehalfOf != "ops@example.com" {
		t.Fatalf("change key, operations: %d %s", code, raw)
	}
	for _, c := range ans.Changes {
		if c.Actor != "agent" || c.OnBehalfOf != "ops@example.com" {
			t.Fatalf("change %+v does not name the key and who it is for", c)
		}
	}
	// A read key may read a set but not write one.
	reader := tbNewKey(t, srv, `{"name":"viewer","role":"read"}`)
	if resp, got := srv.Do(t, "GET", fmt.Sprintf("/admin/v1/change-sets/%d", ans.ChangeSet.ID), "",
		"Authorization", "Bearer "+reader); resp.StatusCode != http.StatusOK {
		t.Fatalf("read key, GET set: %d %s", resp.StatusCode, got)
	}
	if code, _, raw := postChangeSet(t, srv, "", `{"writes":[{"kind":"group","name":"billing","spec":{}}]}`,
		"Authorization", "Bearer "+reader); code != http.StatusForbidden {
		t.Fatalf("read key, write: %d %s", code, raw)
	}
}

func TestApplyRecordsOneSet(t *testing.T) {
	srv := changeSetSlice(t)
	changes := registryfileApplyOK(t, srv, "application/json", "", `[
		{"kind":"group","name":"billing","spec":{}},
		{"kind":"group","name":"sales","spec":{}}]`)
	if len(changes) != 2 || changes[0].ChangeSet == nil || changes[1].ChangeSet == nil || *changes[0].ChangeSet != *changes[1].ChangeSet {
		t.Fatalf("apply of two objects: %+v", changes)
	}
	resp, got := srv.Do(t, "GET", fmt.Sprintf("/admin/v1/change-sets/%d", *changes[0].ChangeSet), "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(got), `"title":"Add 2 groups"`) ||
		!strings.Contains(string(got), `"note":"test"`) {
		t.Fatalf("apply's set: %d %s", resp.StatusCode, got)
	}
	one := registryfileApplyOK(t, srv, "application/json", "", `[{"kind":"group","name":"ops","spec":{}}]`)
	if len(one) != 1 || one[0].ChangeSet != nil {
		t.Fatalf("apply of one object: %+v", one)
	}
	// A dry run makes no set, and its changes carry none.
	dry := registryfileApplyOK(t, srv, "application/json", "dry_run=true", `[
		{"kind":"group","name":"north","spec":{}},
		{"kind":"group","name":"south","spec":{}}]`)
	if len(dry) != 2 || dry[0].ChangeSet != nil || dry[0].ID != 0 {
		t.Fatalf("apply dry run: %+v", dry)
	}
	// A change key's apply records a set too.
	key := tbNewKey(t, srv, `{"name":"agent","role":"change"}`)
	byKey := registryfileApplyOK(t, srv, "application/json", "", `[
		{"kind":"group","name":"east","spec":{}},
		{"kind":"group","name":"west","spec":{}}]`, "Authorization", "Bearer "+key, core.HeaderOnBehalf, "ops@example.com")
	if len(byKey) != 2 || byKey[0].ChangeSet == nil {
		t.Fatalf("change key apply: %+v", byKey)
	}
}

// The store checks the names the whole set leaves, so the order of its writes does not matter: a model deleted
// before the operations move off it, and an operation moved into a group the set creates after it.
func TestChangeSetOrderFree(t *testing.T) {
	srv := changeSetSlice(t)
	code, ans, raw := postChangeSet(t, srv, "", `{"title":"Retire small-1","writes":[
		{"kind":"model","name":"small-1","delete":true},
		{"kind":"operation","name":"support.reply","patch":{"settings":{"model":"large-1"}}},
		{"kind":"operation","name":"support.classify","patch":{"group":"billing","settings":{"model":"large-1"}}},
		{"kind":"group","name":"billing","spec":{}}]}`)
	if code != http.StatusOK || ans.ChangeSet == nil || ans.ChangeSet.Size != 4 || len(ans.Changes) != 4 {
		t.Fatalf("retire small-1: %d %s", code, raw)
	}
	if resp, got := srv.Do(t, "GET", "/admin/v1/objects/model/small-1", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("small-1 is still there: %d %s", resp.StatusCode, got)
	}
}

// A set is its project's own: another project's key neither reads it nor reaches demo's objects through a set.
func TestChangeSetOtherProject(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.BootstrapToken = "tok" })
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	code, ans, raw := postChangeSet(t, srv, "", `{"writes":[{"kind":"group","name":"billing","spec":{}},{"kind":"group","name":"sales","spec":{}}]}`)
	if code != http.StatusOK || ans.ChangeSet == nil {
		t.Fatalf("demo's set: %d %s", code, raw)
	}
	resp, body := srv.Do(t, "POST", "/admin/v1/projects", `{"name":"other"}`, "Authorization", "Bearer tok")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("project other: %d %s", resp.StatusCode, body)
	}
	other, _ := decode(t, body)["key"].(string)
	resp, got := srv.Do(t, "GET", fmt.Sprintf("/admin/v1/change-sets/%d", ans.ChangeSet.ID), "", "Authorization", "Bearer "+other)
	if want := fmt.Sprintf("change set %d does not exist", ans.ChangeSet.ID); resp.StatusCode != http.StatusNotFound ||
		!strings.Contains(string(got), want) {
		t.Fatalf("another project reads demo's set: %d %s", resp.StatusCode, got)
	}
	if code, _, raw := postChangeSet(t, srv, "", `{"writes":[{"kind":"group","name":"support","patch":{"owners":["ops@example.com"]}},
		{"kind":"group","name":"billing","delete":true}]}`, "Authorization", "Bearer "+other); code != http.StatusNotFound {
		t.Fatalf("another project patches demo's group: %d %s", code, raw)
	}
	if _, got := srv.Do(t, "GET", "/admin/v1/objects/group/support", ""); strings.Contains(string(got), "ops@example.com") {
		t.Fatalf("another project's set changed demo's group support: %s", got)
	}
}

// The body is at most 8 MiB.
func TestChangeSetBodyLimit(t *testing.T) {
	srv := changeSetSlice(t)
	body := `{"writes":[{"kind":"group","name":"a","spec":{"description":"` + strings.Repeat("a", 8<<20) + `"}}]}`
	if code, _, raw := postChangeSet(t, srv, "", body); code != http.StatusBadRequest || !strings.Contains(raw, "the body is larger than") {
		t.Fatalf("a body over 8 MiB: %d %.300s", code, raw)
	}
}

// A registry file of more documents than a set holds still applies whole, as before the change sets, with no set.
func TestApplyOverSetLimit(t *testing.T) {
	srv := servertest.Start(t)
	docs := make([]string, core.MaxChangeSetWrites+1)
	for i := range docs {
		docs[i] = fmt.Sprintf(`{"kind":"group","name":"g%04d","spec":{}}`, i)
	}
	changes := registryfileApplyOK(t, srv, "application/json", "", "["+strings.Join(docs, ",")+"]")
	if len(changes) != len(docs) {
		t.Fatalf("apply of %d documents made %d changes", len(docs), len(changes))
	}
	for _, c := range changes {
		if c.ChangeSet != nil || c.ID == 0 {
			t.Fatalf("change %+v: want a written change with no set", c)
		}
	}
}

// The eval gate judges a change key's set as it judges one write: an advisory gate's warning reaches the set's
// answer, and a required gate refuses the set whole.
func TestChangeSetEvalGate(t *testing.T) {
	srv, change := gateSlice(t)
	as := rolesAs(change)
	raise := func(def, concise int, group string) string {
		return fmt.Sprintf(`{"writes":[{"kind":"operation","name":"support.draft","patch":{"variants":[`+
			`{"name":"default","weight":%d},{"name":"concise","weight":%d}]}},{"kind":"group","name":%q,"spec":{}}]}`, def, concise, group)
	}

	gateSet(t, srv, "operation", "support.draft", "advisory")
	code, ans, raw := postChangeSet(t, srv, "", raise(80, 20, "billing"), as...)
	if code != http.StatusOK || ans.ChangeSet == nil || len(ans.Warnings) != 1 || ans.Warnings[0]["name"] != "eval_gate" ||
		ans.Warnings[0]["advisory"] != true || ans.Warnings[0]["message"] != gateNoRunMsg {
		t.Fatalf("advisory gate: %d %s, want 200 with the gate's one warning", code, raw)
	}
	if w := gateWeights(t, srv); w["concise"] != 20 {
		t.Fatalf("weights %v, want concise at 20", w)
	}

	gateSet(t, srv, "operation", "support.draft", "required")
	resp, got := srv.Do(t, "POST", "/admin/v1/change-sets", raise(60, 40, "sales"), rolesAs(change, core.HeaderReason, "test")...)
	gateRefused(t, "required gate", resp.StatusCode, got, gateNoRunMsg)
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/group/sales", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("a set the gate refused wrote group sales: %d", resp.StatusCode)
	}
	if w := gateWeights(t, srv); w["concise"] != 20 {
		t.Fatalf("weights %v, want concise still at 20", w)
	}
}
