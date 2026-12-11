// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// The playground tests run on acceptance step 2's slice (support.reply on small-1 at 1 and 2 USD per million
// tokens), with support/reply-system v1 and v2 written as text prompts.

const (
	pgV1Text = "You answer for {{product}}. The customer is {{customer_name}}."
	pgV2Text = "You reply for {{product}}. The customer is {{customer_name}}."
	pgV1     = "You answer for Widget. The customer is Ana."
	pgV2     = "You reply for Widget. The customer is Ana."
	// pgInputs are the variables and messages of every run in this file.
	pgInputs = `"variables":{"customer_name":"Ana","product":"Widget"},` +
		`"messages":[{"role":"user","content":[{"type":"text","text":"Hi"}]}]`
)

// pgError is one column's error in the answer.
type pgError struct {
	Status  int    `json:"status"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Kind    string `json:"kind"`
}

// pgColumn is one column of the answer.
type pgColumn struct {
	CallID    string                 `json:"call_id"`
	Operation string                 `json:"operation"`
	Variant   string                 `json:"variant"`
	Model     string                 `json:"model"`
	Vendor    string                 `json:"vendor"`
	Prompt    *core.PromptVersionRef `json:"prompt"`
	Request   *core.Request          `json:"request"`
	Response  *core.Response         `json:"response"`
	Usage     *core.Usage            `json:"usage"`
	CostUSD   float64                `json:"cost_usd"`
	LatencyMS int64                  `json:"latency_ms"`
	Error     *pgError               `json:"error"`
}

// pgAnswer is the 200 answer of a run.
type pgAnswer struct {
	Run     string     `json:"run"`
	Columns []pgColumn `json:"columns"`
}

// pgStart boots bobr with the fake vendor and the slice, writes support/reply-system v1 and v2, and returns a
// change key.
func pgStart(t *testing.T) (*servertest.Server, *fakevendor.Vendor, string) {
	t.Helper()
	srv := servertest.Start(t)
	v := fakevendor.Start(t)
	srv.RegisterSlice(t, v, nil)
	pgPut(t, srv, "prompt", "support/reply-system", `{"spec":{"type":"text","text":"`+pgV1Text+`"}}`)
	pgPut(t, srv, "prompt", "support/reply-system", `{"spec":{"type":"text","text":"`+pgV2Text+`"}}`)
	key, _ := rolesNewKey(t, srv, "playground", core.RoleChange)
	return srv, v, key
}

// pgPut writes one object with the admin key and a reason, and fails the test unless it answers 200.
func pgPut(t *testing.T, srv *servertest.Server, kind, name, body string) {
	t.Helper()
	resp, got := srv.Do(t, "PUT", "/admin/v1/objects/"+kind+"/"+url.PathEscape(name), body, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put %s %s: %d %s", kind, name, resp.StatusCode, got)
	}
}

// pgRun posts a run with key and returns its 200 answer, failing the test on any other status.
func pgRun(t *testing.T, srv *servertest.Server, key, body string) pgAnswer {
	t.Helper()
	resp, got := srv.Do(t, "POST", "/admin/v1/playground/runs", body, rolesAs(key)...)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("run: %d %s", resp.StatusCode, got)
	}
	var a pgAnswer
	if err := json.Unmarshal(got, &a); err != nil {
		t.Fatalf("run answer: %v: %s", err, got)
	}
	return a
}

// pgSystem is the one text part of a request's system, or "" when it is not exactly one text part.
func pgSystem(req *core.Request) string {
	if req == nil || len(req.System) != 1 || req.System[0].Type != core.PartText {
		return ""
	}
	return req.System[0].Text
}

// pgVendorChats are the chat bodies the fake vendor got, oldest first, decoded.
func pgVendorChats(t *testing.T, v *fakevendor.Vendor) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, r := range v.Requests() {
		if !strings.HasSuffix(r.Path, "/chat/completions") {
			continue
		}
		var b map[string]any
		if err := json.Unmarshal(r.Body, &b); err != nil {
			t.Fatalf("vendor body: %v: %s", err, r.Body)
		}
		out = append(out, b)
	}
	return out
}

// pgVendorSystem is the system message text of a vendor chat body, "" for none.
func pgVendorSystem(body map[string]any) string {
	msgs, _ := body["messages"].([]any)
	if len(msgs) == 0 {
		return ""
	}
	m, _ := msgs[0].(map[string]any)
	if m["role"] != "system" {
		return ""
	}
	s, _ := m["content"].(string)
	return s
}

// pgCalls lists the ledger rows of a run tag.
func pgCalls(t *testing.T, srv *servertest.Server, run string) []core.CallRow {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/calls?run="+url.QueryEscape(run), "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list calls: %d %s", resp.StatusCode, body)
	}
	var out struct {
		Calls []core.CallRow `json:"calls"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	return out.Calls
}

