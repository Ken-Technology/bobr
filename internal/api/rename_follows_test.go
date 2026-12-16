// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
)

// TestPicksFollowARenamedOperation: a caller that manages picks with an operation's old name keeps working: the
// put stores the pick under the new name, the list and the delete find it, and each answer says the name moved.
func TestPicksFollowARenamedOperation(t *testing.T) {
	srv := newPickSlice(t)
	if code, _, raw := rename(t, srv, "operation", "support.pickable", "support.choosy", ""); code != http.StatusOK {
		t.Fatalf("rename: %d %s", code, raw)
	}
	const note = "operation support.pickable is now support.choosy"
	resp, body := putPick(t, srv, "", `{"operation":"support.pickable","tenant":"t2","model":"alt-1"}`)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderRenamed) != note ||
		!strings.Contains(string(body), `"operation":"support.choosy"`) {
		t.Fatalf("put under the old name: %d %q %s", resp.StatusCode, resp.Header.Get(core.HeaderRenamed), body)
	}
	if got := listPicks(t, srv, "operation=support.pickable"); len(got) != 1 || got[0].Operation != "support.choosy" || got[0].Model != "alt-1" {
		t.Fatalf("list under the old name: %+v", got)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/picks?operation=support.pickable", "")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderRenamed) != note {
		t.Fatalf("the list's header: %d %q %s", resp.StatusCode, resp.Header.Get(core.HeaderRenamed), body)
	}
	// A dry run reads the same snapshot: it finds the pick under the new name and deletes nothing.
	resp, body = srv.Do(t, "DELETE", "/admin/v1/picks?operation=support.pickable&tenant=t2&dry_run=true", "", core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderRenamed) != note ||
		!strings.Contains(string(body), `"name":"operation=support.choosy tenant=t2"`) {
		t.Fatalf("dry-run delete under the old name: %d %q %s", resp.StatusCode, resp.Header.Get(core.HeaderRenamed), body)
	}
	resp, body = srv.Do(t, "DELETE", "/admin/v1/picks?operation=support.pickable&tenant=t2", "", core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderRenamed) != note {
		t.Fatalf("delete under the old name: %d %q %s", resp.StatusCode, resp.Header.Get(core.HeaderRenamed), body)
	}
	if got := listPicks(t, srv, "operation=support.choosy"); len(got) != 0 {
		t.Fatalf("the pick is still stored: %+v", got)
	}
	// The current name carries no note.
	resp, body = putPick(t, srv, "", `{"operation":"support.choosy","tenant":"t2","model":"alt-1"}`)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderRenamed) != "" {
		t.Fatalf("put under the new name: %d %q %s", resp.StatusCode, resp.Header.Get(core.HeaderRenamed), body)
	}
}

// TestPicksFollowARenamedGroup: a group pick named by the group's old name is stored, listed and deleted under its
// new name.
func TestPicksFollowARenamedGroup(t *testing.T) {
	srv := newPickSlice(t)
	srv.MustCLI(t, "set", "group", "support", "--patch", `{"settings":{"picks":{"models":[{"model":"alt-1"}]}}}`, "--reason", "test")
	if code, _, raw := rename(t, srv, "group", "support", "help", ""); code != http.StatusOK {
		t.Fatalf("rename: %d %s", code, raw)
	}
	const note = "group support is now help"
	resp, body := putPick(t, srv, "", `{"group":"support","tenant":"t7","model":"alt-1"}`)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderRenamed) != note || !strings.Contains(string(body), `"group":"help"`) {
		t.Fatalf("put under the old name: %d %q %s", resp.StatusCode, resp.Header.Get(core.HeaderRenamed), body)
	}
	if got := listPicks(t, srv, "group=support"); len(got) != 1 || got[0].Group != "help" {
		t.Fatalf("list under the old name: %+v", got)
	}
	resp, body = srv.Do(t, "DELETE", "/admin/v1/picks?group=support&tenant=t7", "", core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderRenamed) != note {
		t.Fatalf("delete under the old name: %d %q %s", resp.StatusCode, resp.Header.Get(core.HeaderRenamed), body)
	}
	if got := listPicks(t, srv, "group=help"); len(got) != 0 {
		t.Fatalf("the pick is still stored: %+v", got)
	}
}

