// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// evalLimitSetup registers a mapped vendor, fake-j (the judge-x mapping, which sends each item's id and text and each
// question's id and instructions, and nothing else), and a wire vendor, fake-w (the whole request), with model
// judge-lim of type evaluation routed through the tiers given, and operation lead.lim on it.
func evalLimitSetup(t *testing.T, tiers ...string) (*servertest.Server, *fakevendor.Vendor, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t)
	fj, fw := fakevendor.Start(t), fakevendor.Start(t)
	fj.Key = "k-j"
	put(t, srv, "vendor", "fake-j", mappedJudgeX(t, fj.URL, false))
	srv.MustCLI(t, "vendor", "key", "set", "fake-j", "--value", "k-j")
	srv.MustCLI(t, "vendor", "add", "fake-w", "--adapter", "wire", "--base-url", fw.URL+"/wire")
	evalLimitModel(t, srv, tiers...)
	srv.MustCLI(t, "group", "add", "leads")
	srv.MustCLI(t, "op", "add", "lead.lim", "--group", "leads", "--type", "evaluation", "--model", "judge-lim")
	return srv, fj, fw
}

// evalLimitModel writes judge-lim with one tier per entry given, priced per vendor unit.
func evalLimitModel(t *testing.T, srv *servertest.Server, tiers ...string) {
	t.Helper()
	route := make([]string, len(tiers))
	for i, e := range tiers {
		route[i] = `{"vendors":[` + e + `]}`
	}
	put(t, srv, "model", "judge-lim", `{"types":["evaluation"],"price":{"per_unit":0.01,"unit_kind":"vendor_unit"},"route":[`+strings.Join(route, ",")+`]}`)
}

const (
	judgeJ = `{"vendor":"fake-j","vendor_model":"judge-x"`
	judgeW = `{"vendor":"fake-w","vendor_model":"judge-w"`
)

// evalLimitBody is an evaluation of one item, a, with text, on one question, q1, with the context and extra given
// ("" for none).
func evalLimitBody(text, context, extra string) string {
	b := map[string]any{"items": []map[string]string{{"id": "a", "text": text}},
		"questions": []map[string]string{{"id": "q1", "kind": "boolean", "instructions": "Is it a greeting?"}}}
	if context != "" {
		b["context"] = context
	}
	if extra != "" {
		b["extra"] = json.RawMessage(extra)
	}
	out, _ := json.Marshal(b)
	return string(out)
}

var (
	// longItem is an item judge-x's body estimates at 536 tokens: 2,000 quarters of text and about 140 of the body
	// it. "hello" estimates far under the limit of 300.
	longItem = strings.Repeat("word ", 400)
	// longExtra is an extra of 1,000 tokens and more that judge-x's mapping does not read, and a wire vendor sends.
	longExtra = `{"notes":"` + strings.Repeat("xxxx ", 800) + `"}`
)

// TestEvalInputLimitMapped: an evaluation through a mapped vendor is checked by the body its mapping builds. A long
// item leaves fake-j's entry out: fake-w answers as the call's one attempt, in its configured tier 1, the rows name
// fake-j in left_out with the estimate, and fake-j gets nothing. A short item goes to fake-j. A long context and
// extra, which judge-x's mapping does not send, do not count: fake-j still answers.
func TestEvalInputLimitMapped(t *testing.T) {
	srv, fj, fw := evalLimitSetup(t, judgeJ+`,"max_input_tokens":300}`, judgeW+`}`)

	resp, body := evalRouteCall(t, srv, "lead.lim", evalLimitBody(longItem, "", ""))
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-w" || resp.Header.Get(core.HeaderFellBack) == "true" {
		t.Fatalf("long: %d vendor %q fell back %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), resp.Header.Get(core.HeaderFellBack), body)
	}
	if len(fj.Requests()) != 0 || len(fw.Requests()) != 1 {
		t.Fatalf("long: fake-j got %d requests, fake-w %d", len(fj.Requests()), len(fw.Requests()))
	}
	rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 1 || rows[0].Vendor != "fake-w" || rows[0].Status != "ok" || rows[0].Tier != 1 ||
		rows[0].LeftOut != "left out for an input of about 536 tokens: fake-j judge-x (max_input_tokens 300)" {
		t.Fatalf("long: rows = %+v", rows)
	}

	for name, b := range map[string]string{
		"short":                       evalLimitBody("hello", "", ""),
		"long context and extra only": evalLimitBody("hello", longItem, longExtra),
	} {
		seen := len(fj.Requests())
		resp, body = evalRouteCall(t, srv, "lead.lim", b)
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-j" || len(fj.Requests()) != seen+1 {
			t.Fatalf("%s: %d vendor %q: %s", name, resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
		}
		if rows = routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID)); len(rows) != 1 || rows[0].LeftOut != "" {
			t.Fatalf("%s: rows = %+v", name, rows)
		}
	}
}

