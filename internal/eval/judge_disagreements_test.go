// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
)

// putLabelsBy writes the 34 labelled examples into labels.helpful as putLabels does, with people's choice for each
// source case from people.
func putLabelsBy(t *testing.T, ce *calEnv, people func(source string) string) {
	t.Helper()
	ctx := context.Background()
	st, project := ce.Srv.Store, ce.Srv.Project
	audit := core.Audit{Reason: "label helpful", Actor: "labeller-1@example.com", ActorKind: "user"}
	if _, _, err := st.CreateDataset(ctx, project, core.Dataset{Name: core.LabelsDataset("helpful"), Kind: core.DatasetLabels,
		Rubric: "helpful"}, audit, false); err != nil {
		t.Fatal(err)
	}
	var examples []core.Case
	for _, id := range calDevIDs(t) {
		n := strings.TrimPrefix(id, "c")
		c := evaltest.Case("x-"+id, "[q"+n+"] question "+n)
		c.Recorded = &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: calReply(id)}}}
		c.Expected, _ = json.Marshal([]core.CaseLabel{{Labeler: "labeller-1@example.com",
			Choices: map[string]string{"helpful": people(id)}, At: time.Now().UTC()}})
		c.Meta.SourceCase = id
		examples = append(examples, c)
	}
	if _, _, err := st.PutCases(ctx, ce.Keys(), project, core.LabelsDataset("helpful"), examples, audit, false); err != nil {
		t.Fatal(err)
	}
}

// validatesAs fails t unless body validates against the OpenAPI schema name.
func validatesAs(t *testing.T, doc *openapi3.T, name string, body []byte) {
	t.Helper()
	var x any
	if err := json.Unmarshal(body, &x); err != nil {
		t.Fatal(err)
	}
	if err := doc.Components.Schemas[name].Value.VisitJSON(x); err != nil {
		t.Errorf("%s does not validate against %s: %v", body, name, err)
	}
}

