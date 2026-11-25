// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// verdictsAbstainC1 abstains on every question of c1 and answers c2.
const verdictsAbstainC1 = `{"verdicts":[
	{"item":"c1","answers":[
		{"question":"b2b","kind":"boolean","abstained":true},
		{"question":"size","kind":"choice","abstained":true},
		{"question":"intent","kind":"score","abstained":true}]},
	{"item":"c2","answers":[
		{"question":"b2b","kind":"boolean","boolean":true,"probability":0.9},
		{"question":"size","kind":"choice","choice":"small","confidence":0.7},
		{"question":"intent","kind":"score","score":1,"level":"medium"}]}],
	"usage":{"units":600,"unit_kind":"vendor_unit"}}`

type verdictsAnswer struct {
	CallID   string           `json:"call_id"`
	Verdicts []map[string]any `json:"verdicts"`
}

// verdictsGet reads GET /admin/v1/calls/{id}/verdicts, with the admin key unless header names another.
func verdictsGet(t *testing.T, srv *servertest.Server, callID string, header ...string) verdictsAnswer {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/calls/"+callID+"/verdicts", "", header...)
	var ans verdictsAnswer
	if err := json.Unmarshal(body, &ans); err != nil || resp.StatusCode != http.StatusOK || ans.Verdicts == nil {
		t.Fatalf("verdicts of %s: %d %v %s", callID, resp.StatusCode, err, body)
	}
	return ans
}

