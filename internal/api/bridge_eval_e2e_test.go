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
	"github.com/Ken-Technology/bobr/internal/route"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// bridgeEvalBody is two items and one boolean question.
const bridgeEvalBody = `{
	"items": [
		{"id": "c1", "text": "Acme sells payroll software to mid-size firms."},
		{"id": "c2", "json": {"name": "Bob's Bakery", "founded": 1998}}
	],
	"questions": [{"id": "b2b", "kind": "boolean", "instructions": "Does the company sell to businesses?"}]
}`

// bridgeEvalAnswer is a chat model's verdicts JSON for bridgeEvalBody: c1 true at 0.8, c2 false at 0.3.
const bridgeEvalAnswer = `{"verdicts":[
	{"item":"c1","answers":[{"question":"b2b","kind":"boolean","boolean":true,"probability":0.8}]},
	{"item":"c2","answers":[{"question":"b2b","kind":"boolean","boolean":false,"probability":0.3}]}]}`

// bridgeEvalSetup registers model judge-chat (type evaluation, json_schema, 1 USD per million input and 2 per
// million output tokens) on the route vendors, group leads, and operation lead.chat on judge-chat.
func bridgeEvalSetup(t *testing.T, srv *servertest.Server, vendors string) {
	t.Helper()
	put(t, srv, "model", "judge-chat", `{"types":["evaluation"],"capabilities":{"json_schema":true},"price":{"input":1,"output":2},
		"route":[{"vendors":`+vendors+`}]}`)
	srv.MustCLI(t, "group", "add", "leads")
	srv.MustCLI(t, "op", "add", "lead.chat", "--group", "leads", "--type", "evaluation", "--model", "judge-chat")
}