// TestJudgeDisagreements: the examples where judge helpful chose differently from people on its newest
// calibration - c14 on the dev side and, with people's choice turned for c04, c04 on the held-out side. Each answer
// validates against the OpenAPI schema.
func TestJudgeDisagreements(t *testing.T) {
	doc, err := openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	ce := newCalEnv(t, 10)
	path := "/admin/v1/eval/judges/helpful/disagreements"
	get := func(query string, auth ...string) (int, api.JudgeDisagreements, []byte) {
		t.Helper()
		resp, out := ce.Srv.Do(t, "GET", path+query, "", auth...)
		var d api.JudgeDisagreements
		if resp.StatusCode == http.StatusOK {
			if err := json.Unmarshal(out, &d); err != nil {
				t.Fatal(err)
			}
		}
		return resp.StatusCode, d, out
	}

	status, d, out := get("")
	if status != http.StatusOK || d.Judge != "helpful" || d.Version == 0 || d.CurrentVersion != d.Version || d.Run != "" ||
		d.CalibratedAt != nil || d.Compared != 0 || len(d.Examples) != 0 || !strings.Contains(string(out), `"examples":[]`) {
		t.Fatalf("before any calibration: %d %s", status, out)
	}
	validatesAs(t, doc, "JudgeDisagreements", out)

	putLabelsBy(t, ce, func(source string) string {
		if source == "c04" {
			return "no" // held out by the label split; the judge says yes to its GOOD reply
		}
		return calPeople(source)
	})
	cal := ce.calibrated(t).Calibration

	status, d, out = get("")
	if status != http.StatusOK || d.Run != cal.RunID || d.Version != cal.JudgeVersion || d.CalibratedAt == nil ||
		d.Compared != 33 || d.Agreed != 31 || d.Hidden != 0 || len(d.Examples) != 2 {
		t.Fatalf("an admin key: %d %s, want 33 compared, 31 agreed and two examples", status, out)
	}
	validatesAs(t, doc, "JudgeDisagreements", out)
	want := []api.Disagreement{
		{Case: "x-c04", Split: core.SplitHoldout, Criterion: "helpful", Input: "[q04] question 04", Answer: "GOOD reply",
			PeopleChoice: "no", JudgeChoice: "yes", Reason: "answers it"},
		{Case: "x-c14", Split: core.SplitDev, Criterion: "helpful", Input: "[q14] question 14", Answer: "GOOD reply",
			PeopleChoice: "no", JudgeChoice: "yes", Reason: "answers it"},
	}
	for i, w := range want {
		got := d.Examples[i]
		if got.Result == "" {
			t.Errorf("example %d has no result id", i)
		}
		got.Result = ""
		if got != w {
			t.Errorf("example %d: %+v, want %+v", i, got, w)
		}
	}

	if status, d, out = get("?limit=1"); status != http.StatusOK || len(d.Examples) != 1 || d.Examples[0].Case != "x-c04" ||
		d.Compared != 33 || d.Agreed != 31 {
		t.Errorf("limit 1: %d %s, want the first example and the same counts", status, out)
	}
	if status, _, out = get("?limit=201"); status != http.StatusBadRequest || !strings.Contains(string(out), "limit must be 1 to 200") {
		t.Errorf("limit 201: %d %s, want 400", status, out)
	}

	var created struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(ce.Srv.MustCLI(t, "key", "create", "disagree-change", "--role", "change", "--json")), &created); err != nil {
		t.Fatal(err)
	}
	status, d, out = get("", "Authorization", "Bearer "+created.Key)
	if status != http.StatusOK || len(d.Examples) != 1 || d.Examples[0].Case != "x-c14" || d.Hidden != 1 ||
		d.Compared != 33 || d.Agreed != 31 {
		t.Errorf("a change key: %d %s, want the dev example only and one hidden", status, out)
	}

	if code, out := ce.do(t, "GET", "/admin/v1/eval/judges/nobody/disagreements", ""); code != http.StatusNotFound {
		t.Errorf("a missing judge: %d %s, want 404", code, out)
	}

	printedOut := ce.Srv.MustCLI(t, "judge", "disagreements", "helpful")
	for _, line := range []string{"agreed with people on 31 of 33 compared (calibration run " + cal.RunID + ")",
		"x-c14 (criterion helpful, dev): people no, judge yes", "  asked: [q14] question 14", "  judge's reason: answers it"} {
		if !strings.Contains(printedOut, line) {
			t.Errorf("bobr judge disagreements printed\n%s\nwant a line holding %q", printedOut, line)
		}
	}
}