// pgWantOK checks that a column answered: a call id, a response with text, tokens, cost and latency, small-1 via
// fake-a, prompt name at version, and the rendered system and the user message in its request.
func pgWantOK(t *testing.T, i int, c pgColumn, name string, version int64, system string) {
	t.Helper()
	if c.Error != nil {
		t.Fatalf("column %d: error %+v", i, *c.Error)
	}
	if !core.ValidID(c.CallID) || c.Response == nil || len(c.Response.Content) == 0 || c.Response.Content[0].Text == "" {
		t.Errorf("column %d: call id %q, response %+v; want a call id and a text answer", i, c.CallID, c.Response)
	}
	if c.Usage == nil || c.Usage.InputTokens <= 0 || c.CostUSD <= 0 || c.LatencyMS < 0 {
		t.Errorf("column %d: usage %+v, cost %v, latency %d; want tokens, a cost and a latency", i, c.Usage, c.CostUSD, c.LatencyMS)
	}
	if c.Model != "small-1" || c.Vendor != "fake-a" {
		t.Errorf("column %d: model %q via %q, want small-1 via fake-a", i, c.Model, c.Vendor)
	}
	if c.Prompt == nil || c.Prompt.Name != name || c.Prompt.Version != version {
		t.Errorf("column %d: prompt %+v, want %s v%d", i, c.Prompt, name, version)
	}
	if pgSystem(c.Request) != system {
		t.Errorf("column %d: request %+v, want system %q", i, c.Request, system)
	}
	if c.Request == nil || len(c.Request.Messages) != 1 || c.Request.Messages[0].Role != core.RoleUser ||
		len(c.Request.Messages[0].Content) != 1 || c.Request.Messages[0].Content[0].Text != "Hi" {
		t.Errorf("column %d: request messages %+v, want the user message Hi", i, c.Request)
	}
	if c.Request != nil && c.Request.Variables != nil {
		t.Errorf("column %d: the rendered request carries the variables %v", i, c.Request.Variables)
	}
}

// pgSetPlaygroundCap sets tests.playground_daily_cap_usd on the project's settings, creating them when absent.
func pgSetPlaygroundCap(t *testing.T, srv *servertest.Server, usd string) {
	t.Helper()
	resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/settings/project", `{"patch":{"tests":{"playground_daily_cap_usd":`+usd+`}}}`,
		core.HeaderReason, "playground cap")
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		pgPut(t, srv, "settings", "project", `{"spec":{"tests":{"playground_daily_cap_usd":`+usd+`}}}`)
	default:
		t.Fatalf("patch settings: %d %s", resp.StatusCode, body)
	}
}

