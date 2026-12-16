// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// evalRenameSlice is dsStart's slice plus model judge-1, rubric helpful, judge tone-judge, dataset support-gold and
// suite support-suite, whose dataset is support-gold and whose judge scorer names tone-judge. It answers a change key.
func evalRenameSlice(t *testing.T) (*servertest.Server, string) {
	t.Helper()
	srv, changeKey := dsStart(t)
	routePut(t, srv, "model", "judge-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"judge-1"}]}]}`)
	routePut(t, srv, "rubric", "helpful", `{"criteria":[{"name":"helpful","question":"q","choices":[{"key":"yes","score":1},{"key":"no","score":0}]}]}`)
	routePut(t, srv, "judge", "tone-judge", `{"rubric":"helpful","kind":"classify","model":"judge-1"}`)
	resp, body := srv.Do(t, "PUT", "/admin/v1/eval/datasets/support-gold", `{"operation":"support.reply"}`, core.HeaderReason, "test")
	dsWant(t, "dataset", resp, body, http.StatusOK)
	routePut(t, srv, "suite", "support-suite", `{"operation":"support.reply","dataset":"support-gold","scorers":[`+
		`{"name":"non-empty","type":"regex","pattern":"\\S"},{"name":"helpful","type":"judge","judge":"tone-judge"}]}`)
	return srv, changeKey
}

func TestRenameJudgeRewritesSuites(t *testing.T) {
	srv, changeKey := evalRenameSlice(t)
	code, ans, raw := rename(t, srv, "judge", "tone-judge", "voice-judge", "")
	if code != http.StatusOK || ans.ChangeSet == nil || ans.ChangeSet.Title != "Rename judge tone-judge to voice-judge" ||
		len(ans.Changes) != 2 || ans.Changes[0].RenamedFrom != "tone-judge" || ans.Changes[1].Name != "support-suite" {
		t.Fatalf("rename judge: %d %s", code, raw)
	}
	var suite core.SuiteSpec
	specOf(t, srv, core.KindSuite, "support-suite", &suite)
	if suite.Scorers[1].Judge != "voice-judge" {
		t.Fatalf("suite after the judge rename: %+v", suite)
	}

	// A change key renames a suite, which nothing names: one change, no set.
	resp, body := srv.Do(t, "POST", "/admin/v1/objects/suite/support-suite/rename", `{"to":"help-suite"}`, core.HeaderReason, "clearer name",
		"Authorization", "Bearer "+changeKey, core.HeaderOnBehalf, "OPS-1")
	dsWant(t, "rename suite with a change key", resp, body, http.StatusOK, `"change_set":null`, `"renamed_from":"support-suite"`)
	if _, err := srv.Store.GetObject(context.Background(), "demo", core.KindSuite, "help-suite"); err != nil {
		t.Fatalf("the renamed suite: %v", err)
	}
}

func TestRenameDatasetRoute(t *testing.T) {
	srv, changeKey := evalRenameSlice(t)
	path := "/admin/v1/eval/datasets/support-gold/rename"
	resp, body := srv.Do(t, "POST", path+"?dry_run=true", `{"to":"support-gold-v2"}`, core.HeaderReason, "clearer name")
	dsWant(t, "dry run", resp, body, http.StatusOK, `"change_set":{"id":0,`, `"warnings":[]`)
	ans := dsDecode[renameAnswer](t, body)
	if len(ans.Changes) != 2 || ans.Changes[0].ID != 0 || ans.Changes[1].ID != 0 {
		t.Fatalf("dry run changes: %s", body)
	}
	if _, err := srv.Store.GetDataset(context.Background(), "demo", "support-gold"); err != nil {
		t.Fatalf("the dry run renamed the dataset: %v", err)
	}

	resp, body = srv.Do(t, "POST", path, `{"to":"support-gold-v2"}`, core.HeaderReason, "clearer name")
	dsWant(t, "rename", resp, body, http.StatusOK, `"title":"Rename dataset support-gold to support-gold-v2"`, `"warnings":[]`)
	ans = dsDecode[renameAnswer](t, body)
	if ans.ChangeSet == nil || ans.ChangeSet.ID == 0 || len(ans.Changes) != 2 || ans.Changes[0].Kind != core.KindDataset ||
		ans.Changes[0].Name != "support-gold-v2" || ans.Changes[0].RenamedFrom != "support-gold" || ans.Changes[1].Kind != core.KindSuite {
		t.Fatalf("rename: %s", body)
	}
	var suite core.SuiteSpec
	specOf(t, srv, core.KindSuite, "support-suite", &suite)
	if suite.Dataset != "support-gold-v2" {
		t.Fatalf("suite after the dataset rename: %+v", suite)
	}
	// A dataset change cannot be reverted, so the set cannot be undone: a dataset rename is undone by renaming it back.
	resp, body = srv.Do(t, "POST", "/admin/v1/change-sets/"+strconv.FormatInt(ans.ChangeSet.ID, 10)+"/revert", "", core.HeaderReason, "undo")
	dsWant(t, "undo the rename's set", resp, body, http.StatusBadRequest, "cannot be undone")
	resp, body = srv.Do(t, "GET", "/admin/v1/eval/datasets/support-gold", "")
	dsWant(t, "the old dataset name", resp, body, http.StatusNotFound)
	resp, body = srv.Do(t, "GET", "/admin/v1/eval/datasets/support-gold-v2", "")
	dsWant(t, "the new dataset name", resp, body, http.StatusOK, `"operation":"support.reply"`)

	resp, body = srv.Do(t, "PUT", "/admin/v1/eval/datasets/support-silver", `{"operation":"support.reply"}`, core.HeaderReason, "test")
	dsWant(t, "dataset support-silver", resp, body, http.StatusOK)
	for _, tc := range []struct {
		name, body string
		status     int
		want       string
	}{
		{"ghost", `{"to":"x"}`, http.StatusNotFound, "dataset ghost does not exist"},
		{"support-gold-v2", `{"to":"Bad Name"}`, http.StatusBadRequest, `dataset name \"Bad Name\" must be`},
		{"support-gold-v2", `{"to":"support-gold-v2"}`, http.StatusBadRequest, "dataset support-gold-v2 is already named support-gold-v2"},
		{"support-gold-v2", `{"to":"support-silver"}`, http.StatusConflict, "dataset support-silver already exists"},
		{"support-gold-v2", `{"nope":1}`, http.StatusBadRequest, `"invalid"`},
	} {
		resp, body := srv.Do(t, "POST", "/admin/v1/eval/datasets/"+tc.name+"/rename", tc.body, core.HeaderReason, "x")
		dsWant(t, tc.name+" "+tc.body, resp, body, tc.status, tc.want)
	}

	// A labels dataset keeps its name, which is how its rubric finds it: every key is told so, the change key too,
	// rather than sent to find an admin key that would be refused as well.
	audit := core.Audit{Reason: "test", Actor: "label-queue", ActorKind: "system"}
	if _, _, err := srv.Store.CreateDataset(context.Background(), "demo",
		core.Dataset{Name: "labels.helpful", Kind: core.DatasetLabels, Rubric: "helpful"}, audit, false); err != nil {
		t.Fatal(err)
	}
	labels := "/admin/v1/eval/datasets/labels.helpful/rename"
	const keeps = "dataset labels.helpful holds the labelled examples of rubric helpful and keeps its name"
	resp, body = srv.Do(t, "POST", labels, `{"to":"old-labels"}`, core.HeaderReason, "x", "Authorization", "Bearer "+changeKey,
		core.HeaderOnBehalf, "OPS-1")
	dsWant(t, "labels with a change key", resp, body, http.StatusBadRequest, `"invalid"`, keeps)
	resp, body = srv.Do(t, "POST", labels, `{"to":"old-labels"}`, core.HeaderReason, "x")
	dsWant(t, "labels with an admin key", resp, body, http.StatusBadRequest, `"invalid"`, keeps)
	if _, err := srv.Store.GetDataset(context.Background(), "demo", "labels.helpful"); err != nil {
		t.Fatalf("the labels dataset after the refusals: %v", err)
	}

	// A change key renames a cases dataset; it needs X-Bobr-On-Behalf-Of, as every change key write does.
	resp, body = srv.Do(t, "POST", "/admin/v1/eval/datasets/support-silver/rename", `{"to":"support-bronze"}`, core.HeaderReason, "x",
		"Authorization", "Bearer "+changeKey)
	dsWant(t, "a change key with no on-behalf-of", resp, body, http.StatusBadRequest, core.HeaderOnBehalf)
	resp, body = srv.Do(t, "POST", "/admin/v1/eval/datasets/support-silver/rename", `{"to":"support-bronze"}`, core.HeaderReason, "x",
		"Authorization", "Bearer "+changeKey, core.HeaderOnBehalf, "OPS-1")
	dsWant(t, "a change key", resp, body, http.StatusOK, `"change_set":null`, `"on_behalf_of":"OPS-1"`)
	if !strings.Contains(string(body), `"renamed_from":"support-silver"`) {
		t.Fatalf("a change key's rename: %s", body)
	}
}