func TestBridgeEvalEndToEnd(t *testing.T) {
	sink := &evalSink{}
	srv := servertest.Start(t, func(p *api.Parts) { p.Verdicts = sink })
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	bridgeEvalSetup(t, srv, `[{"vendor":"fake-a","vendor_model":"small-x","via":"chat"}]`)

	fakeA.Script(fakevendor.Reply{Text: bridgeEvalAnswer, Usage: &fakevendor.Usage{Prompt: 120, Completion: 40}})
	resp, body := srv.Do(t, "POST", "/v1/evaluations", bridgeEvalBody, core.HeaderOperation, "lead.chat")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-a" || resp.Header.Get(core.HeaderFellBack) == "true" {
		t.Fatalf("%d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	var out evalRouteAnswer
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	if len(out.Verdicts) != 2 || out.Verdicts[0].Item != "c1" || len(out.Verdicts[0].Answers) != 1 {
		t.Fatalf("answer %s", body)
	}
	if a := out.Verdicts[0].Answers[0]; a.Question != "b2b" || a.Boolean == nil || !*a.Boolean || a.Probability == nil || *a.Probability != 0.8 {
		t.Fatalf("c1 b2b %+v", a)
	}
	if a := out.Verdicts[1].Answers[0]; a.Boolean == nil || *a.Boolean || *a.Probability != 0.3 {
		t.Fatalf("c2 b2b %+v", a)
	}
	if out.Usage["input_tokens"] != float64(120) || out.Usage["output_tokens"] != float64(40) {
		t.Fatalf("usage %v", out.Usage)
	}

	// The fake got one chat request for small-x, asking for the verdicts JSON schema, with no thinking field.
	got := fakeA.Requests()
	if len(got) != 1 || got[0].Path != "/v1/chat/completions" {
		t.Fatalf("fake-a got %+v", got)
	}
	var sent map[string]any
	if err := json.Unmarshal(got[0].Body, &sent); err != nil {
		t.Fatal(err)
	}
	if sent["model"] != "small-x" || at(sent, "response_format", "type") != "json_schema" ||
		at(sent, "response_format", "json_schema", "name") != "verdicts" || at(sent, "response_format", "json_schema", "strict") != false ||
		sent["temperature"] != float64(0) {
		t.Fatalf("fake-a body %s", got[0].Body)
	}
	if _, ok := sent["reasoning_effort"]; ok {
		t.Fatalf("a thinking field was sent: %s", got[0].Body)
	}
	if !strings.Contains(string(got[0].Body), `[1] id: c1\nAcme sells payroll software`) {
		t.Fatalf("the item is not in its block: %s", got[0].Body)
	}

	// The row: the chat tokens, the bridge fact, and the model's chat price: 120 x 1 + 40 x 2 per million.
	rows := embedAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 1 {
		t.Fatalf("rows %+v", rows)
	}
	if r := rows[0]; r.Type != core.TypeEvaluation || r.Status != "ok" || r.Vendor != "fake-a" || r.VendorModel != "small-x" ||
		r.Usage.InputTokens != 120 || r.Usage.OutputTokens != 40 || r.Usage.Facts[core.FactBridge] != "eval/v1" ||
		r.Usage.Units != 0 || r.CostUSD != 0.0002 || r.CostSource != core.CostPriceTable {
		t.Fatalf("row %+v", r)
	}

	// The verdicts go out with source stated.
	batches := sink.take()
	if len(batches) != 1 {
		t.Fatalf("batches %+v", batches)
	}
	if b := batches[0]; b.Source != core.ProbabilityStated || b.Vendor != "fake-a" || b.VendorModel != "small-x" || len(b.Rows) != 2 ||
		b.Rows[0].Source != core.ProbabilityStated || *b.Rows[0].Probability != 0.8 {
		t.Fatalf("batch %+v", b)
	}
}

func TestBridgeEvalBadAnswerFallsBack(t *testing.T) {
	// The route engine with a pick that always draws the first vendor not yet tried, so fake-a goes first.
	srv := servertest.Start(t, func(p *api.Parts) { p.Router = &route.Engine{Gate: p.Gate, Rand: func() float64 { return 0 }} })
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, fakeB)
	bridgeEvalSetup(t, srv, `[{"vendor":"fake-a","vendor_model":"small-x","via":"chat"},{"vendor":"fake-b","vendor_model":"small-y","via":"chat"}]`)

	// Each reply is bound to its vendor's chat path, and the tries counted are the chat requests about the items:
	// a fake records every request that reaches its port, a stray one from elsewhere on the machine too.
	const chatA, chatB = "/v1/chat/completions", "/v1/messages"
	missing := `{"verdicts":[{"item":"c1","answers":[{"question":"b2b","kind":"boolean","boolean":true}]}]}`
	fakeA.Script(fakevendor.Reply{Path: chatA, Text: missing, Usage: &fakevendor.Usage{Prompt: 50, Completion: 10}})
	fakeB.Script(fakevendor.Reply{Path: chatB, Text: bridgeEvalAnswer, Usage: &fakevendor.Usage{Prompt: 120, Completion: 40}})
	resp, body := srv.Do(t, "POST", "/v1/evaluations", bridgeEvalBody, core.HeaderOperation, "lead.chat")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" || resp.Header.Get(core.HeaderFellBack) != "true" {
		t.Fatalf("%d vendor %q fell back %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), resp.Header.Get(core.HeaderFellBack), body)
	}
	if a, b := evalTries(fakeA, chatA), evalTries(fakeB, chatB); a != 1 || b != 1 {
		t.Fatalf("fake-a got %d tries, fake-b %d; every request: fake-a %s, fake-b %s", a, b, requestLines(fakeA), requestLines(fakeB))
	}

	rows := embedAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 2 {
		t.Fatalf("rows %+v", rows)
	}
	if r := rows[0]; r.Vendor != "fake-a" || r.Status != "error" || r.ErrorKind != core.ErrBadOutput ||
		r.Usage.InputTokens != 50 || r.Usage.OutputTokens != 10 || r.Usage.Facts[core.FactBridge] != "eval/v1" || r.CostUSD != 0.00007 ||
		!strings.Contains(r.ErrorMessage, "item 2 question 1 has no answer") {
		t.Fatalf("fake-a row %+v", r)
	}
	if r := rows[1]; r.Vendor != "fake-b" || r.Status != "ok" || !r.FellBack || r.Usage.InputTokens != 120 || r.Usage.OutputTokens != 40 ||
		r.Usage.Facts[core.FactBridge] != "eval/v1" || r.CostUSD != 0.0002 {
		t.Fatalf("fake-b row %+v", r)
	}
}

// TestBridgeEvalNoTemperature: a bridged evaluation on a model whose capabilities say it takes no temperature
// (models.dev temperature false, as most reasoning models) sends no temperature field; the route vendor's own
// capabilities, when set, decide instead of the model's.
func TestBridgeEvalNoTemperature(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	put(t, srv, "model", "judge-chat", `{"types":["evaluation"],"capabilities":{"json_schema":true,"no_temperature":true},
		"price":{"input":1,"output":2},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-x","via":"chat"}]}]}`)
	srv.MustCLI(t, "group", "add", "leads")
	srv.MustCLI(t, "op", "add", "lead.chat", "--group", "leads", "--type", "evaluation", "--model", "judge-chat")

	// The reply is bound to the chat path, and the body read is the one chat request about the items: a fake
	// records every request that reaches its port, a stray one from elsewhere on the machine too.
	const chat = "/v1/chat/completions"
	sentBody := func() map[string]any {
		t.Helper()
		fakeA.Script(fakevendor.Reply{Path: chat, Text: bridgeEvalAnswer, Usage: &fakevendor.Usage{Prompt: 120, Completion: 40}})
		seen := len(evalRequests(fakeA, chat))
		resp, body := srv.Do(t, "POST", "/v1/evaluations", bridgeEvalBody, core.HeaderOperation, "lead.chat")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%d: %s", resp.StatusCode, body)
		}
		got := evalRequests(fakeA, chat)
		if len(got) != seen+1 {
			t.Fatalf("fake-a got %d tries, want 1; every request: %s", len(got)-seen, requestLines(fakeA))
		}
		var sent map[string]any
		if err := json.Unmarshal(got[len(got)-1].Body, &sent); err != nil {
			t.Fatal(err)
		}
		return sent
	}
	if sent := sentBody(); sent["temperature"] != nil || at(sent, "response_format", "type") != "json_schema" {
		t.Fatalf("model marked no_temperature: fake-a body %v", sent)
	}

	// The route vendor's capabilities replace the model's whole object: without no_temperature, temperature 0 goes.
	put(t, srv, "model", "judge-chat", `{"types":["evaluation"],"capabilities":{"json_schema":true,"no_temperature":true},
		"price":{"input":1,"output":2},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-x","via":"chat",
		"capabilities":{"json_schema":true}}]}]}`)
	if sent := sentBody(); sent["temperature"] != float64(0) {
		t.Fatalf("route vendor without no_temperature: fake-a body %v", sent)
	}
}

