// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// dsStart is bobr with project demo, the operation support.reply of the foundation's first steps, and a
// change key.
func dsStart(t *testing.T) (srv *servertest.Server, changeKey string) {
	t.Helper()
	srv = servertest.Start(t)
	for _, args := range [][]string{
		{"vendor", "add", "fake-a", "--adapter", "openai", "--base-url", "http://127.0.0.1:9901/v1"},
		{"model", "add", "small-1", "--tier", "fake-a", "--price-input", "1", "--price-output", "2"},
		{"group", "add", "support"},
		{"op", "add", "support.reply", "--group", "support", "--model", "small-1"},
	} {
		srv.MustCLI(t, args...)
	}
	var created struct {
		Key string `json:"key"`
	}
	out := srv.MustCLI(t, "key", "create", "ds-change", "--role", "change", "--json")
	if err := json.Unmarshal([]byte(out), &created); err != nil || created.Key == "" {
		t.Fatalf("key create: %v: %s", err, out)
	}
	return srv, created.Key
}

const (
	dsReason = core.HeaderReason
	ndjson   = "application/x-ndjson"
)

func dsCaseLine(id, text string) string {
	return `{"id":"` + id + `","input":{"messages":[{"role":"user","content":[{"type":"text","text":"` + text + `"}]}]}}`
}

func dsDecode[T any](t *testing.T, body []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("not the JSON wanted: %v: %s", err, body)
	}
	return v
}

func dsWant(t *testing.T, what string, resp *http.Response, body []byte, status int, contains ...string) {
	t.Helper()
	if resp.StatusCode != status {
		t.Fatalf("%s: %d %s, want %d", what, resp.StatusCode, body, status)
	}
	for _, c := range contains {
		if !strings.Contains(string(body), c) {
			t.Fatalf("%s: %s, want it to hold %q", what, body, c)
		}
	}
}