func TestPlaygroundTwoColumns(t *testing.T) {
	srv, v, key := pgStart(t)
	a := pgRun(t, srv, key, `{`+pgInputs+`,"columns":[`+
		`{"operation":"support.reply","prompt":{"name":"support/reply-system","version":1}},`+
		`{"operation":"support.reply","prompt":{"name":"support/reply-system","version":2}}]}`)
	id, ok := strings.CutPrefix(a.Run, "playground-")
	if !ok || !core.ValidID(id) {
		t.Fatalf("run %q, want playground-<uuid>", a.Run)
	}
	if len(a.Columns) != 2 {
		t.Fatalf("%d columns, want 2", len(a.Columns))
	}
	pgWantOK(t, 1, a.Columns[0], "support/reply-system", 1, pgV1)
	pgWantOK(t, 2, a.Columns[1], "support/reply-system", 2, pgV2)
	if a.Columns[0].Operation != "support.reply" || a.Columns[0].CallID == a.Columns[1].CallID {
		t.Errorf("columns: operation %q, call ids %q and %q; want support.reply and two calls",
			a.Columns[0].Operation, a.Columns[0].CallID, a.Columns[1].CallID)
	}

	var systems []string
	for _, b := range pgVendorChats(t, v) {
		systems = append(systems, pgVendorSystem(b))
	}
	slices.Sort(systems)
	if !slices.Equal(systems, []string{pgV1, pgV2}) {
		t.Errorf("the vendor got the systems %q, want %q and %q", systems, pgV1, pgV2)
	}

	rows := pgCalls(t, srv, a.Run)
	if len(rows) != 2 {
		t.Fatalf("%d rows for run %s, want 2", len(rows), a.Run)
	}
	var versions []int64
	for _, r := range rows {
		if r.Source != core.SourcePlayground || r.Run != a.Run || r.PromptName != "support/reply-system" {
			t.Errorf("row: source %q, run %q, prompt %q; want playground, %s, support/reply-system", r.Source, r.Run, r.PromptName, a.Run)
		}
		versions = append(versions, r.PromptVersion)
	}
	slices.Sort(versions)
	if !slices.Equal(versions, []int64{1, 2}) {
		t.Errorf("row prompt versions %v, want 1 and 2", versions)
	}
}

func TestPlaygroundLabelAndModel(t *testing.T) {
	srv, v, key := pgStart(t)
	pgPut(t, srv, "prompt_labels", "support/reply-system", `{"spec":{"labels":{"production":1}}}`)
	operations := func() []string {
		t.Helper()
		resp, body := srv.Do(t, "GET", "/admin/v1/objects/operation", "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("list operations: %d %s", resp.StatusCode, body)
		}
		var objs []struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(body, &objs); err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, o := range objs {
			names = append(names, o.Name)
		}
		slices.Sort(names)
		return names
	}
	before := operations()

	a := pgRun(t, srv, key, `{`+pgInputs+`,"columns":[`+
		`{"operation":"support.reply","prompt":{"name":"support/reply-system","label":"production"}},`+
		`{"model":"small-1","prompt":{"name":"support/reply-system","version":2},"max_tokens":64}]}`)
	if len(a.Columns) != 2 {
		t.Fatalf("%d columns, want 2", len(a.Columns))
	}
	pgWantOK(t, 1, a.Columns[0], "support/reply-system", 1, pgV1)
	pgWantOK(t, 2, a.Columns[1], "support/reply-system", 2, pgV2)
	if a.Columns[1].Operation != "" {
		t.Errorf("column 2: operation %q, want none", a.Columns[1].Operation)
	}

	found := false
	for _, b := range pgVendorChats(t, v) {
		if pgVendorSystem(b) != pgV2 {
			continue
		}
		found = true
		got := b["max_tokens"]
		if got == nil {
			got = b["max_completion_tokens"]
		}
		if got != float64(64) {
			t.Errorf("column 2's vendor request: max tokens %v, want 64: %v", got, b)
		}
	}
	if !found {
		t.Fatal("the vendor got no request for column 2")
	}
	if after := operations(); !slices.Equal(before, after) {
		t.Errorf("operations %v after the run, want %v: a playground call registers no operation", after, before)
	}
}

