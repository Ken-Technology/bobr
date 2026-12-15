// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestGetRunDetailKeepsRunFields: GET /admin/v1/eval/runs/{id} answers every field of the run at the top level with
// the value the run has, and nothing else beside tested and verdicts; the answer validates against EvalRunDetail.
func TestGetRunDetailKeepsRunFields(t *testing.T) {
	e := rtEnv(t, 2)
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})
	resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID, "")
	dsWant(t, "get", resp, body, http.StatusOK)

	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	asRun, err := json.Marshal(dsDecode[core.EvalRun](t, body))
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]any
	if err := json.Unmarshal(asRun, &want); err != nil {
		t.Fatal(err)
	}
	for k, v := range want {
		if !reflect.DeepEqual(got[k], v) {
			t.Errorf("%s: answered %v, the run has %v", k, got[k], v)
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok && k != "tested" && k != "verdicts" {
			t.Errorf("the answer has %s, which is neither a run field nor tested or verdicts", k)
		}
	}

	doc, err := openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var x any
	if err := json.Unmarshal(body, &x); err != nil {
		t.Fatal(err)
	}
	if err := doc.Components.Schemas["EvalRunDetail"].Value.VisitJSON(x); err != nil {
		t.Errorf("the answer does not validate against EvalRunDetail: %v", err)
	}
}