// TestEvalInputLimitWire: a wire vendor sends the whole request, so an extra it carries counts there: fake-w's entry
// is left out for the long extra that judge-x's mapping never sends, and fake-j answers.
func TestEvalInputLimitWire(t *testing.T) {
	srv, fj, fw := evalLimitSetup(t, judgeW+`,"max_input_tokens":300}`, judgeJ+`}`)
	resp, body := evalRouteCall(t, srv, "lead.lim", evalLimitBody("hello", "", longExtra))
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-j" || len(fw.Requests()) != 0 || len(fj.Requests()) != 1 {
		t.Fatalf("%d vendor %q, fake-w got %d requests: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), len(fw.Requests()), body)
	}
	rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 1 || rows[0].Tier != 1 || !strings.HasPrefix(rows[0].LeftOut, "left out for an input of about 1") ||
		!strings.HasSuffix(rows[0].LeftOut, " tokens: fake-w judge-w (max_input_tokens 300)") {
		t.Fatalf("rows = %+v", rows)
	}

	resp, body = evalRouteCall(t, srv, "lead.lim", evalLimitBody("hello", "", ""))
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-w" {
		t.Fatalf("short: %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
}

// TestEvalInputLimitNoEntryLeft: when the input is over every entry's limit, each by its own body's estimate, the
// evaluation answers 400 context_length with x-should-retry false and sends nothing. Its one row is refused, with no
// vendor and no cost, and names both entries, each after its own estimate.
func TestEvalInputLimitNoEntryLeft(t *testing.T) {
	srv, fj, fw := evalLimitSetup(t, judgeJ+`,"max_input_tokens":300}`, judgeW+`,"max_input_tokens":300}`)
	resp, body := evalRouteCall(t, srv, "lead.lim", evalLimitBody(longItem, "", ""))
	if resp.StatusCode != http.StatusBadRequest || resp.Header.Get(core.HeaderShouldRetry) != "false" ||
		!strings.Contains(string(body), `"kind":"context_length"`) ||
		!strings.Contains(string(body), "the input is about 536 to 552 tokens, over every route entry's max_input_tokens") {
		t.Fatalf("%d x-should-retry %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderShouldRetry), body)
	}
	if len(fj.Requests()) != 0 || len(fw.Requests()) != 0 {
		t.Fatalf("fake-j got %d requests, fake-w %d", len(fj.Requests()), len(fw.Requests()))
	}
	rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 1 || rows[0].Vendor != "" || rows[0].Status != "refused" || rows[0].ErrorKind != core.ErrContextLength ||
		rows[0].CostUSD != 0 || rows[0].Type != core.TypeEvaluation ||
		rows[0].LeftOut != "left out for an input of about 536 tokens: fake-j judge-x (max_input_tokens 300); about 552 tokens: fake-w judge-w (max_input_tokens 300)" {
		t.Fatalf("rows = %+v", rows)
	}
}

// TestEvalInputLimitUnset: with no max_input_tokens, the long item goes to fake-j as before, with no note.
func TestEvalInputLimitUnset(t *testing.T) {
	srv, fj, fw := evalLimitSetup(t, judgeJ+`}`, judgeW+`}`)
	resp, body := evalRouteCall(t, srv, "lead.lim", evalLimitBody(longItem, longItem, longExtra))
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-j" || len(fj.Requests()) != 1 || len(fw.Requests()) != 0 {
		t.Fatalf("%d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	if rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID)); len(rows) != 1 || rows[0].LeftOut != "" || rows[0].CostUSD <= 0 {
		t.Fatalf("rows = %+v", rows)
	}
}