// TestPlaygroundEntryCaps: a column runs with the answering route entry's max_tokens and reasoning unless it sets
// its own, which win for that column; the request it shows has the max tokens and level the vendor got.
func TestPlaygroundEntryCaps(t *testing.T) {
	srv, v, key := pgStart(t)
	pgPut(t, srv, "model", "small-1", `{"spec":{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},`+
		`"price":{"input":1,"output":2},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","max_tokens":3000,"reasoning":"high"}]}]}}`)
	a := pgRun(t, srv, key, `{`+pgInputs+`,"columns":[{"model":"small-1"},{"model":"small-1","max_tokens":6000,"thinking":"low"}]}`)
	want := []struct {
		maxTokens int
		thinking  core.ThinkingLevel
	}{{3000, core.ThinkingHigh}, {6000, core.ThinkingLow}}
	if len(a.Columns) != len(want) {
		t.Fatalf("%d columns, want %d", len(a.Columns), len(want))
	}
	for i, c := range a.Columns {
		if c.Error != nil || c.Request == nil {
			t.Fatalf("column %d: error %+v, request %+v", i+1, c.Error, c.Request)
		}
		if c.Request.MaxTokens != want[i].maxTokens || c.Request.Thinking != want[i].thinking {
			t.Errorf("column %d shows max tokens %d at %q, want %d at %q", i+1, c.Request.MaxTokens, c.Request.Thinking,
				want[i].maxTokens, want[i].thinking)
		}
	}
	got := map[string]bool{}
	for _, b := range pgVendorChats(t, v) {
		mt := b["max_tokens"]
		if mt == nil {
			mt = b["max_completion_tokens"]
		}
		got[fmt.Sprint(mt, " ", b["reasoning_effort"])] = true
	}
	if !got["3000 high"] || !got["6000 low"] || len(got) != 2 {
		t.Errorf("the vendor got %v, want 3000 at high and 6000 at low", got)
	}
}

func TestPlaygroundDraft(t *testing.T) {
	srv, _, key := pgStart(t)
	a := pgRun(t, srv, key, `{`+pgInputs+`,"columns":[{"operation":"support.reply","prompt":{"name":"support/new"},`+
		`"draft":{"type":"text","text":"Draft for {{customer_name}}."}}]}`)
	if len(a.Columns) != 1 {
		t.Fatalf("%d columns, want 1", len(a.Columns))
	}
	pgWantOK(t, 1, a.Columns[0], "support/new", 0, "Draft for Ana.")

	resp, body := srv.Do(t, "GET", "/admin/v1/calls/"+a.Columns[0].CallID, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get call: %d %s", resp.StatusCode, body)
	}
	var call struct {
		Attempts []core.CallRow `json:"attempts"`
	}
	if err := json.Unmarshal(body, &call); err != nil {
		t.Fatal(err)
	}
	if len(call.Attempts) != 1 || call.Attempts[0].PromptName != "support/new" || call.Attempts[0].PromptVersion != 0 {
		t.Fatalf("rows %+v, want one with prompt support/new version 0", call.Attempts)
	}
}

func TestPlaygroundColumnErrorsStandAlone(t *testing.T) {
	srv, _, key := pgStart(t)
	pgPut(t, srv, "prompt", "support/needs-plan", `{"spec":{"type":"text","text":"Plan {{plan}}."}}`)
	a := pgRun(t, srv, key, `{`+pgInputs+`,"columns":[`+
		`{"operation":"support.reply","prompt":{"name":"support/reply-system","version":1}},`+
		`{"operation":"support.reply","prompt":{"name":"support/missing","label":"production"}},`+
		`{"operation":"support.reply","prompt":{"name":"support/needs-plan","version":1}}]}`)
	if len(a.Columns) != 3 {
		t.Fatalf("%d columns, want 3", len(a.Columns))
	}
	pgWantOK(t, 1, a.Columns[0], "support/reply-system", 1, pgV1)

	c2 := a.Columns[1]
	if c2.Error == nil || c2.Error.Status != http.StatusNotFound || c2.Error.Code != "not_found" ||
		!strings.Contains(c2.Error.Message, "support/missing") || c2.CallID != "" || c2.Response != nil {
		t.Errorf("column 2: %+v (error %+v), want 404 not_found naming support/missing and no call", c2, c2.Error)
	}

	c3 := a.Columns[2]
	if c3.Error == nil || c3.Error.Status != http.StatusBadRequest || c3.Error.Code != "invalid" ||
		!strings.Contains(c3.Error.Message, "plan") || c3.Response != nil {
		t.Fatalf("column 3: %+v (error %+v), want 400 invalid naming plan", c3, c3.Error)
	}
	if strings.Contains(c3.Error.Message, "Ana") || strings.Contains(c3.Error.Message, "Widget") {
		t.Errorf("column 3's message %q holds a variable's value", c3.Error.Message)
	}
	if c3.Request == nil || len(c3.Request.System) != 0 || len(c3.Request.Messages) != 1 {
		t.Errorf("column 3: request %+v, want the messages and no system", c3.Request)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/calls/"+c3.CallID, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("column 3's call %q: %d %s", c3.CallID, resp.StatusCode, body)
	}
	attempts, _ := at(decode(t, body), "attempts").([]any)
	if len(attempts) != 1 || at(attempts[0], "status") != "refused" {
		t.Fatalf("column 3's rows: %s, want one refused attempt", body)
	}
}