// evalTries is how many POSTs v took on path that ask about bridgeEvalBody's first item.
func evalTries(v *fakevendor.Vendor, path string) int { return len(evalRequests(v, path)) }

// evalRequests is the POSTs v took on path that ask about bridgeEvalBody's first item, oldest first.
func evalRequests(v *fakevendor.Vendor, path string) []fakevendor.Request {
	var out []fakevendor.Request
	for _, r := range v.Requests() {
		if r.Method == http.MethodPost && r.Path == path && strings.Contains(string(r.Body), "Acme sells payroll software") {
			out = append(out, r)
		}
	}
	return out
}

// requestLines is the method and path of every request v took, for a failure message.
func requestLines(v *fakevendor.Vendor) string {
	var lines []string
	for _, r := range v.Requests() {
		lines = append(lines, r.Method+" "+r.Path)
	}
	return fmt.Sprintf("%q", lines)
}

// TestBridgeEvalInputLimit: an evaluation through via chat is checked by the chat request the bridge sends, on a model
// of type evaluation alone as on one whose types include chat too: an entry whose max_input_tokens that request is
// over is left out, as for a chat call, and the next entry answers. With no entry left, the call answers 400
// context_length and sends nothing.
func TestBridgeEvalInputLimit(t *testing.T) {
	for _, types := range []string{`["evaluation"]`, `["chat","evaluation"]`} {
		t.Run(types, func(t *testing.T) {
			srv := servertest.Start(t, func(p *api.Parts) { p.Verdicts = &evalSink{} })
			fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
			srv.RegisterSlice(t, fakeA, fakeB)
			model := func(limitB string) string {
				return `{"types":` + types + `,"capabilities":{"json_schema":true},"price":{"input":1,"output":2},"route":[` +
					`{"vendors":[{"vendor":"fake-a","vendor_model":"small-x","via":"chat","max_input_tokens":10}]},` +
					`{"vendors":[{"vendor":"fake-b","vendor_model":"small-x","via":"chat"` + limitB + `}]}]}`
			}
			put(t, srv, "model", "judge-chat", model(""))
			srv.MustCLI(t, "group", "add", "leads")
			srv.MustCLI(t, "op", "add", "lead.chat", "--group", "leads", "--type", "evaluation", "--model", "judge-chat")
			fakeB.Script(fakevendor.Reply{Text: bridgeEvalAnswer})
			resp, body := srv.Do(t, "POST", "/v1/evaluations", bridgeEvalBody, core.HeaderOperation, "lead.chat")
			if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" || resp.Header.Get(core.HeaderFellBack) == "true" {
				t.Fatalf("%d vendor %q fell back %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), resp.Header.Get(core.HeaderFellBack), body)
			}
			if n := len(fakeA.Requests()); n != 0 {
				t.Fatalf("fake-a got %d requests, want none: the bridge's chat request is over its entry", n)
			}
			rows := embedAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
			if len(rows) != 1 || rows[0].Vendor != "fake-b" || !strings.Contains(rows[0].LeftOut, "fake-a small-x (max_input_tokens 10)") {
				t.Fatalf("rows %+v, want fake-b's, naming fake-a's entry as left out", rows)
			}

			put(t, srv, "model", "judge-chat", model(`,"max_input_tokens":10`))
			seen := len(fakeB.Requests())
			resp, body = srv.Do(t, "POST", "/v1/evaluations", bridgeEvalBody, core.HeaderOperation, "lead.chat")
			if resp.StatusCode != http.StatusBadRequest || resp.Header.Get(core.HeaderShouldRetry) != "false" || !strings.Contains(string(body), `"context_length"`) {
				t.Fatalf("every entry: %d x-should-retry %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderShouldRetry), body)
			}
			if n := len(fakeA.Requests()) + len(fakeB.Requests()) - seen; n != 0 {
				t.Fatalf("every entry: the vendors got %d requests, want none", n)
			}
		})
	}
}