// TestOpenBatchJobFollowsARenamedOperation: a job created before its operation is renamed, still taking rows, takes
// rows after it, answers the new name and starts.
func TestOpenBatchJobFollowsARenamedOperation(t *testing.T) {
	srv, _ := filesServer(t)
	resp, body := srv.Do(t, "POST", "/v1/batch/jobs", `{"spec":{"operation":"support.reply"},"rows":[`+plainChatRow("a")+"]}")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	var job struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &job); err != nil {
		t.Fatal(err)
	}
	if code, _, raw := rename(t, srv, "operation", "support.reply", "support.answer", ""); code != http.StatusOK {
		t.Fatalf("rename: %d %s", code, raw)
	}
	if resp, body = srv.Do(t, "POST", "/v1/batch/jobs/"+job.ID+"/rows", `{"rows":[`+plainChatRow("b")+"]}"); resp.StatusCode != http.StatusOK {
		t.Fatalf("add rows after the rename: %d %s", resp.StatusCode, body)
	}
	if resp, body = srv.Do(t, "GET", "/v1/batch/jobs/"+job.ID, ""); resp.StatusCode != http.StatusOK ||
		!strings.Contains(string(body), `"operation":"support.answer"`) {
		t.Fatalf("the job after the rename: %d %s", resp.StatusCode, body)
	}
	if resp, body = srv.Do(t, "POST", "/v1/batch/jobs/"+job.ID+"/start", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("start after the rename: %d %s", resp.StatusCode, body)
	}
}

// TestEvalSideFollowsARenamedOperation: the operation's dataset takes its new name, and the runs list filtered by
// the new name, or the old one, lists the runs made before the rename, under the new name.
func TestEvalSideFollowsARenamedOperation(t *testing.T) {
	e := rtEnv(t, 2)
	e.Put(t, core.KindOperation, "support.classify", map[string]any{"group": "support", "type": "chat", "settings": map[string]any{"model": "small-1"}})
	e.Dataset(t, "intents", "support.classify", evaltest.Cases(2)...)
	e.Put(t, core.KindSuite, "intents", core.SuiteSpec{Operation: "support.classify", Dataset: "intents",
		Scorers: []core.ScorerSpec{{Name: "good", Type: core.ScorerRegex, Pattern: "^GOOD"}}})
	before := e.Run(t, core.StartRun{Suite: "intents", Candidates: []string{"variant:default"}})
	if code, _, raw := rename(t, e.Srv, "operation", "support.classify", "support.triage", ""); code != http.StatusOK {
		t.Fatalf("rename: %d %s", code, raw)
	}
	resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/datasets/intents", "")
	dsWant(t, "the dataset", resp, body, http.StatusOK, `"operation":"support.triage"`)
	for _, q := range []string{"support.triage", "support.classify"} {
		resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs?operation="+q, "")
		dsWant(t, "runs of "+q, resp, body, http.StatusOK)
		page := dsDecode[rtListItems](t, body)
		if len(page.Runs) != 1 || page.Runs[0].ID != before.ID || page.Runs[0].Operation != "support.triage" {
			t.Fatalf("runs of %s: %s, want run %s under support.triage", q, body, before.ID)
		}
	}
	// A run made after the rename lists under the same name, and the unfiltered list answers the current name too.
	after := e.Run(t, core.StartRun{Suite: "intents", Candidates: []string{"variant:default"}})
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs?operation=support.triage", "")
	dsWant(t, "runs after the rename", resp, body, http.StatusOK)
	if page := dsDecode[rtListItems](t, body); len(page.Runs) != 2 || page.Runs[0].ID != after.ID || page.Runs[1].ID != before.ID {
		t.Fatalf("runs after the rename: %s, want %s then %s", body, after.ID, before.ID)
	}
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs?suite=intents", "")
	dsWant(t, "the suite's runs", resp, body, http.StatusOK)
	for _, run := range dsDecode[rtListItems](t, body).Runs {
		if run.Operation != "support.triage" {
			t.Fatalf("the suite's runs: %s, want every run under support.triage", body)
		}
	}
	// Another operation's filter does not take these runs.
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs?operation=support.reply", "")
	dsWant(t, "runs of support.reply", resp, body, http.StatusOK)
	if page := dsDecode[rtListItems](t, body); len(page.Runs) != 0 {
		t.Fatalf("runs of support.reply: %s, want none", body)
	}
}