func TestPlaygroundDailyCap(t *testing.T) {
	srv, v, key := pgStart(t)
	one := `{"operation":"support.reply","prompt":{"name":"support/reply-system","version":1}}`
	a := pgRun(t, srv, key, `{`+pgInputs+`,"columns":[`+one+`]}`)
	if len(a.Columns) != 1 || a.Columns[0].Error != nil || a.Columns[0].CostUSD <= 0.000001 {
		t.Fatalf("the first run: %+v, want an answer costing above 0.000001 USD", a.Columns)
	}
	pgSetPlaygroundCap(t, srv, "0.000001")
	sent := len(v.Requests())

	// The admitter reserves each attempt before it is sent, and reads the cap from the registry snapshot, which
	// a write refreshes before it answers: the next run is refused at once.
	a = pgRun(t, srv, key, `{`+pgInputs+`,"columns":[`+one+`,`+one+`]}`)
	if len(a.Columns) != 2 {
		t.Fatalf("%d columns, want 2", len(a.Columns))
	}
	for i, c := range a.Columns {
		e := c.Error
		if e == nil || e.Status != http.StatusTooManyRequests || e.Code != "budget_exceeded" || e.Kind != "budget" ||
			!strings.Contains(e.Message, "test spend cap "+core.TestPlaygroundBudget+" reached") {
			t.Errorf("column %d: %+v (error %+v), want 429 budget_exceeded, kind budget, the playground cap's message", i+1, c, e)
		}
		if c.Response != nil || !core.ValidID(c.CallID) {
			t.Errorf("column %d: response %+v, call id %q; want no response and the refused call's id", i+1, c.Response, c.CallID)
		}
	}
	if n := len(v.Requests()); n != sent {
		t.Fatalf("the vendor got %d new requests, want none", n-sent)
	}
}

// pgPanicFiller is the gateway's filler, except that it panics after filling the prompt support/panics: a column
// that trips stands for an adapter that panics on a vendor's garbage.
type pgPanicFiller struct{ core.PromptFiller }

func (f pgPanicFiller) Fill(ctx context.Context, r *core.Resolved, req *core.Request, reported string) (core.PromptUse, error) {
	use, err := f.PromptFiller.Fill(ctx, r, req, reported)
	if use.Name == "support/panics" {
		panic("a column that trips")
	}
	return use, err
}

func TestPlaygroundColumnPanic(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.Prompts = pgPanicFiller{p.Prompts} })
	v := fakevendor.Start(t)
	srv.RegisterSlice(t, v, nil)
	pgPut(t, srv, "prompt", "support/reply-system", `{"spec":{"type":"text","text":"`+pgV1Text+`"}}`)
	key, _ := rolesNewKey(t, srv, "playground", core.RoleChange)

	a := pgRun(t, srv, key, `{`+pgInputs+`,"columns":[`+
		`{"operation":"support.reply","prompt":{"name":"support/reply-system","version":1}},`+
		`{"operation":"support.reply","prompt":{"name":"support/panics"},"draft":{"type":"text","text":"Boom."}}]}`)
	if len(a.Columns) != 2 {
		t.Fatalf("%d columns, want 2", len(a.Columns))
	}
	pgWantOK(t, 1, a.Columns[0], "support/reply-system", 1, pgV1)
	if e := a.Columns[1].Error; e == nil || e.Status != http.StatusInternalServerError || e.Code != "internal" ||
		e.Message != "internal error; the server log has the details" || a.Columns[1].Response != nil {
		t.Fatalf("column 2: %+v (error %+v), want 500 internal with the fixed message", a.Columns[1], e)
	}
}