func TestDatasetRoutes(t *testing.T) {
	srv, _ := dsStart(t)
	const path = "/admin/v1/eval/datasets/gold"

	// Every write checks the note it is given.
	for _, w := range []struct{ method, path, body string }{
		{"PUT", path, `{"kind":"cases","operation":"support.reply"}`},
		{"POST", path + "/cases", `[]`},
		{"DELETE", path + "/cases/c01", ""},
		{"DELETE", path, ""},
	} {
		resp, body := srv.Do(t, w.method, w.path, w.body, dsReason, longNote)
		dsWant(t, w.method+" "+w.path+" with a long note", resp, body, http.StatusBadRequest, `"invalid"`, tooLongNote)
	}

	resp, body := srv.Do(t, "PUT", path, `{"kind":"cases","operation":"support.reply","description":"a few"}`, dsReason, "test")
	dsWant(t, "create", resp, body, http.StatusOK)
	created := dsDecode[struct {
		Dataset core.Dataset `json:"dataset"`
		Change  *core.Change `json:"change"`
	}](t, body)
	if created.Dataset.Name != "gold" || created.Dataset.Kind != "cases" || created.Change == nil || created.Change.ID == 0 || created.Change.Kind != core.KindDataset {
		t.Fatalf("create: %s", body)
	}
	resp, body = srv.Do(t, "PUT", path, `{"kind":"cases","operation":"support.reply","description":"a few"}`, dsReason, "test")
	dsWant(t, "create again", resp, body, http.StatusOK, `"change":null`)
	resp, body = srv.Do(t, "PUT", path, `{"operation":"support.reply","description":"other"}`, dsReason, "test")
	dsWant(t, "create with another description", resp, body, http.StatusConflict, `"conflict"`)

	lines := dsCaseLine("c01", "one") + "\n\n" + dsCaseLine("c09", "nine") + "\n"
	resp, body = srv.Do(t, "POST", path+"/cases", lines, dsReason, "test", "Content-Type", ndjson)
	dsWant(t, "put NDJSON", resp, body, http.StatusOK)
	if c := dsDecode[core.CaseCounts](t, body); c != (core.CaseCounts{Added: 2}) {
		t.Fatalf("put NDJSON: %s", body)
	}
	resp, body = srv.Do(t, "POST", path+"/cases", "["+dsCaseLine("c01", "one")+","+dsCaseLine("c02", "two")+"]", dsReason, "test")
	dsWant(t, "put a JSON array", resp, body, http.StatusOK)
	if c := dsDecode[core.CaseCounts](t, body); c != (core.CaseCounts{Added: 1, Unchanged: 1}) {
		t.Fatalf("put a JSON array: %s", body)
	}
	resp, body = srv.Do(t, "POST", path+"/cases?dry_run=true", "["+dsCaseLine("c03", "three")+"]", dsReason, "test")
	dsWant(t, "put dry run", resp, body, http.StatusOK)
	if c := dsDecode[core.CaseCounts](t, body); c != (core.CaseCounts{Added: 1}) {
		t.Fatalf("put dry run: %s", body)
	}

	resp, body = srv.Do(t, "GET", path, "")
	dsWant(t, "get", resp, body, http.StatusOK)
	if d := dsDecode[core.Dataset](t, body); d.Cases != 3 || d.Dev != 2 || d.Holdout != 1 || d.Operation != "support.reply" || d.Description != "a few" {
		t.Fatalf("get: %s", body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/eval/datasets", "")
	dsWant(t, "list", resp, body, http.StatusOK)
	list := dsDecode[struct {
		Datasets []core.Dataset `json:"datasets"`
	}](t, body)
	if len(list.Datasets) != 1 || list.Datasets[0].Name != "gold" || list.Datasets[0].Cases != 3 {
		t.Fatalf("list: %s", body)
	}

	resp, body = srv.Do(t, "DELETE", path+"/cases/c02", "", dsReason, "test")
	dsWant(t, "delete a case", resp, body, http.StatusOK, `"kind":"dataset"`)
	resp, body = srv.Do(t, "DELETE", path+"/cases/c02", "", dsReason, "test")
	dsWant(t, "delete the case again", resp, body, http.StatusNotFound, "case c02 not found in dataset gold")
	resp, body = srv.Do(t, "GET", path+"/cases", "")
	dsWant(t, "list cases", resp, body, http.StatusOK, `"c01"`)
	if strings.Contains(string(body), `"c02"`) || strings.Contains(string(body), "next_cursor") {
		t.Fatalf("list cases after the delete: %s", body)
	}

	resp, body = srv.Do(t, "DELETE", path, "", dsReason, "test")
	dsWant(t, "delete the dataset", resp, body, http.StatusOK, `"before":{"kind":"cases"`)
	if strings.Contains(string(body), `"after"`) {
		t.Fatalf("the delete's change has an after: %s", body)
	}
	resp, body = srv.Do(t, "GET", path, "")
	dsWant(t, "get after the delete", resp, body, http.StatusNotFound, "dataset gold not found")
}

func TestPutDatasetChecksOperation(t *testing.T) {
	srv, _ := dsStart(t)
	resp, body := srv.Do(t, "PUT", "/admin/v1/eval/datasets/gold", `{"kind":"cases","operation":"nope.reply"}`, dsReason, "test")
	dsWant(t, "an unknown operation", resp, body, http.StatusBadRequest, `"invalid"`, "operation nope.reply does not exist")
	resp, body = srv.Do(t, "PUT", "/admin/v1/eval/datasets/labels.helpful", `{"kind":"labels","rubric":"helpful"}`, dsReason, "test")
	dsWant(t, "kind labels", resp, body, http.StatusBadRequest, "a labels dataset is written only by the label queue and label import")
	resp, body = srv.Do(t, "PUT", "/admin/v1/eval/datasets/gold", `{"kind":"cases"}`, dsReason, "test")
	dsWant(t, "no operation", resp, body, http.StatusBadRequest, "a cases dataset needs an operation")
	resp, body = srv.Do(t, "PUT", "/admin/v1/eval/datasets/gold", `{"kind":"cases","operation":"support.reply","extra":1}`, dsReason, "test")
	dsWant(t, "an unknown field", resp, body, http.StatusBadRequest, `"invalid"`)
}

func TestListCasesHoldout(t *testing.T) {
	srv, changeKey := dsStart(t)
	file, err := os.ReadFile("../../examples/evals/support-gold.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	const path = "/admin/v1/eval/datasets/support-gold"
	resp, body := srv.Do(t, "PUT", path, `{"kind":"cases","operation":"support.reply"}`, dsReason, "test")
	dsWant(t, "create", resp, body, http.StatusOK)
	resp, body = srv.Do(t, "POST", path+"/cases", string(file), dsReason, "test", "Content-Type", ndjson)
	dsWant(t, "put the example cases", resp, body, http.StatusOK, `"added":40`)

	type caseList struct {
		Cases      []core.Case `json:"cases"`
		NextCursor string      `json:"next_cursor"`
	}
	asChange := []string{"Authorization", "Bearer " + changeKey}

	resp, body = srv.Do(t, "GET", path+"/cases", "", asChange...)
	dsWant(t, "a change key, dev only", resp, body, http.StatusOK)
	dev := dsDecode[caseList](t, body)
	if len(dev.Cases) != 34 {
		t.Fatalf("a change key read %d cases, want the 34 dev ones", len(dev.Cases))
	}
	for _, c := range dev.Cases {
		if c.Split != core.SplitDev {
			t.Fatalf("a change key read %s on the %s side", c.ID, c.Split)
		}
	}
	resp, body = srv.Do(t, "GET", path+"/cases?split=all", "", asChange...)
	if dsWant(t, "split=all, no include_holdout", resp, body, http.StatusOK); len(dsDecode[caseList](t, body).Cases) != 34 {
		t.Fatalf("split=all with no include_holdout: %s", body)
	}
	resp, body = srv.Do(t, "GET", path+"/cases?split=holdout", "", asChange...)
	dsWant(t, "split=holdout, no include_holdout", resp, body, http.StatusBadRequest, "held-out cases need include_holdout=true")
	resp, body = srv.Do(t, "GET", path+"/cases?include_holdout=true", "", asChange...)
	dsWant(t, "a change key, include_holdout", resp, body, http.StatusForbidden, `"forbidden"`, `"held-out case"`)

	resp, body = srv.Do(t, "GET", path+"/cases?include_holdout=true", "")
	dsWant(t, "an admin key, include_holdout", resp, body, http.StatusOK)
	if all := dsDecode[caseList](t, body); len(all.Cases) != 40 || all.NextCursor != "" {
		t.Fatalf("an admin key read %d cases, next %q; want 40", len(all.Cases), all.NextCursor)
	}
	resp, body = srv.Do(t, "GET", path+"/cases?include_holdout=true&split=holdout", "")
	dsWant(t, "an admin key, the held-out side", resp, body, http.StatusOK)
	var held []string
	for _, c := range dsDecode[caseList](t, body).Cases {
		held = append(held, c.ID)
	}
	if strings.Join(held, " ") != "c09 c25 c27 c28 c32 c40" {
		t.Fatalf("held out: %v", held)
	}
	resp, body = srv.Do(t, "GET", path+"/cases?include_holdout=true&limit=30", "")
	dsWant(t, "a page of 30", resp, body, http.StatusOK, `"next_cursor":"c30"`)

	// Counts are aggregates: every reader sees them.
	resp, body = srv.Do(t, "GET", path, "", asChange...)
	dsWant(t, "counts with a change key", resp, body, http.StatusOK, `"cases":40`, `"dev":34`, `"holdout":6`)

	for q, want := range map[string]string{
		"as_of=yesterday":       "as_of must be an RFC 3339 time",
		"split=train":           "split must be dev, holdout or all",
		"include_holdout=maybe": "include_holdout must be true or false",
		"limit=0":               "limit must be 1 to 5000",
		"limit=5001":            "limit must be 1 to 5000",
	} {
		resp, body = srv.Do(t, "GET", path+"/cases?"+q, "")
		dsWant(t, q, resp, body, http.StatusBadRequest, want)
	}
	resp, body = srv.Do(t, "GET", path+"/cases?as_of=2020-01-01T00:00:00Z", "")
	dsWant(t, "as of before the dataset", resp, body, http.StatusOK, `"cases":[]`)
}

func TestPutCasesBadLine(t *testing.T) {
	srv, _ := dsStart(t)
	const path = "/admin/v1/eval/datasets/gold"
	resp, body := srv.Do(t, "PUT", path, `{"operation":"support.reply"}`, dsReason, "test")
	dsWant(t, "create", resp, body, http.StatusOK)
	lines := dsCaseLine("c01", "one") + "\n" + dsCaseLine("c02", "two") + "\n" + `{"id":"c03","inputs":{}}` + "\n"
	resp, body = srv.Do(t, "POST", path+"/cases", lines, dsReason, "test", "Content-Type", ndjson)
	dsWant(t, "a bad third line", resp, body, http.StatusBadRequest, `"invalid"`, "line 3:")
	resp, body = srv.Do(t, "POST", path+"/cases", dsCaseLine("c01", "one")+"\nnot json\n", dsReason, "test", "Content-Type", ndjson)
	dsWant(t, "a line that is not JSON", resp, body, http.StatusBadRequest, "line 2:")
	d, err := srv.Store.GetDataset(context.Background(), "demo", "gold")
	if err != nil || d.Cases != 0 {
		t.Fatalf("after the bad writes: %+v %v; want no case", d, err)
	}
}

func TestLabelsDatasetWrites(t *testing.T) {
	srv, changeKey := dsStart(t)
	audit := core.Audit{Reason: "test", Actor: "label-queue", ActorKind: "system"}
	if _, _, err := srv.Store.CreateDataset(context.Background(), "demo",
		core.Dataset{Name: "labels.helpful", Kind: core.DatasetLabels, Rubric: "helpful"}, audit, false); err != nil {
		t.Fatal(err)
	}
	const path = "/admin/v1/eval/datasets/labels.helpful"
	const refused = "dataset labels.helpful is written only by the label queue and label import"
	resp, body := srv.Do(t, "POST", path+"/cases", "["+dsCaseLine("x1", "one")+"]", dsReason, "test")
	dsWant(t, "put cases", resp, body, http.StatusBadRequest, refused)
	resp, body = srv.Do(t, "DELETE", path+"/cases/x1", "", dsReason, "test")
	dsWant(t, "delete a case", resp, body, http.StatusBadRequest, refused)

	resp, body = srv.Do(t, "DELETE", path, "", dsReason, "test", "Authorization", "Bearer "+changeKey, core.HeaderOnBehalf, "OPS-1")
	dsWant(t, "delete with a change key", resp, body, http.StatusForbidden, `"forbidden"`, "deleting a labels dataset needs an admin key")
	resp, body = srv.Do(t, "DELETE", path, "", dsReason, "test")
	dsWant(t, "delete with an admin key", resp, body, http.StatusOK, `"kind":"dataset"`)
}