// TestJudgeDisagreementsAfterANewJudgeVersion: a new version of the judge has no calibration, so the route reads
// the newest calibration of an earlier version and names the version it measured beside the current one, and bobr
// judge disagreements says the list comes from the older version; a calibration of the new version then takes over. Each example's result is the calibration run's result of its case. Reading changes
// nothing: the calibration answer bobr judge status prints stays the same, and no judge_status row is written.
func TestJudgeDisagreementsAfterANewJudgeVersion(t *testing.T) {
	ce := newCalEnv(t, 10)
	ce.putLabels(t)
	v1 := ce.calibrated(t).Calibration

	j := helpfulJudge()
	j.MaxTokens = 500
	ce.Put(t, core.KindJudge, "helpful", j)
	calibrationPath, path := "/admin/v1/eval/judges/helpful/calibration", "/admin/v1/eval/judges/helpful/disagreements"
	code, before := ce.do(t, "GET", calibrationPath, "")
	var status api.CalibrationAnswer
	if code != http.StatusOK || json.Unmarshal(before, &status) != nil || status.Version <= v1.JudgeVersion || status.Calibration != nil {
		t.Fatalf("calibration after a new judge version: %d %s, want a newer version with no calibration", code, before)
	}
	rows := len(ce.statusRows(t))

	code, out := ce.do(t, "GET", path, "")
	var d api.JudgeDisagreements
	if code != http.StatusOK || json.Unmarshal(out, &d) != nil || d.Version != v1.JudgeVersion || d.CurrentVersion != status.Version ||
		d.Run != v1.RunID || d.CalibratedAt == nil || d.Compared != 33 || d.Agreed != 32 || d.Hidden != 0 || len(d.Examples) != 1 ||
		d.Examples[0].Case != "x-c14" {
		t.Fatalf("disagreements after a new judge version: %d %s, want v%d's calibration with x-c14", code, out, v1.JudgeVersion)
	}
	code, res := ce.do(t, "GET", "/admin/v1/eval/runs/"+d.Run+"/results/"+d.Examples[0].Case, "")
	var explained struct {
		Results []core.EvalResult `json:"results"`
	}
	if code != http.StatusOK || json.Unmarshal(res, &explained) != nil || len(explained.Results) != 1 ||
		explained.Results[0].ID != d.Examples[0].Result {
		t.Errorf("the result of x-c14 in run %s: %d %s, want result %s", d.Run, code, res, d.Examples[0].Result)
	}
	printedOut := ce.Srv.MustCLI(t, "judge", "disagreements", "helpful")
	if want := fmt.Sprintf("judge helpful v%d agreed with people on 32 of 33 compared (calibration run %s)\n"+
		"these are from v%d, its newest calibration: v%d, its current version, has not been calibrated yet\n",
		v1.JudgeVersion, v1.RunID, v1.JudgeVersion, status.Version); !strings.HasPrefix(printedOut, want) {
		t.Errorf("bobr judge disagreements printed\n%s\nwant it to start with %q", printedOut, want)
	}

	if code, after := ce.do(t, "GET", calibrationPath, ""); code != http.StatusOK || !bytes.Equal(after, before) {
		t.Errorf("the calibration answer after reading disagreements: %d %s, want it unchanged:\n%s", code, after, before)
	}
	if n := len(ce.statusRows(t)); n != rows {
		t.Errorf("%d judge_status rows after reading disagreements, want %d", n, rows)
	}

	v2 := ce.calibrated(t).Calibration
	code, out = ce.do(t, "GET", path, "")
	d = api.JudgeDisagreements{}
	if code != http.StatusOK || json.Unmarshal(out, &d) != nil || d.Version != v2.JudgeVersion || d.Version != status.Version ||
		d.CurrentVersion != status.Version || d.Run != v2.RunID || d.Compared != 33 || d.Agreed != 32 || len(d.Examples) != 1 {
		t.Errorf("disagreements after calibrating v%d: %d %s, want its own calibration", status.Version, code, out)
	}
}

// TestJudgeDisagreementsLeaveOutAnExpiredReason: a result past its output expiry shows no judge's reason, as the
// run's result page shows none, even before the hourly expire loop deletes it; a result not yet expired keeps it.
func TestJudgeDisagreementsLeaveOutAnExpiredReason(t *testing.T) {
	ce := newCalEnv(t, 10)
	putLabelsBy(t, ce, func(source string) string {
		if source == "c04" {
			return "no"
		}
		return calPeople(source)
	})
	cal := ce.calibrated(t).Calibration
	if _, err := ce.Srv.Store.Pool().Exec(context.Background(), `UPDATE eval_results SET output_expires_at = now() - interval '1 hour'
		WHERE run_id = $1 AND case_id = 'x-c14'`, cal.RunID); err != nil {
		t.Fatal(err)
	}
	code, out := ce.do(t, "GET", "/admin/v1/eval/judges/helpful/disagreements", "")
	var d api.JudgeDisagreements
	if code != http.StatusOK || json.Unmarshal(out, &d) != nil || len(d.Examples) != 2 {
		t.Fatalf("disagreements: %d %s, want two examples", code, out)
	}
	if got := d.Examples[0]; got.Case != "x-c04" || got.Reason != "answers it" {
		t.Errorf("x-c04, not expired: %+v, want the judge's reason", got)
	}
	if got := d.Examples[1]; got.Case != "x-c14" || got.Reason != "" || got.JudgeChoice != "yes" || got.Answer != "GOOD reply" {
		t.Errorf("x-c14, past its expiry: %+v, want its choices and answer with no reason", got)
	}
	if printedOut := ce.Srv.MustCLI(t, "judge", "disagreements", "helpful"); strings.Count(printedOut, "judge's reason:") != 1 {
		t.Errorf("bobr judge disagreements printed\n%s\nwant one reason line, for x-c04", printedOut)
	}
}