func TestPlaygroundColumnsRunTogether(t *testing.T) {
	srv, v, key := pgStart(t)
	const delay = 1500 * time.Millisecond
	v.SetDefault(fakevendor.Reply{Delay: delay})
	one := `{"operation":"support.reply","prompt":{"name":"support/reply-system","version":1}}`
	start := time.Now()
	a := pgRun(t, srv, key, `{`+pgInputs+`,"columns":[`+strings.Repeat(one+",", 3)+one+`]}`)
	took := time.Since(start)
	for i, c := range a.Columns {
		pgWantOK(t, i+1, c, "support/reply-system", 1, pgV1)
	}
	// One after another, four columns take four times the vendor's delay; two at a time, twice.
	if took >= 2*delay {
		t.Errorf("a run of 4 columns took %v with the vendor answering after %v; want under %v: the columns run at the same time", took, delay, 2*delay)
	}
}

func TestPlaygroundRoles(t *testing.T) {
	srv, _, _ := pgStart(t)
	readKey, _ := rolesNewKey(t, srv, "reader", core.RoleRead)
	body := `{"columns":[{"operation":"support.reply"}]}`
	resp, got := srv.Do(t, "POST", "/admin/v1/playground/runs", body, rolesAs(readKey)...)
	wantError(t, resp, got, http.StatusForbidden, "forbidden", "")
	resp, got = srv.Do(t, "POST", "/admin/v1/playground/runs", body, "Authorization", "")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no key: %d %s, want 401", resp.StatusCode, got)
	}
}

