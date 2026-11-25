// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// mappedJudgeX is the judge-x vendor spec of the mapped adapter's testdata at baseURL, its key in secret fake-j.
// broken reads resp.body.result in place of resp.body.results, which the recorded sample does not have.
func mappedJudgeX(t *testing.T, baseURL string, broken bool) string {
	t.Helper()
	raw, err := os.ReadFile("../adapter/mapped/testdata/judgex.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec core.VendorSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	spec.BaseURL, spec.KeyRef = baseURL, "fake-j"
	if broken {
		m := spec.Mapping[core.TypeEvaluation]
		m.Response = strings.ReplaceAll(m.Response, "resp.body.results", "resp.body.result")
		spec.Mapping[core.TypeEvaluation] = m
	}
	out, _ := json.Marshal(spec)
	return string(out)
}

// mappedSetup starts bobr and a fake vendor that demands key k-j, and registers vendor fake-j as judge-x with that
// key, model judge-x-1 (type evaluation, routed fake-j, 0.01 USD per vendor_unit), group leads and operation
// lead.greet on judge-x-1.
func mappedSetup(t *testing.T) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	srv, fv := servertest.Start(t), fakevendor.Start(t)
	fv.Key = "k-j"
	put(t, srv, "vendor", "fake-j", mappedJudgeX(t, fv.URL, false))
	srv.MustCLI(t, "vendor", "key", "set", "fake-j", "--value", "k-j")
	srv.MustCLI(t, "model", "add", "judge-x-1", "--type", "evaluation", "--tier", "fake-j")
	srv.MustCLI(t, "price", "set", "judge-x-1", "--per-unit", "0.01", "--unit-kind", "vendor_unit")
	srv.MustCLI(t, "group", "add", "leads")
	srv.MustCLI(t, "op", "add", "lead.greet", "--group", "leads", "--type", "evaluation", "--model", "judge-x-1")
	return srv, fv
}

// mappedVersion is vendor fake-j's stored version.
func mappedVersion(t *testing.T, srv *servertest.Server) int64 {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/objects/vendor/fake-j", "")
	var obj core.Object
	if err := json.Unmarshal(body, &obj); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("get fake-j: %d %v %s", resp.StatusCode, err, body)
	}
	return obj.Version
}

// mappedTestAnswer is the answer of the vendor test route.
type mappedTestAnswer struct {
	Vendor  string `json:"vendor"`
	Passed  bool   `json:"passed"`
	Samples []struct {
		Index   int    `json:"index"`
		Passed  bool   `json:"passed"`
		Error   string `json:"error"`
		Request struct {
			Subjects []struct {
				Ref string `json:"ref"`
			} `json:"subjects"`
		} `json:"request"`
	} `json:"samples"`
}

func mappedTest(t *testing.T, srv *servertest.Server, vendor, body string, header ...string) (int, mappedTestAnswer, string) {
	t.Helper()
	resp, raw := srv.Do(t, "POST", "/admin/v1/vendors/"+vendor+"/test", body, header...)
	var ans mappedTestAnswer
	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(raw, &ans); err != nil {
			t.Fatalf("%v: %s", err, raw)
		}
	}
	return resp.StatusCode, ans, string(raw)
}

func TestMappedEvaluateEndToEnd(t *testing.T) {
	srv, fv := mappedSetup(t)
	resp, body := srv.Do(t, "POST", "/v1/evaluations", `{
		"items": [{"id": "c1", "text": "Acme sells payroll software to mid-size firms."}, {"id": "c2", "text": "A corner bakery."}],
		"questions": [{"id": "b2b", "kind": "boolean", "instructions": "Does the company sell to businesses?"}]}`,
		core.HeaderOperation, "lead.greet")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-j" || resp.Header.Get(core.HeaderCost) != "0.02" {
		t.Fatalf("%d vendor %q cost %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), resp.Header.Get(core.HeaderCost), body)
	}
	var out struct {
		Verdicts []core.EvalVerdict `json:"verdicts"`
		Usage    core.Usage         `json:"usage"`
	}
	if err := json.Unmarshal(body, &out); err != nil || len(out.Verdicts) != 2 || out.Usage.Units != 2 {
		t.Fatalf("%v: %s", err, body)
	}
	for i, item := range []string{"c1", "c2"} {
		v := out.Verdicts[i]
		if v.Item != item || len(v.Answers) != 1 {
			t.Fatalf("verdict %d: %s", i, body)
		}
		if a := v.Answers[0]; a.Question != "b2b" || a.Boolean == nil || !*a.Boolean || a.Probability == nil || *a.Probability != 0.8 {
			t.Fatalf("answer for %s: %s", item, body)
		}
	}

	reqs := fv.Requests()
	if len(reqs) != 1 {
		t.Fatalf("the fake vendor got %d requests", len(reqs))
	}
	var sent struct {
		Subjects []map[string]string `json:"subjects"`
		Checks   []map[string]string `json:"checks"`
	}
	if r := reqs[0]; r.Path != "/score" || r.Header.Get("X-Judge-Key") != "k-j" || json.Unmarshal(r.Body, &sent) != nil ||
		len(sent.Subjects) != 2 || sent.Subjects[1]["ref"] != "c2" || len(sent.Checks) != 1 || sent.Checks[0]["name"] != "b2b" {
		t.Fatalf("the fake vendor got %s %v %s", r.Path, r.Header, r.Body)
	}
}

