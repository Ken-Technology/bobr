// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/base"
	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// evalRouteBody is /tmp/eval.json of the acceptance steps: items c1 and c2, questions b2b (boolean), size
// (choice of small, mid, large) and intent (score of low, medium, high).
const evalRouteBody = `{
	"items": [
		{"id": "c1", "text": "Acme sells payroll software to mid-size firms."},
		{"id": "c2", "json": {"name": "Bob's Bakery", "founded": 1998}}
	],
	"questions": [
		{"id": "b2b", "kind": "boolean", "instructions": "Does the company sell to businesses?"},
		{"id": "size", "kind": "choice", "instructions": "Company size", "options": ["small", "mid", "large"]},
		{"id": "intent", "kind": "score", "instructions": "Buying intent", "levels": ["low", "medium", "high"], "criteria": "high means an open project"}
	],
	"context": "Judge each company as a lead.",
	"extra": {}
}`

// evalRouteAbstain answers c1's b2b abstained, the rest as the fake's defaults, with usage units.
func evalRouteAbstain(units string) string {
	return `{"verdicts":[
		{"item":"c1","answers":[
			{"question":"b2b","kind":"boolean","abstained":true},
			{"question":"size","kind":"choice","choice":"small","confidence":0.7},
			{"question":"intent","kind":"score","score":1,"level":"medium"}]},
		{"item":"c2","answers":[
			{"question":"b2b","kind":"boolean","boolean":true,"probability":0.9},
			{"question":"size","kind":"choice","choice":"small","confidence":0.7},
			{"question":"intent","kind":"score","score":1,"level":"medium"}]}],
		"usage":{"units":` + units + `,"unit_kind":"vendor_unit"}}`
}

// evalRouteSetup runs acceptance step 1 through the CLI, each command required to exit 0: wire vendors fake-w1
// (key k-w1, which it demands) and fake-w2; model judge-1 (type evaluation, routed fake-w1 then fake-w2, at
// 0.00002 USD per vendor_unit); group leads; operation lead.fit on judge-1.
func evalRouteSetup(t *testing.T, tweaks ...func(*api.Parts)) (*servertest.Server, *fakevendor.Vendor, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t, tweaks...)
	w1, w2 := fakevendor.Start(t), fakevendor.Start(t)
	srv.MustCLI(t, "vendor", "add", "fake-w1", "--adapter", "wire", "--base-url", w1.URL+"/wire")
	srv.MustCLI(t, "vendor", "key", "set", "fake-w1", "--value", "k-w1")
	w1.Key = "k-w1"
	srv.MustCLI(t, "vendor", "add", "fake-w2", "--adapter", "wire", "--base-url", w2.URL+"/wire")
	srv.MustCLI(t, "model", "add", "judge-1", "--type", "evaluation", "--tier", "fake-w1", "--tier", "fake-w2")
	srv.MustCLI(t, "price", "set", "judge-1", "--per-unit", "0.00002", "--unit-kind", "vendor_unit")
	srv.MustCLI(t, "group", "add", "leads")
	srv.MustCLI(t, "op", "add", "lead.fit", "--group", "leads", "--type", "evaluation", "--model", "judge-1")
	return srv, w1, w2
}

// evalRouteCall posts body to /v1/evaluations on operation op.
func evalRouteCall(t *testing.T, srv *servertest.Server, op, body string) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, "POST", "/v1/evaluations", body, core.HeaderOperation, op)
}

type evalRouteAnswer struct {
	ID       string             `json:"id"`
	Verdicts []core.EvalVerdict `json:"verdicts"`
	Usage    map[string]any     `json:"usage"`
}

// evalRouteCapture reads a call's capture: the status and, on 200, the request and the answer.
func evalRouteCapture(t *testing.T, srv *servertest.Server, callID string) (int, string, string) {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/calls/"+callID+"/capture", "")
	var c struct {
		Request  string `json:"request"`
		Response string `json:"response"`
	}
	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(body, &c); err != nil {
			t.Fatalf("%v: %s", err, body)
		}
	}
	return resp.StatusCode, c.Request, c.Response
}