// verdictsWait polls the call's verdicts every 50 ms for up to 5 seconds, until it has n rows.
func verdictsWait(t *testing.T, srv *servertest.Server, callID string, n int) []map[string]any {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		ans := verdictsGet(t, srv, callID)
		if len(ans.Verdicts) == n {
			return ans.Verdicts
		}
		if time.Now().After(deadline) {
			t.Fatalf("call %s has %d verdict rows after 5 seconds, want %d: %+v", callID, len(ans.Verdicts), n, ans.Verdicts)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// verdictsCheckRow checks one row's call fields and its typed value for its kind.
func verdictsCheckRow(t *testing.T, callID, vendor string, r map[string]any) {
	t.Helper()
	if r["call_id"] != callID || r["project"] != "demo" || r["operation"] != "lead.fit" || r["vendor"] != vendor ||
		r["vendor_model"] != "judge-1" || r["probability_source"] != core.ProbabilityVendor || r["abstained"] != false {
		t.Errorf("row %+v", r)
	}
	num, hasNum := r["value_num"].(float64)
	text, hasText := r["value_text"].(string)
	switch r["kind"] {
	case core.EvalBoolean:
		if !hasNum || (num != 0 && num != 1) || hasText {
			t.Errorf("boolean row %+v", r)
		}
	case core.EvalChoice:
		if hasNum || !slices.Contains([]string{"small", "mid", "large"}, text) {
			t.Errorf("choice row %+v", r)
		}
	case core.EvalScore:
		if !hasNum || num < 0 || num > 2 || !slices.Contains([]string{"low", "medium", "high"}, text) {
			t.Errorf("score row %+v", r)
		}
	default:
		t.Errorf("row of kind %v: %+v", r["kind"], r)
	}
	created, err1 := time.Parse(time.RFC3339Nano, r["created_at"].(string))
	expires, err2 := time.Parse(time.RFC3339Nano, r["expires_at"].(string))
	if err1 != nil || err2 != nil || expires.Sub(created) != 30*24*time.Hour {
		t.Errorf("row created %v expires %v (%v %v): want 30 days", r["created_at"], r["expires_at"], err1, err2)
	}
}

// Acceptance steps 3 and 6, and the verdict rows of steps 4 and 5, through the wired verdict writer.
func TestVerdictsEndToEnd(t *testing.T) {
	srv, w1, w2 := evalRouteSetup(t, func(p *api.Parts) { p.BootstrapToken = "tok" })

	// Step 3: six rows, one per item and question, each with its kind, its typed value and source vendor.
	resp, body := evalRouteCall(t, srv, "lead.fit", evalRouteBody)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-w1" {
		t.Fatalf("step 3 call: %d %s", resp.StatusCode, body)
	}
	first := resp.Header.Get(core.HeaderCallID)
	verdictsWait(t, srv, first, 6)
	out := srv.MustCLI(t, "calls", "verdicts", first, "--json")
	if strings.Contains(out, "Acme") {
		t.Fatalf("the verdicts hold item text:\n%s", out)
	}
	var ans verdictsAnswer
	if err := json.Unmarshal([]byte(out), &ans); err != nil || ans.CallID != first || len(ans.Verdicts) != 6 {
		t.Fatalf("bobr calls verdicts --json: %v\n%s", err, out)
	}
	var pairs []string
	for _, r := range ans.Verdicts {
		verdictsCheckRow(t, first, "fake-w1", r)
		pairs = append(pairs, r["item_id"].(string)+"/"+r["question_id"].(string))
	}
	if want := []string{"c1/b2b", "c1/intent", "c1/size", "c2/b2b", "c2/intent", "c2/size"}; !slices.Equal(pairs, want) {
		t.Fatalf("pairs %v, want %v", pairs, want)
	}
	if table := srv.MustCLI(t, "calls", "verdicts", first); strings.Count(table, "\n") != 7 || !strings.HasPrefix(table, "ITEM") {
		t.Fatalf("bobr calls verdicts:\n%s", table)
	}

	// Step 4: fake-w1 answers c1 with no answers and fake-w2 answers: the rows name fake-w2.
	w1.Script(fakevendor.Reply{Body: `{"verdicts":[{"item":"c1","answers":[]}],"usage":{"units":50,"unit_kind":"vendor_unit"}}`})
	resp, body = evalRouteCall(t, srv, "lead.fit", evalRouteBody)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-w2" {
		t.Fatalf("step 4 call: %d %s", resp.StatusCode, body)
	}
	fellBack := resp.Header.Get(core.HeaderCallID)
	for _, r := range verdictsWait(t, srv, fellBack, 6) {
		verdictsCheckRow(t, fellBack, "fake-w2", r)
	}

	// Step 5: both vendors abstain on c1 and the call allows it: c1's rows are abstained with no value.
	w1.Script(fakevendor.Reply{Body: verdictsAbstainC1})
	w2.Script(fakevendor.Reply{Body: verdictsAbstainC1})
	resp, body = evalRouteCall(t, srv, "lead.fit", strings.Replace(evalRouteBody, `"extra": {}`, `"extra": {}, "allow_abstain": true`, 1))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("step 5 call: %d %s", resp.StatusCode, body)
	}
	abstained := resp.Header.Get(core.HeaderCallID)
	for _, r := range verdictsWait(t, srv, abstained, 6) {
		if r["item_id"] == "c2" {
			verdictsCheckRow(t, abstained, "fake-w1", r)
			continue
		}
		_, hasNum := r["value_num"]
		_, hasText := r["value_text"]
		if r["abstained"] != true || hasNum || hasText || r["kind"] == nil {
			t.Errorf("abstained row %+v", r)
		}
	}

	// Step 6: a sensitive operation answers 200, writes a sensitive ledger row and no verdicts. The writer keeps
	// order, so once the next call's rows are stored, any of the sensitive call's would be too.
	srv.MustCLI(t, "group", "add", "support")
	srv.MustCLI(t, "op", "add", "lead.private", "--group", "support", "--type", "evaluation", "--model", "judge-1", "--sensitive")
	resp, body = evalRouteCall(t, srv, "lead.private", evalRouteBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("step 6 call: %d %s", resp.StatusCode, body)
	}
	private := resp.Header.Get(core.HeaderCallID)
	if rows := embedAttempts(t, srv, private); len(rows) != 1 || !rows[0].Sensitive {
		t.Fatalf("step 6 ledger rows %+v", rows)
	}
	resp, body = evalRouteCall(t, srv, "lead.fit", evalRouteBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the call after step 6: %d %s", resp.StatusCode, body)
	}
	verdictsWait(t, srv, resp.Header.Get(core.HeaderCallID), 6)
	out = srv.MustCLI(t, "calls", "verdicts", private, "--json")
	if err := json.Unmarshal([]byte(out), &ans); err != nil || ans.CallID != private || len(ans.Verdicts) != 0 {
		t.Fatalf("step 6 verdicts: %v\n%s", err, out)
	}
	if got := srv.MustCLI(t, "calls", "verdicts", private); got != "no verdicts\n" {
		t.Fatalf("step 6 table %q", got)
	}

	// Another project's key reads an empty list for the first call, as does an id that is no UUID.
	resp, body = srv.Do(t, "POST", "/admin/v1/projects", `{"name":"other"}`, "Authorization", "Bearer tok")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("project other: %d %s", resp.StatusCode, body)
	}
	otherKey, _ := decode(t, body)["key"].(string)
	if got := verdictsGet(t, srv, first, "Authorization", "Bearer "+otherKey); got.CallID != first || len(got.Verdicts) != 0 {
		t.Fatalf("another project reads %+v", got)
	}
	if got := verdictsGet(t, srv, "not-a-uuid"); len(got.Verdicts) != 0 {
		t.Fatalf("not-a-uuid reads %+v", got)
	}
}
