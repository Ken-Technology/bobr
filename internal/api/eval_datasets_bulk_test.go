// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// dsBatch is the answer of the dataset batch routes.
type dsBatch struct {
	ChangeSet *core.ChangeSet `json:"change_set"`
	Changes   []core.Change   `json:"changes"`
	Unchanged []string        `json:"unchanged"`
}

// dsCreate creates cases datasets of support.reply with description.
func dsCreate(t *testing.T, srv *servertest.Server, description string, names ...string) {
	t.Helper()
	for _, name := range names {
		resp, body := srv.Do(t, "PUT", "/admin/v1/eval/datasets/"+name,
			`{"kind":"cases","operation":"support.reply","description":"`+description+`"}`, dsReason, "test")
		dsWant(t, "create "+name, resp, body, http.StatusOK)
	}
}

// dsLabels creates the labels dataset of rubric helpful, as the label queue does.
func dsLabels(t *testing.T, srv *servertest.Server) {
	t.Helper()
	audit := core.Audit{Reason: "test", Actor: "label-queue", ActorKind: "system"}
	if _, _, err := srv.Store.CreateDataset(context.Background(), "demo",
		core.Dataset{Name: "labels.helpful", Kind: core.DatasetLabels, Rubric: "helpful"}, audit, false); err != nil {
		t.Fatal(err)
	}
}