func TestPlaygroundBadBody(t *testing.T) {
	srv, v, key := pgStart(t)
	_, varsErr := core.ParseVariables(json.RawMessage(`{"a":{"b":1}}`))
	if varsErr == nil {
		t.Fatal("ParseVariables took an object value")
	}
	op := `{"operation":"support.reply"}`
	for _, c := range []struct {
		name, body, message string
		prefix              bool // message is a prefix of the answer's
	}{
		{"no columns", `{"columns":[]}`, "a run takes 1 to 4 columns", false},
		{"columns absent", `{}`, "a run takes 1 to 4 columns", false},
		{"five columns", `{"columns":[` + strings.Repeat(op+",", 4) + op + `]}`, "a run takes 1 to 4 columns", false},
		{"no operation and no model", `{"columns":[` + op + `,{}]}`, "column 2 names no operation and no model", false},
		{"variant with no operation", `{"columns":[{"model":"small-1","variant":"concise"}]}`, "column 1 names a variant but no operation", false},
		{"label and version", `{"columns":[{"operation":"support.reply","prompt":{"name":"support/reply-system","label":"production","version":1}}]}`,
			"column 1: set prompt.label or prompt.version, not both", false},
		{"negative version", `{"columns":[{"operation":"support.reply","prompt":{"name":"support/reply-system","version":-1}}]}`,
			"column 1: prompt.version must be 1 or more", false},
		{"bad prompt name", `{"columns":[{"operation":"support.reply","prompt":{"name":"Support Reply"}}]}`,
			"column 1: Support Reply is not a valid prompt name", false},
		{"draft with no prompt", `{"columns":[{"operation":"support.reply","draft":{"type":"text","text":"Hi"}}]}`,
			"column 1: a draft needs prompt.name and no label or version", false},
		{"draft with a version", `{"columns":[{"operation":"support.reply","prompt":{"name":"support/new","version":1},"draft":{"type":"text","text":"Hi"}}]}`,
			"column 1: a draft needs prompt.name and no label or version", false},
		{"draft with a label", `{"columns":[{"operation":"support.reply","prompt":{"name":"support/new","label":"staging"},"draft":{"type":"text","text":"Hi"}}]}`,
			"column 1: a draft needs prompt.name and no label or version", false},
		{"draft that fails validation", `{"columns":[{"operation":"support.reply","prompt":{"name":"support/new"},"draft":{"type":"chat"}}]}`,
			"column 1: ", true},
		{"object variable", `{"variables":{"a":{"b":1}},"columns":[` + op + `]}`, varsErr.Error(), false},
		{"tool message", `{"messages":[{"role":"user","content":[{"type":"text","text":"Hi"}]},{"role":"tool","content":[{"type":"text","text":"x"}]}],"columns":[` + op + `]}`,
			"message 2 has role tool; use system, user or assistant", false},
		{"not JSON", `{"columns":`, "", true},
		{"unknown field", `{"columns":[` + op + `],"stream":true}`, "", true},
	} {
		resp, body := srv.Do(t, "POST", "/admin/v1/playground/runs", c.body, rolesAs(key)...)
		if resp.StatusCode != http.StatusBadRequest || at(decode(t, body), "error", "code") != "invalid" {
			t.Errorf("%s: %d %s, want 400 invalid", c.name, resp.StatusCode, body)
			continue
		}
		msg, _ := at(decode(t, body), "error", "message").(string)
		if c.prefix && !strings.HasPrefix(msg, c.message) || !c.prefix && msg != c.message {
			t.Errorf("%s: message %q, want %q", c.name, msg, c.message)
		}
		if c.name == "draft that fails validation" && !strings.Contains(msg, "messages") {
			t.Errorf("%s: message %q, want the spec's own error about messages", c.name, msg)
		}
	}
	if n := len(v.Requests()); n != 0 {
		t.Errorf("the vendor got %d requests, want none: a bad body makes no call", n)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/calls?source=playground", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list calls: %d %s", resp.StatusCode, body)
	}
	if calls, _ := at(decode(t, body), "calls").([]any); len(calls) != 0 {
		t.Errorf("%d playground rows, want none: a bad body writes no row", len(calls))
	}
}

func TestPromptRunCommand(t *testing.T) {
	srv, _, _ := pgStart(t)
	run := []string{"prompt", "run", "support/reply-system", "--version", "1", "--op", "support.reply",
		"--var", "customer_name=Ana", "--message", "Hi"}

	out, errOut, code := srv.CLI(t, append(run, "--var", "product=Widget")...)
	if code != 0 || !strings.Contains(out, "Hello from the fake vendor.") || !strings.Contains(out, "small-1 via fake-a") ||
		!strings.Contains(out, "call ") {
		t.Fatalf("prompt run: exit %d\nstdout: %s\nstderr: %s\nwant 0, the answer and the stats line", code, out, errOut)
	}

	out, errOut, code = srv.CLI(t, run...)
	if code != 5 || !strings.Contains(out, "error: invalid: ") || !strings.Contains(out, "product") {
		t.Fatalf("prompt run without product: exit %d\nstdout: %s\nstderr: %s\nwant 5 and the invalid error naming product", code, out, errOut)
	}

	out, errOut, code = srv.CLI(t, append(run, "--var", "product=Widget", "--json")...)
	var a pgAnswer
	if err := json.Unmarshal([]byte(out), &a); code != 0 || err != nil || !strings.HasPrefix(a.Run, "playground-") ||
		len(a.Columns) != 1 || a.Columns[0].Response == nil {
		t.Fatalf("prompt run --json: exit %d (%v)\nstdout: %s\nstderr: %s\nwant 0 and the answer", code, err, out, errOut)
	}

	pgSetPlaygroundCap(t, srv, "0.000001")
	out, errOut, code = srv.CLI(t, append(run, "--var", "product=Widget")...)
	if code != 6 || !strings.Contains(out, "budget_exceeded") {
		t.Fatalf("prompt run over the cap: exit %d\nstdout: %s\nstderr: %s\nwant 6 and budget_exceeded", code, out, errOut)
	}
}