func TestMappedBrokenMappingRefused(t *testing.T) {
	srv, fv := mappedSetup(t)
	before := mappedVersion(t, srv)
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/vendor/fake-j", `{"spec":`+mappedJudgeX(t, fv.URL, true)+`}`,
		core.HeaderReason, "test")
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "mapping.evaluation.response") ||
		!strings.Contains(string(body), "sample 1") {
		t.Fatalf("broken mapping: %d %s", resp.StatusCode, body)
	}
	if after := mappedVersion(t, srv); after != before {
		t.Fatalf("version %d, want %d", after, before)
	}
}

func TestMappedVendorTestStored(t *testing.T) {
	srv, fv := mappedSetup(t)
	status, ans, raw := mappedTest(t, srv, "fake-j", `{"type": "evaluation"}`)
	if status != http.StatusOK || ans.Vendor != "fake-j" || !ans.Passed || len(ans.Samples) != 1 || ans.Samples[0].Index != 1 ||
		!ans.Samples[0].Passed || len(ans.Samples[0].Request.Subjects) != 1 || ans.Samples[0].Request.Subjects[0].Ref != "a" {
		t.Fatalf("%d %s", status, raw)
	}
	// An empty body runs every type's samples.
	if status, ans, raw := mappedTest(t, srv, "fake-j", ""); status != http.StatusOK || !ans.Passed || len(ans.Samples) != 1 {
		t.Fatalf("empty body: %d %s", status, raw)
	}

	out, errOut, code := srv.CLI(t, "vendor", "test", "fake-j", "--type", "evaluation", "--json")
	if code != 0 || !strings.Contains(out, `"passed": true`) {
		t.Fatalf("bobr vendor test: exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	out, _, code = srv.CLI(t, "vendor", "test", "fake-j", "--type", "evaluation")
	if code != 0 || !strings.Contains(out, "sample 1 (evaluation): passed") || !strings.Contains(out, "1 of 1 samples passed") {
		t.Fatalf("bobr vendor test: exit %d\n%s", code, out)
	}
	if n := len(fv.Requests()); n != 0 {
		t.Fatalf("the fake vendor got %d requests", n)
	}
}

func TestMappedVendorTestPostedSpec(t *testing.T) {
	srv, fv := mappedSetup(t)
	before := mappedVersion(t, srv)
	status, ans, raw := mappedTest(t, srv, "fake-j", `{"type": "evaluation", "spec": `+mappedJudgeX(t, fv.URL, true)+`}`)
	if status != http.StatusOK || ans.Passed || len(ans.Samples) != 1 || ans.Samples[0].Passed ||
		!strings.HasPrefix(ans.Samples[0].Error, "mapping.evaluation.response: sample 1: ") {
		t.Fatalf("%d %s", status, raw)
	}
	if after := mappedVersion(t, srv); after != before {
		t.Fatalf("version %d, want %d", after, before)
	}
	if n := len(fv.Requests()); n != 0 {
		t.Fatalf("the fake vendor got %d requests", n)
	}
}

func TestMappedVendorTestRefusals(t *testing.T) {
	srv, fv := mappedSetup(t)
	srv.MustCLI(t, "vendor", "add", "fake-a", "--adapter", "openai", "--base-url", fv.URL+"/v1")

	if status, _, raw := mappedTest(t, srv, "fake-a", `{}`); status != http.StatusBadRequest || !strings.Contains(raw, "uses adapter openai") {
		t.Errorf("openai vendor: %d %s", status, raw)
	}
	if status, _, raw := mappedTest(t, srv, "nope", `{}`); status != http.StatusNotFound || !strings.Contains(raw, `"not_found"`) {
		t.Errorf("no such vendor: %d %s", status, raw)
	}
	if status, _, raw := mappedTest(t, srv, "fake-j", `{"type": "chat"}`); status != http.StatusBadRequest ||
		!strings.Contains(raw, "vendor fake-j has no mapping for type chat") {
		t.Errorf("type chat: %d %s", status, raw)
	}
	if _, _, code := srv.CLI(t, "vendor", "test", "fake-j", "--type", "chat"); code != 5 {
		t.Errorf("bobr vendor test --type chat: exit %d, want 5", code)
	}
	reader, _ := rolesNewKey(t, srv, "reader", core.RoleRead)
	if status, _, raw := mappedTest(t, srv, "fake-j", `{}`, "Authorization", "Bearer "+reader); status != http.StatusForbidden {
		t.Errorf("read key: %d %s", status, raw)
	}
}