// TestJudgeDisagreementsAfterADemotion: a judge at gate whose model gets a new version is demoted by the demote
// loop to an advisory copy of its calibration with no run. The copy is the version's newest calibration, but the
// list stays that of the calibration run it copied: the route answers it, bobr judge disagreements prints it, and
// the overview's calibrated_at and run are that calibration's, not the copy's.
func TestJudgeDisagreementsAfterADemotion(t *testing.T) {
	de := newDriftEnv(t)
	de.Model(t, "judge-1", 3, 7, core.Capabilities{JSONSchema: true}) // a price change: version 2
	de.demote(t)
	copied := de.wantDemotion(t, "model judge-1 changed")
	if !copied.CreatedAt.After(de.first.CreatedAt) {
		t.Fatalf("the demotion's copy at %s, want it after the gate calibration at %s", copied.CreatedAt, de.first.CreatedAt)
	}

	code, out := de.do(t, "GET", "/admin/v1/eval/judges/helpful/disagreements", "")
	var d api.JudgeDisagreements
	if code != http.StatusOK || json.Unmarshal(out, &d) != nil || d.Run != de.first.RunID || d.Version != de.first.JudgeVersion ||
		d.CurrentVersion != d.Version || d.CalibratedAt == nil || !d.CalibratedAt.Equal(de.first.CreatedAt) ||
		d.Compared != 33 || d.Agreed != 32 || len(d.Examples) != 1 || d.Examples[0].Case != "x-c14" {
		t.Fatalf("disagreements after the demotion: %d %s, want the gate calibration's run %s with x-c14", code, out, de.first.RunID)
	}

	printedOut := de.Srv.MustCLI(t, "judge", "disagreements", "helpful")
	for _, line := range []string{
		fmt.Sprintf("judge helpful v%d agreed with people on 32 of 33 compared (calibration run %s)\n", d.Version, de.first.RunID),
		"x-c14 (criterion helpful, dev): people no, judge yes\n", "  judge's reason: answers it\n"} {
		if !strings.Contains(printedOut, line) {
			t.Errorf("bobr judge disagreements printed\n%s\nwant a line %q", printedOut, line)
		}
	}
	if strings.Contains(printedOut, "no calibration yet") || strings.Contains(printedOut, "these are from") {
		t.Errorf("bobr judge disagreements printed\n%s\nwant the list of the judge's own version, never \"no calibration yet\"", printedOut)
	}

	tr := de.overview(t, "helpful").Trust
	if tr.Counts || tr.Status != core.JudgeAdvisory || tr.Reason != "model judge-1 changed" || tr.Run != de.first.RunID ||
		tr.CalibratedAt == nil || !tr.CalibratedAt.Equal(de.first.CreatedAt) || tr.Labels != 19 || tr.ToGo != 0 {
		t.Errorf("the overview after the demotion: %+v, want advisory with the calibration run %s and its time %s, not the copy's %s",
			tr, de.first.RunID, de.first.CreatedAt, copied.CreatedAt)
	}
}