func TestEvalRoute(t *testing.T) {
	srv, w1, w2 := evalRouteSetup(t)

	// Step 1: judge-1 has type evaluation and unit kind vendor_unit.
	resp, body := srv.Do(t, "GET", "/admin/v1/objects/model/judge-1", "")
	var model struct {
		Spec core.ModelSpec `json:"spec"`
	}
	if err := json.Unmarshal(body, &model); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("model judge-1: %d %v %s", resp.StatusCode, err, body)
	}
	if ts := model.Spec.Types; len(ts) != 1 || ts[0] != core.TypeEvaluation || model.Spec.Price.UnitKind != core.UnitVendorUnit {
		t.Fatalf("model judge-1: %s", body)
	}

	// Step 2: fake-w1 answers; 100 units x 6 pairs at 0.00002 USD.
	resp, body = evalRouteCall(t, srv, "lead.fit", evalRouteBody)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-w1" || resp.Header.Get(core.HeaderCost) != "0.012" ||
		resp.Header.Get(core.HeaderModel) != "judge-1" || resp.Header.Get(core.HeaderFellBack) == "true" {
		t.Fatalf("step 2: %d vendor %q cost %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), resp.Header.Get(core.HeaderCost), body)
	}
	var out evalRouteAnswer
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	callID := resp.Header.Get(core.HeaderCallID)
	if out.ID != callID || len(out.Verdicts) != 2 || out.Verdicts[0].Item != "c1" || out.Verdicts[1].Item != "c2" ||
		out.Usage["units"] != float64(600) || out.Usage["unit_kind"] != "vendor_unit" {
		t.Fatalf("step 2 answer: %s", body)
	}
	if _, ok := out.Usage["raw"]; ok {
		t.Fatalf("usage.raw answered: %s", body)
	}
	a := out.Verdicts[0].Answers
	if len(a) != 3 || len(out.Verdicts[1].Answers) != 3 ||
		a[0].Question != "b2b" || a[0].Boolean == nil || !*a[0].Boolean || *a[0].Probability != 0.9 ||
		a[1].Question != "size" || a[1].Choice != "small" || *a[1].Confidence != 0.7 ||
		a[2].Question != "intent" || *a[2].Score != 1 || a[2].Level != "medium" {
		t.Fatalf("step 2 answers for c1: %s", body)
	}
	rows := embedAttempts(t, srv, callID)
	if len(rows) != 1 {
		t.Fatalf("step 2 rows %+v", rows)
	}
	if r := rows[0]; r.Type != core.TypeEvaluation || r.Status != "ok" || r.Usage.Units != 600 || r.Usage.UnitKind != core.UnitVendorUnit ||
		r.CostUSD != 0.012 || r.CostSource != core.CostPriceTable || !r.HasCapture || r.Operation != "lead.fit" {
		t.Fatalf("step 2 row %+v", r)
	}
	if got := w1.Requests(); len(got) != 1 || got[0].Path != "/wire/evaluate" || got[0].Header.Get("Authorization") != "Bearer k-w1" {
		t.Fatalf("fake-w1 got %+v", got)
	}
	status, capReq, capResp := evalRouteCapture(t, srv, callID)
	if status != http.StatusOK || !strings.Contains(capReq, "Acme") || !strings.Contains(capReq, "Buying intent") ||
		!strings.Contains(capResp, `"verdicts"`) || !strings.Contains(capResp, `"intent"`) || strings.Contains(capResp, callID) {
		t.Fatalf("step 2 capture %d:\n%s\n%s", status, capReq, capResp)
	}

	// Step 4: fake-w1 answers c1 with no answers, billing 50 units: bad_output, and fake-w2 answers.
	w1.Script(fakevendor.Reply{Body: `{"verdicts":[{"item":"c1","answers":[]}],"usage":{"units":50,"unit_kind":"vendor_unit"}}`})
	resp, body = evalRouteCall(t, srv, "lead.fit", evalRouteBody)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-w2" || resp.Header.Get(core.HeaderFellBack) != "true" {
		t.Fatalf("step 4: %d vendor %q fell back %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), resp.Header.Get(core.HeaderFellBack), body)
	}
	rows = embedAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 2 {
		t.Fatalf("step 4 rows %+v", rows)
	}
	if r := rows[0]; r.Vendor != "fake-w1" || r.Status != "error" || r.ErrorKind != core.ErrBadOutput || r.Usage.Units != 50 ||
		r.CostUSD != 0.001 || r.CostSource != core.CostPriceTable || !strings.Contains(r.ErrorMessage, "item 1 question 1 has no answer") {
		t.Fatalf("step 4 fake-w1 row %+v", r)
	}
	if r := rows[1]; r.Vendor != "fake-w2" || r.Status != "ok" || r.CostUSD != 0.012 {
		t.Fatalf("step 4 fake-w2 row %+v", r)
	}

	// Step 5: both vendors abstain on c1, which the request does not allow: 502 bad_output, two failed rows.
	w1.Script(fakevendor.Reply{Body: evalRouteAbstain("600")})
	w2.Script(fakevendor.Reply{Body: evalRouteAbstain("600")})
	resp, body = evalRouteCall(t, srv, "lead.fit", evalRouteBody)
	wantError(t, resp, body, http.StatusBadGateway, "vendor_error", "")
	if kind := at(decode(t, body), "error", "kind"); kind != "bad_output" {
		t.Fatalf("step 5 kind %v: %s", kind, body)
	}
	rows = embedAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 2 || rows[0].ErrorKind != core.ErrBadOutput || rows[1].ErrorKind != core.ErrBadOutput ||
		rows[0].Vendor != "fake-w1" || rows[1].Vendor != "fake-w2" || rows[1].CostUSD != 0.012 {
		t.Fatalf("step 5 rows %+v", rows)
	}
	// With allow_abstain: fake-w1's answer passes.
	w1.Script(fakevendor.Reply{Body: evalRouteAbstain("600")})
	resp, body = evalRouteCall(t, srv, "lead.fit", strings.Replace(evalRouteBody, `"extra": {}`, `"extra": {}, "allow_abstain": true`, 1))
	out = evalRouteAnswer{}
	if err := json.Unmarshal(body, &out); err != nil || resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-w1" ||
		!out.Verdicts[0].Answers[0].Abstained || out.Verdicts[0].Answers[0].Boolean != nil {
		t.Fatalf("step 5 with allow_abstain: %d %s", resp.StatusCode, body)
	}

	// An answer that passes the check but is split, out of order and carries other kinds' fields: the caller
	// gets one verdict per item in request order, answers in question order, each with its own kind's fields.
	w1.Script(fakevendor.Reply{Body: `{"verdicts":[
		{"item":"c2","answers":[{"question":"intent","kind":"score","score":1,"level":"medium","boolean":false}]},
		{"item":"c1","answers":[{"question":"size","kind":"choice","choice":"mid","confidence":0.8,"probability":9,"score":99,"boolean":false,"reason":"mid-size firms"}]},
		{"item":"c2","answers":[{"question":"size","kind":"choice","choice":"small"},{"question":"b2b","kind":"boolean","boolean":true,"probability":0.9}]},
		{"item":"c1","answers":[{"question":"intent","kind":"score","score":2,"level":"high","choice":"zzz"},
			{"question":"b2b","kind":"boolean","boolean":false,"probability":0.2,"confidence":7,"probabilities":{"zzz":42}}]}],
		"usage":{"units":600,"unit_kind":"vendor_unit"}}`})
	resp, body = evalRouteCall(t, srv, "lead.fit", evalRouteBody)
	var shaped struct {
		Verdicts json.RawMessage `json:"verdicts"`
	}
	if err := json.Unmarshal(body, &shaped); err != nil || resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-w1" {
		t.Fatalf("reshaped answer: %d %v %s", resp.StatusCode, err, body)
	}
	var gotVerdicts any
	_ = json.Unmarshal(shaped.Verdicts, &gotVerdicts)
	if !sameJSON(t, gotVerdicts, `[
		{"item":"c1","answers":[
			{"question":"b2b","kind":"boolean","boolean":false,"probability":0.2},
			{"question":"size","kind":"choice","choice":"mid","confidence":0.8,"reason":"mid-size firms"},
			{"question":"intent","kind":"score","score":2,"level":"high"}]},
		{"item":"c2","answers":[
			{"question":"b2b","kind":"boolean","boolean":true,"probability":0.9},
			{"question":"size","kind":"choice","choice":"small"},
			{"question":"intent","kind":"score","score":1,"level":"medium"}]}]`) {
		t.Fatalf("reshaped verdicts: %s", shaped.Verdicts)
	}
	if _, _, capResp := evalRouteCapture(t, srv, resp.Header.Get(core.HeaderCallID)); strings.Contains(capResp, "zzz") ||
		!strings.Contains(capResp, "mid-size firms") {
		t.Fatalf("reshaped capture: %s", capResp)
	}

	// A body over the limits: 400 invalid and one refused evaluation row.
	var many []string
	for i := range 101 {
		many = append(many, fmt.Sprintf(`{"id":"i%d","text":"t"}`, i))
	}
	resp, body = evalRouteCall(t, srv, "lead.fit", `{"items":[`+strings.Join(many, ",")+`],"questions":[{"id":"q","kind":"boolean","instructions":"?"}]}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "items must hold 1 to 100 items")
	rows = embedAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 1 || rows[0].Type != core.TypeEvaluation || rows[0].Status != "refused" || rows[0].ErrorKind != core.ErrBadRequest {
		t.Fatalf("refused rows %+v", rows)
	}
	// An unknown field and a bad question are refused the same way.
	resp, body = evalRouteCall(t, srv, "lead.fit", strings.Replace(evalRouteBody, `"extra": {}`, `"extra": {}, "temperature": 0`, 1))
	wantError(t, resp, body, http.StatusBadRequest, "invalid", `the body is not an evaluation request: json: unknown field "temperature"`)
	resp, body = evalRouteCall(t, srv, "lead.fit", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "the body is not an evaluation request: the body is empty")
	resp, body = evalRouteCall(t, srv, "lead.fit", strings.Replace(evalRouteBody, `"kind": "choice"`, `"kind": "rating"`, 1))
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "questions[1].kind must be boolean, choice or score")

	// An item with two images: the capture holds a descriptor for each, never the bytes or the URL's path or query.
	png := "iVBORw0KGgo="
	resp, body = evalRouteCall(t, srv, "lead.fit", strings.Replace(evalRouteBody,
		`{"id": "c1", "text": "Acme sells payroll software to mid-size firms."}`,
		`{"id": "c1", "parts": [{"type": "text", "text": "Acme logo"},
			{"type": "image", "image_url": "data:image/png;base64,`+png+`"},
			{"type": "image", "image_url": "https://example.com/a.png?sig=s3cret"}]}`, 1))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("images: %d %s", resp.StatusCode, body)
	}
	status, capReq, capResp = evalRouteCapture(t, srv, resp.Header.Get(core.HeaderCallID))
	sum := sha256.Sum256([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	var captured struct {
		Items []core.EvalItem      `json:"items"`
		Media []core.CapturedMedia `json:"media"`
	}
	if err := json.Unmarshal([]byte(capReq), &captured); err != nil || status != http.StatusOK {
		t.Fatalf("images capture %d %v: %s", status, err, capReq)
	}
	wantMedia := []core.CapturedMedia{{Role: "input", MIME: "image/png", Size: 8, SHA256: hex.EncodeToString(sum[:])}, {Role: "input", Host: "example.com"}}
	if len(captured.Media) != 2 || captured.Media[0] != wantMedia[0] || captured.Media[1] != wantMedia[1] ||
		len(captured.Items[0].Parts) != 1 || captured.Items[0].Parts[0].Text != "Acme logo" {
		t.Fatalf("images capture request: %s", capReq)
	}
	for _, s := range []string{"iVBORw0KGgo", "s3cret", "a.png"} {
		if strings.Contains(capReq+capResp, s) {
			t.Fatalf("the capture holds %q:\n%s\n%s", s, capReq, capResp)
		}
	}
	if got := w1.Requests(); !strings.Contains(string(got[len(got)-1].Body), png) {
		t.Fatalf("the vendor did not get the image: %s", got[len(got)-1].Body)
	}

	// A sensitive operation: answered, never captured.
	srv.MustCLI(t, "op", "add", "lead.private", "--group", "leads", "--type", "evaluation", "--model", "judge-1", "--sensitive")
	resp, body = evalRouteCall(t, srv, "lead.private", evalRouteBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("sensitive: %d %s", resp.StatusCode, body)
	}
	rows = embedAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 1 || rows[0].HasCapture || !rows[0].Sensitive {
		t.Fatalf("sensitive rows %+v", rows)
	}
	if status, _, _ := evalRouteCapture(t, srv, resp.Header.Get(core.HeaderCallID)); status != http.StatusNotFound {
		t.Fatalf("sensitive capture: %d", status)
	}
}

// A price marked included costs 0 as subscription: the row keeps its units and is not unpriced.
func TestEvalRouteIncludedPrice(t *testing.T) {
	srv, _, _ := evalRouteSetup(t)
	srv.MustCLI(t, "price", "set", "judge-1", "--clear", "--included", "--unit-kind", "vendor_unit", "--unit-name", "billable_tokens")
	resp, body := evalRouteCall(t, srv, "lead.fit", evalRouteBody)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-w1" {
		t.Fatalf("%d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	rows := embedAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 1 || rows[0].CostUSD != 0 || rows[0].CostSource != core.CostSubscription || rows[0].Usage.Units != 600 {
		t.Fatalf("rows %+v", rows)
	}
}

// An included price costs 0 as subscription whatever the usage: an answered call whose vendor reports no usage is
// still priced, so it never counts in unpriced_calls. A money rule.
func TestEvalRouteIncludedPriceNoUsage(t *testing.T) {
	srv, w1, _ := evalRouteSetup(t)
	srv.MustCLI(t, "price", "set", "judge-1", "--clear", "--included", "--unit-kind", "vendor_unit", "--unit-name", "billable_tokens")
	answers := `[{"question":"b2b","kind":"boolean","boolean":true,"probability":0.9},
		{"question":"size","kind":"choice","choice":"small","confidence":0.7},
		{"question":"intent","kind":"score","score":1,"level":"medium"}]`
	w1.Script(fakevendor.Reply{Body: `{"verdicts":[{"item":"c1","answers":` + answers + `},{"item":"c2","answers":` + answers + `}]}`})
	resp, body := evalRouteCall(t, srv, "lead.fit", evalRouteBody)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-w1" {
		t.Fatalf("%d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	rows := embedAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 1 || rows[0].Status != "ok" || rows[0].Usage.Units != 0 || rows[0].CostUSD != 0 || rows[0].CostSource != core.CostSubscription {
		t.Fatalf("rows %+v", rows)
	}
}

// A caller keeps a vendor out of one evaluation by picking a second model whose route leaves it out, which the
// operation lists in its picks. With no pick the operation's own model runs; a model outside the list is refused.
func TestEvalRoutePickLeavesAVendorOut(t *testing.T) {
	srv, _, _ := evalRouteSetup(t)
	srv.MustCLI(t, "model", "add", "judge-1-w2", "--type", "evaluation", "--tier", "fake-w2")
	srv.MustCLI(t, "price", "set", "judge-1-w2", "--per-unit", "0.00002", "--unit-kind", "vendor_unit")
	srv.MustCLI(t, "model", "add", "judge-2", "--type", "evaluation", "--tier", "fake-w1") // a model the operation does not list
	srv.MustCLI(t, "set", "operation", "lead.fit", "--patch", `{"settings":{"picks":{"models":[{"model":"judge-1-w2"}]}}}`, "--reason", "test")

	resp, body := srv.Do(t, "POST", "/v1/evaluations", evalRouteBody, core.HeaderOperation, "lead.fit", core.HeaderPick, "judge-1-w2")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderModel) != "judge-1-w2" || resp.Header.Get(core.HeaderVendor) != "fake-w2" {
		t.Fatalf("picked: %d model %q vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderModel), resp.Header.Get(core.HeaderVendor), body)
	}
	resp, body = evalRouteCall(t, srv, "lead.fit", evalRouteBody)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderModel) != "judge-1" || resp.Header.Get(core.HeaderVendor) != "fake-w1" {
		t.Fatalf("no pick: %d model %q vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderModel), resp.Header.Get(core.HeaderVendor), body)
	}
	resp, body = srv.Do(t, "POST", "/v1/evaluations", evalRouteBody, core.HeaderOperation, "lead.fit", core.HeaderPick, "judge-2")
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "pick_not_allowed") {
		t.Fatalf("a pick outside the list: %d %s", resp.StatusCode, body)
	}
}

// evalNoEvaluate is an adapter registered with type evaluation that has no Evaluate method.
type evalNoEvaluate struct{ base.Base }

func (evalNoEvaluate) Name() string { return "test-no-evaluate" }

var evalNoEvaluateOnce sync.Once

func TestEvalRouteUnsupported(t *testing.T) {
	evalNoEvaluateOnce.Do(func() {
		core.RegisterAdapter(core.AdapterInfo{Name: "test-no-evaluate", Types: []core.OperationType{core.TypeEvaluation}})
	})
	srv, _, _ := evalRouteSetup(t, func(p *api.Parts) { p.Adapters["test-no-evaluate"] = evalNoEvaluate{} })
	srv.MustCLI(t, "vendor", "add", "fake-x", "--adapter", "test-no-evaluate", "--base-url", "http://127.0.0.1:9")
	srv.MustCLI(t, "model", "add", "judge-x", "--type", "evaluation", "--tier", "fake-x")
	srv.MustCLI(t, "op", "add", "lead.other", "--group", "leads", "--type", "evaluation", "--model", "judge-x")
	resp, body := evalRouteCall(t, srv, "lead.other", evalRouteBody)
	wantError(t, resp, body, http.StatusBadRequest, "vendor_error", "")
	v := decode(t, body)
	if msg, _ := at(v, "error", "message").(string); at(v, "error", "kind") != "bad_request" || !strings.Contains(msg, "cannot serve evaluation") {
		t.Fatalf("answer %s", body)
	}
}

// evalSink records the verdict batches it is given.
type evalSink struct {
	mu      sync.Mutex
	batches []core.VerdictBatch
}

func (s *evalSink) Add(b core.VerdictBatch) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.batches = append(s.batches, b)
}

func (s *evalSink) Close(context.Context) error { return nil }

func (s *evalSink) take() []core.VerdictBatch {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.batches
	s.batches = nil
	return out
}

func TestEvalVerdictBatch(t *testing.T) {
	sink := &evalSink{}
	srv, w1, w2 := evalRouteSetup(t, func(p *api.Parts) { p.Verdicts = sink })

	resp, body := evalRouteCall(t, srv, "lead.fit", evalRouteBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	batches := sink.take()
	if len(batches) != 1 {
		t.Fatalf("batches %+v", batches)
	}
	b := batches[0]
	if b.CallID != resp.Header.Get(core.HeaderCallID) || b.Project != "demo" || b.Operation != "lead.fit" ||
		b.Vendor != "fake-w1" || b.VendorModel != "judge-1" || b.Source != core.ProbabilityVendor || b.At.IsZero() || len(b.Rows) != 6 {
		t.Fatalf("batch %+v", b)
	}
	if r := b.Rows[0]; r.ItemID != "c1" || r.QuestionID != "b2b" || r.Kind != core.EvalBoolean || *r.ValueNum != 1 || *r.Probability != 0.9 {
		t.Fatalf("row 0 %+v", r)
	}
	raw, _ := json.Marshal(b)
	if strings.Contains(string(raw), "Acme") || strings.Contains(string(raw), "Bakery") {
		t.Fatalf("the batch holds item text: %s", raw)
	}

	// After a fallback the batch names the vendor that answered.
	w1.Script(fakevendor.Reply{Status: http.StatusServiceUnavailable})
	if resp, body = evalRouteCall(t, srv, "lead.fit", evalRouteBody); resp.StatusCode != http.StatusOK {
		t.Fatalf("fallback: %d %s", resp.StatusCode, body)
	}
	if batches = sink.take(); len(batches) != 1 || batches[0].Vendor != "fake-w2" || batches[0].Rows[0].Vendor != "" {
		t.Fatalf("fallback batches %+v", batches)
	}

	// A sensitive operation adds no batch, nor does a failed call.
	srv.MustCLI(t, "op", "add", "lead.private", "--group", "leads", "--type", "evaluation", "--model", "judge-1", "--sensitive")
	if resp, body = evalRouteCall(t, srv, "lead.private", evalRouteBody); resp.StatusCode != http.StatusOK {
		t.Fatalf("sensitive: %d %s", resp.StatusCode, body)
	}
	w1.Script(fakevendor.Reply{Status: http.StatusServiceUnavailable})
	w2.Script(fakevendor.Reply{Status: http.StatusServiceUnavailable})
	if resp, body = evalRouteCall(t, srv, "lead.fit", evalRouteBody); resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("failed call: %d %s", resp.StatusCode, body)
	}
	if batches = sink.take(); len(batches) != 0 {
		t.Fatalf("batches %+v", batches)
	}
}