// TestDeleteDatasetsRoute: many datasets go in one write and one change set that cannot be undone, a dry run writes
// nothing, a bad batch or one missing name refuses them all, and a labels dataset needs an admin key.
func TestDeleteDatasetsRoute(t *testing.T) {
	srv, changeKey := dsStart(t)
	dsCreate(t, srv, "", "gold", "silver", "bronze")
	dsLabels(t, srv)
	resp, body := srv.Do(t, "POST", "/admin/v1/eval/datasets/gold/cases", "["+dsCaseLine("c01", "one")+","+dsCaseLine("c02", "two")+"]", dsReason, "test")
	dsWant(t, "add cases", resp, body, http.StatusOK)
	const path = "/admin/v1/eval/datasets/delete"

	for _, tc := range []struct{ body, want string }{
		{`{"names":[]}`, "names must name 1 to 1000 datasets"},
		{`{"names":["gold","gold"]}`, "dataset gold is named twice"},
		{`{"names":["gold"],"description":"x"}`, "the body is not the JSON this route takes"},
	} {
		resp, body = srv.Do(t, "POST", path, tc.body, dsReason, "test")
		dsWant(t, tc.body, resp, body, http.StatusBadRequest, `"invalid"`, tc.want)
	}
	resp, body = srv.Do(t, "POST", path, `{"names":["gold","missing"]}`, dsReason, "test")
	dsWant(t, "a missing name", resp, body, http.StatusNotFound, "dataset missing not found")
	resp, body = srv.Do(t, "GET", "/admin/v1/eval/datasets/gold", "")
	dsWant(t, "gold after the refused batch", resp, body, http.StatusOK, `"cases":2`)

	resp, body = srv.Do(t, "POST", path+"?dry_run=true", `{"names":["gold","silver"]}`, dsReason, "test")
	dsWant(t, "dry run", resp, body, http.StatusOK)
	dry := dsDecode[dsBatch](t, body)
	if dry.ChangeSet == nil || dry.ChangeSet.ID != 0 || dry.ChangeSet.Title != "Delete 2 datasets" || len(dry.Changes) != 2 || dry.Changes[0].ID != 0 {
		t.Fatalf("dry run: %s", body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/eval/datasets/gold", "")
	dsWant(t, "gold after the dry run", resp, body, http.StatusOK, `"cases":2`)

	resp, body = srv.Do(t, "POST", path, `{"names":["gold","silver"]}`, dsReason, "retired")
	dsWant(t, "delete two", resp, body, http.StatusOK, `"unchanged":[]`)
	got := dsDecode[dsBatch](t, body)
	if got.ChangeSet == nil || got.ChangeSet.ID == 0 || got.ChangeSet.Size != 2 || !got.ChangeSet.NoUndo ||
		got.ChangeSet.Note != "retired" || len(got.Changes) != 2 {
		t.Fatalf("delete two: %s", body)
	}
	for i, name := range []string{"gold", "silver"} {
		c := got.Changes[i]
		if c.Name != name || c.Kind != core.KindDataset || len(c.After) != 0 || c.ChangeSet == nil || *c.ChangeSet != got.ChangeSet.ID {
			t.Fatalf("change %d: %+v", i, c)
		}
	}
	if !strings.Contains(string(got.Changes[0].Before), `"cases":2`) {
		t.Fatalf("gold's change does not count its cases: %s", got.Changes[0].Before)
	}
	for _, name := range []string{"gold", "silver"} {
		resp, body = srv.Do(t, "GET", "/admin/v1/eval/datasets/"+name, "")
		dsWant(t, name+" after the delete", resp, body, http.StatusNotFound)
	}
	// Undoing the set is refused, as for every set that holds a dataset change.
	resp, body = srv.Do(t, "POST", fmt.Sprintf("/admin/v1/change-sets/%d/revert", got.ChangeSet.ID), "", dsReason, "test")
	dsWant(t, "undo the delete", resp, body, http.StatusBadRequest, "cannot be undone")

	// A labels dataset needs an admin key: a change key's batch that names one deletes nothing.
	resp, body = srv.Do(t, "POST", path, `{"names":["bronze","labels.helpful"]}`, dsReason, "test",
		"Authorization", "Bearer "+changeKey, core.HeaderOnBehalf, "OPS-1")
	dsWant(t, "labels with a change key", resp, body, http.StatusForbidden, `"forbidden"`, "deleting labels dataset labels.helpful needs an admin key")
	resp, body = srv.Do(t, "GET", "/admin/v1/eval/datasets/bronze", "")
	dsWant(t, "bronze after the refusal", resp, body, http.StatusOK)

	// One dataset is one change and no set; an admin key deletes a labels dataset.
	resp, body = srv.Do(t, "POST", path, `{"names":["labels.helpful"]}`, dsReason, "test")
	dsWant(t, "labels with an admin key", resp, body, http.StatusOK, `"change_set":null`, `"kind":"dataset"`)
}

// TestUpdateDatasetsRoute: one description for many datasets in one write; a dataset that has it already is named in
// unchanged; an empty one clears it; a labels dataset, a missing name or a bad description refuses them all.
func TestUpdateDatasetsRoute(t *testing.T) {
	srv, _ := dsStart(t)
	dsCreate(t, srv, "old", "gold", "silver")
	dsCreate(t, srv, "from calls", "bronze")
	dsLabels(t, srv)
	const path = "/admin/v1/eval/datasets/update"

	for _, tc := range []struct {
		body   string
		status int
		want   string
	}{
		{`{"names":["gold"]}`, http.StatusBadRequest, "description is required; an empty one clears it"},
		{`{"names":[],"description":"x"}`, http.StatusBadRequest, "names must name 1 to 1000 datasets"},
		{`{"names":["gold"],"description":"a\u0007b"}`, http.StatusBadRequest, "description must be text with no control characters but newline and tab"},
		{`{"names":["gold","labels.helpful"],"description":"x"}`, http.StatusBadRequest, "dataset labels.helpful is written only by the label queue and label import"},
		{`{"names":["gold","missing"],"description":"x"}`, http.StatusNotFound, "dataset missing not found"},
	} {
		resp, body := srv.Do(t, "POST", path, tc.body, dsReason, "test")
		dsWant(t, tc.body, resp, body, tc.status, tc.want)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/eval/datasets/gold", "")
	dsWant(t, "gold after the refusals", resp, body, http.StatusOK, `"description":"old"`)

	resp, body = srv.Do(t, "POST", path+"?dry_run=true", `{"names":["gold","silver","bronze"],"description":"from calls"}`, dsReason, "test")
	dsWant(t, "dry run", resp, body, http.StatusOK, `"unchanged":["dataset bronze"]`)
	resp, body = srv.Do(t, "GET", "/admin/v1/eval/datasets/gold", "")
	dsWant(t, "gold after the dry run", resp, body, http.StatusOK, `"description":"old"`)

	resp, body = srv.Do(t, "POST", path, `{"names":["gold","silver","bronze"],"description":"from calls"}`, dsReason, "one line")
	dsWant(t, "set", resp, body, http.StatusOK, `"unchanged":["dataset bronze"]`)
	got := dsDecode[dsBatch](t, body)
	if got.ChangeSet == nil || got.ChangeSet.ID == 0 || got.ChangeSet.Title != "Set the description of 2 datasets" ||
		!got.ChangeSet.NoUndo || len(got.Changes) != 2 {
		t.Fatalf("set: %s", body)
	}
	if c := got.Changes[0]; c.Name != "gold" || !strings.Contains(string(c.Before), `"description":"old"`) ||
		!strings.Contains(string(c.After), `"description":"from calls"`) {
		t.Fatalf("gold's change: %s", body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/eval/datasets/silver", "")
	dsWant(t, "silver after", resp, body, http.StatusOK, `"description":"from calls"`)

	// An empty description clears it; one dataset is one change and no set.
	resp, body = srv.Do(t, "POST", path, `{"names":["gold"],"description":""}`, dsReason, "test")
	dsWant(t, "clear", resp, body, http.StatusOK, `"change_set":null`)
	resp, body = srv.Do(t, "GET", "/admin/v1/eval/datasets/gold", "")
	dsWant(t, "gold after the clear", resp, body, http.StatusOK)
	if strings.Contains(string(body), `"description"`) {
		t.Fatalf("gold keeps a description: %s", body)
	}
	// Creating silver again with its old description is a conflict now, as any other difference is.
	resp, body = srv.Do(t, "PUT", "/admin/v1/eval/datasets/silver", `{"kind":"cases","operation":"support.reply","description":"old"}`, dsReason, "test")
	dsWant(t, "create with the old description", resp, body, http.StatusConflict, `"conflict"`)
}

// TestDatasetBatchLimitsAndOrder: more than core.MaxChangeSetWrites names refuse either batch; changes follow the
// order of names, not of creation; a cleared description titles the set "Clear the description of N datasets"; and
// the set keeps the person a change key wrote for.
func TestDatasetBatchLimitsAndOrder(t *testing.T) {
	srv, changeKey := dsStart(t)
	dsCreate(t, srv, "old", "gold", "silver")
	names := make([]string, core.MaxChangeSetWrites+1)
	for i := range names {
		names[i] = fmt.Sprintf("d%04d", i)
	}
	for route, body := range map[string]any{
		"delete": map[string]any{"names": names},
		"update": map[string]any{"names": names, "description": "x"},
	} {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		resp, got := srv.Do(t, "POST", "/admin/v1/eval/datasets/"+route, string(raw), dsReason, "test")
		dsWant(t, route+" of 1001 names", resp, got, http.StatusBadRequest, `"invalid"`, "names must name 1 to 1000 datasets")
	}

	resp, body := srv.Do(t, "POST", "/admin/v1/eval/datasets/update", `{"names":["silver","gold"],"description":""}`, dsReason, "tidy",
		"Authorization", "Bearer "+changeKey, core.HeaderOnBehalf, "OPS-1")
	dsWant(t, "clear two", resp, body, http.StatusOK, `"unchanged":[]`)
	got := dsDecode[dsBatch](t, body)
	if got.ChangeSet == nil || got.ChangeSet.Title != "Clear the description of 2 datasets" || got.ChangeSet.OnBehalfOf != "OPS-1" ||
		!got.ChangeSet.NoUndo || len(got.Changes) != 2 || got.Changes[0].Name != "silver" || got.Changes[1].Name != "gold" {
		t.Fatalf("clear two: %s", body)
	}
	for _, c := range got.Changes {
		if c.OnBehalfOf != "OPS-1" || strings.Contains(string(c.After), `"description"`) || !strings.Contains(string(c.Before), `"description":"old"`) {
			t.Fatalf("change of %s: %+v", c.Name, c)
		}
	}
}

// TestDatasetNamedLikeABatchKeepsItsRoutes: the batch routes take only POST, so a dataset named delete or update still
// answers its own GET, PUT and DELETE, and the single DELETE still answers one change and no set.
func TestDatasetNamedLikeABatchKeepsItsRoutes(t *testing.T) {
	srv, _ := dsStart(t)
	dsCreate(t, srv, "", "delete", "update")
	resp, body := srv.Do(t, "GET", "/admin/v1/eval/datasets/delete", "")
	dsWant(t, "get delete", resp, body, http.StatusOK, `"name":"delete"`)
	resp, body = srv.Do(t, "PUT", "/admin/v1/eval/datasets/update", `{"kind":"cases","operation":"support.reply"}`, dsReason, "test")
	dsWant(t, "put update again", resp, body, http.StatusOK, `"change":null`)

	resp, body = srv.Do(t, "DELETE", "/admin/v1/eval/datasets/delete", "", dsReason, "test")
	dsWant(t, "DELETE delete", resp, body, http.StatusOK, `"change":{`, `"name":"delete"`)
	if strings.Contains(string(body), `"change_set"`) || strings.Contains(string(body), `"changes"`) {
		t.Fatalf("the single delete answers a batch's shape: %s", body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/eval/datasets/delete", "")
	dsWant(t, "delete after its DELETE", resp, body, http.StatusNotFound)
	resp, body = srv.Do(t, "GET", "/admin/v1/eval/datasets/update", "")
	dsWant(t, "update after delete's DELETE", resp, body, http.StatusOK, `"name":"update"`)

	resp, body = srv.Do(t, "POST", "/admin/v1/eval/datasets/delete", `{"names":["update"]}`, dsReason, "test")
	dsWant(t, "batch delete of update", resp, body, http.StatusOK, `"change_set":null`, `"name":"update"`)
	resp, body = srv.Do(t, "GET", "/admin/v1/eval/datasets/update", "")
	dsWant(t, "update after the batch", resp, body, http.StatusNotFound)
}