// TestJudgeDisagreementsAfterADemotionAndANewJudgeVersion: a judge demoted after its model changed and then given a
// new version reads the list of the calibration run the demotion copied, passing over the copy, as an older
// version's: bobr judge disagreements says the current version has not been calibrated yet, and the new version's
// overview counts the held-out labels people gave toward to_go, with calibrating as the next step.
func TestJudgeDisagreementsAfterADemotionAndANewJudgeVersion(t *testing.T) {
	de := newDriftEnv(t)
	de.Model(t, "judge-1", 3, 7, core.Capabilities{JSONSchema: true})
	de.demote(t)
	de.wantDemotion(t, "model judge-1 changed")
	j := helpfulJudge()
	j.MaxTokens = 500
	de.Put(t, core.KindJudge, "helpful", j)

	code, out := de.do(t, "GET", "/admin/v1/eval/judges/helpful/disagreements", "")
	var d api.JudgeDisagreements
	if code != http.StatusOK || json.Unmarshal(out, &d) != nil || d.Run != de.first.RunID || d.Version != de.first.JudgeVersion ||
		d.CurrentVersion <= d.Version || d.CalibratedAt == nil || !d.CalibratedAt.Equal(de.first.CreatedAt) ||
		d.Compared != 33 || d.Agreed != 32 || len(d.Examples) != 1 || d.Examples[0].Case != "x-c14" {
		t.Fatalf("disagreements after a demotion and a new judge version: %d %s, want v%d's calibration run %s",
			code, out, de.first.JudgeVersion, de.first.RunID)
	}
	printedOut := de.Srv.MustCLI(t, "judge", "disagreements", "helpful")
	if want := fmt.Sprintf("judge helpful v%d agreed with people on 32 of 33 compared (calibration run %s)\n"+
		"these are from v%d, its newest calibration: v%d, its current version, has not been calibrated yet\n",
		d.Version, de.first.RunID, d.Version, d.CurrentVersion); !strings.HasPrefix(printedOut, want) {
		t.Errorf("bobr judge disagreements printed\n%s\nwant it to start with %q", printedOut, want)
	}

	if tr := de.overview(t, "helpful").Trust; tr.Status != core.JudgeUncalibrated || tr.CalibratedAt != nil || tr.Run != "" ||
		tr.Labels != 19 || tr.ToGo != 0 {
		t.Errorf("the new version's overview: %+v, want uncalibrated with 19 held-out labels, none to go and no calibration", tr)
	}
	if out := de.Srv.MustCLI(t, "judge", "show", "helpful"); !strings.Contains(out, "next: it has enough labels to calibrate: bobr judge calibrate helpful\n") {
		t.Errorf("bobr judge show of the new version printed\n%s\nwant calibrating as the next step", out)
	}
}

// TestJudgeDisagreementsAfterARename: after judge helpful is renamed to kind-judge, its page still lists where it
// disagreed with people, from the calibration run that copied it as helpful.
func TestJudgeDisagreementsAfterARename(t *testing.T) {
	ce := newCalEnv(t, 10)
	ce.putLabels(t)
	v1 := ce.calibrated(t).Calibration
	ctx, st, project := context.Background(), ce.Srv.Store, ce.Srv.Project
	judge, err := st.GetObject(ctx, project, core.KindJudge, "helpful")
	if err != nil {
		t.Fatal(err)
	}
	suite, err := st.GetObject(ctx, project, core.KindSuite, "judged")
	if err != nil {
		t.Fatal(err)
	}
	put := func(kind core.Kind, name, from string, spec json.RawMessage) core.PutObject {
		return core.PutObject{Project: project, Kind: kind, Name: name, RenameFrom: from, Spec: spec, Reason: "test", Actor: "admin", ActorKind: "key"}
	}
	renamed := json.RawMessage(strings.Replace(string(suite.Spec), `"judge":"helpful"`, `"judge":"kind-judge"`, 1))
	if string(renamed) == string(suite.Spec) {
		t.Fatalf("suite judged names no judge helpful: %s", suite.Spec)
	}
	if _, _, err := st.PutMany(ctx, []core.PutObject{put(core.KindJudge, "kind-judge", "helpful", judge.Spec),
		put(core.KindSuite, "judged", "", renamed)}); err != nil {
		t.Fatalf("rename judge: %v", err)
	}
	code, out := ce.do(t, "GET", "/admin/v1/eval/judges/kind-judge/disagreements", "")
	var d api.JudgeDisagreements
	if code != http.StatusOK || json.Unmarshal(out, &d) != nil || d.Run != v1.RunID || d.Compared != 33 || d.Agreed != 32 ||
		len(d.Examples) != 1 || d.Examples[0].Case != "x-c14" {
		t.Fatalf("disagreements after a rename: %d %s, want run %s's x-c14", code, out, v1.RunID)
	}
}
