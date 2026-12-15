// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"context"
	"encoding/json"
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
	if status != http.StatusOK || d.Judge != "helpful" || d.Version == 0 || d.Run != "" || d.Compared != 0 ||
		len(d.Examples) != 0 || !strings.Contains(string(out), `"examples":[]`) {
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
