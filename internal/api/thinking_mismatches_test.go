// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestThinkingMismatchesRoute: a level a group gives an operation whose model lacks it is listed with what is sent;
// an operation whose model has its level is not.
func TestThinkingMismatchesRoute(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil) // small-1: low, medium, high; support.reply asks low

	resp, body := srv.Do(t, "GET", "/admin/v1/thinking/mismatches", "")
	var clean struct {
		Mismatches []json.RawMessage `json:"mismatches"`
	}
	if err := json.Unmarshal(body, &clean); resp.StatusCode != http.StatusOK || err != nil || clean.Mismatches == nil || len(clean.Mismatches) != 0 {
		t.Fatalf("clean registry: %d %s (want an empty list, not null)", resp.StatusCode, body)
	}
	if out := srv.MustCLI(t, "thinking", "mismatches"); out != "no setting asks for a thinking level its model lacks\n" {
		t.Errorf("clean CLI: %q", out)
	}

	// A group level reaches support.plain, on small-1, which has no max. (A group write is never refused.)
	srv.MustCLI(t, "group", "add", "plain", "--thinking", "max")
	srv.MustCLI(t, "op", "add", "support.plain", "--group", "plain", "--model", "small-1")

	resp, body = srv.Do(t, "GET", "/admin/v1/thinking/mismatches", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	var ans struct {
		Mismatches []struct {
			Kind      core.Kind            `json:"kind"`
			Name      string               `json:"name"`
			Variant   string               `json:"variant"`
			Level     core.ThinkingLevel   `json:"level"`
			LevelFrom string               `json:"level_from"`
			Model     string               `json:"model"`
			Family    string               `json:"family"`
			ModelFrom string               `json:"model_from"`
			OwnLevel  bool                 `json:"own_level"`
			OwnModel  bool                 `json:"own_model"`
			Levels    []core.ThinkingLevel `json:"levels"`
			Nearest   string               `json:"nearest"`
			Sent      []struct {
				Vendor      string `json:"vendor"`
				VendorModel string `json:"vendor_model"`
				Tier        int    `json:"tier"`
				Level       string `json:"level"`
			} `json:"sent"`
			Message string `json:"message"`
		} `json:"mismatches"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		t.Fatal(err)
	}
	if len(ans.Mismatches) != 1 {
		t.Fatalf("mismatches: %s", body)
	}
	m := ans.Mismatches[0]
	const msg = "operation support.plain takes thinking max from group plain, but model small-1 has only low, medium and high: it is sent high"
	if m.Kind != core.KindOperation || m.Name != "support.plain" || m.Variant != "" || m.Level != core.ThinkingMax ||
		m.LevelFrom != "group plain" || m.Model != "small-1" || m.Family != "" || m.ModelFrom != "operation support.plain" ||
		m.OwnLevel || !m.OwnModel || len(m.Levels) != 3 || m.Nearest != "high" || m.Message != msg {
		t.Errorf("row: %+v", m)
	}
	if len(m.Sent) != 2 || m.Sent[0].Vendor != "fake-a" || m.Sent[0].VendorModel != "small-1" || m.Sent[0].Tier != 0 ||
		m.Sent[0].Level != "high" || m.Sent[1].Vendor != "fake-b" || m.Sent[1].VendorModel != "small-1" || m.Sent[1].Tier != 1 ||
		m.Sent[1].Level != "high" {
		t.Errorf("sent: %+v", m.Sent)
	}
	if out := srv.MustCLI(t, "thinking", "mismatches"); out != msg+"\n" {
		t.Errorf("CLI: %q", out)
	}
}

// TestThinkingMismatchesNoControl: an override that runs a model with no thinking control, under an operation whose
// group sets a level, is listed with no levels (an empty list, not null), no nearest level and nothing sent.
func TestThinkingMismatchesNoControl(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	srv.MustCLI(t, "model", "add", "large-1", "--tier", "fake-a", "--price-input", "1", "--price-output", "2")
	srv.MustCLI(t, "group", "add", "plain", "--thinking", "high")
	srv.MustCLI(t, "op", "add", "support.plain", "--group", "plain", "--model", "small-1")
	srv.MustCLI(t, "override", "add", "t0", "--tenant", "t0", "--op", "support.plain", "--model", "large-1")

	resp, body := srv.Do(t, "GET", "/admin/v1/thinking/mismatches", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	var ans struct {
		Mismatches []map[string]json.RawMessage `json:"mismatches"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		t.Fatal(err)
	}
	if len(ans.Mismatches) != 1 {
		t.Fatalf("mismatches: %s", body)
	}
	const msg = "override t0 takes thinking high from group plain, but model large-1 has no thinking control: no level is sent"
	want := map[string]string{"kind": `"override"`, "name": `"t0"`, "variant": `""`, "level": `"high"`,
		"level_from": `"group plain"`, "model": `"large-1"`, "family": `""`, "model_from": `"override t0"`,
		"own_level": `false`, "own_model": `true`, "levels": `[]`, "nearest": `""`,
		"sent": `[{"vendor":"fake-a","vendor_model":"large-1","tier":0,"level":""}]`, "message": `"` + msg + `"`}
	row := ans.Mismatches[0]
	for k, v := range want {
		if string(row[k]) != v {
			t.Errorf("%s: %s, want %s", k, row[k], v)
		}
	}
	if len(row) != len(want) {
		t.Errorf("fields: %s", body)
	}
	if out := srv.MustCLI(t, "thinking", "mismatches"); out != msg+"\n" {
		t.Errorf("CLI: %q", out)
	}
}

// TestThinkingMismatchesVariantsAndFamily: each variant of an operation is its own row, in variant order. A variant's
// own level counts as the object's own; a family is answered as the model it runs now, with the family's name.
func TestThinkingMismatchesVariantsAndFamily(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	srv.MustCLI(t, "model", "add", "large-1", "--tier", "fake-a", "--price-input", "1", "--price-output", "2",
		"--thinking-levels", "low,high")
	srv.MustCLI(t, "set", "family", "large", "--spec", `{"catalog_family":"acme/large","current":"large-1"}`, "--reason", "r")
	// A write may not set a level its model lacks, so variant a's max is stored the way one comes to exist: small-1
	// has max while agents.plan is written, then stops declaring it.
	srv.MustCLI(t, "set", "model", "small-1", "--patch", `{"capabilities":{"thinking_levels":["low","medium","high","max"]}}`, "--reason", "r")
	srv.MustCLI(t, "set", "operation", "agents.plan", "--spec", `{"group":"support","type":"chat",
		"settings":{"model":"small-1","thinking":"medium"},
		"variants":[{"name":"b","weight":50,"settings":{"model":"large"}},{"name":"a","weight":50,"settings":{"thinking":"max"}}]}`,
		"--reason", "r")
	srv.MustCLI(t, "set", "model", "small-1", "--patch", `{"capabilities":{"thinking_levels":["low","medium","high"]}}`, "--reason", "r")

	resp, body := srv.Do(t, "GET", "/admin/v1/thinking/mismatches", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	var ans struct {
		Mismatches []map[string]json.RawMessage `json:"mismatches"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		t.Fatal(err)
	}
	const msgA = "operation agents.plan variant a asks for thinking max, but model small-1 has only low, medium and high: it is sent high"
	const msgB = "operation agents.plan variant b asks for thinking medium, but family large (now model large-1) has only low and high: it is sent high"
	want := []map[string]string{
		{"kind": `"operation"`, "name": `"agents.plan"`, "variant": `"a"`, "level": `"max"`, "level_from": `"variant a"`,
			"model": `"small-1"`, "family": `""`, "model_from": `"operation agents.plan"`, "own_level": `true`, "own_model": `true`,
			"levels": `["low","medium","high"]`, "nearest": `"high"`,
			"sent":    `[{"vendor":"fake-a","vendor_model":"small-1","tier":0,"level":"high"},{"vendor":"fake-b","vendor_model":"small-1","tier":1,"level":"high"}]`,
			"message": `"` + msgA + `"`},
		{"kind": `"operation"`, "name": `"agents.plan"`, "variant": `"b"`, "level": `"medium"`, "level_from": `"operation agents.plan"`,
			"model": `"large-1"`, "family": `"large"`, "model_from": `"variant b"`, "own_level": `true`, "own_model": `true`,
			"levels": `["low","high"]`, "nearest": `"high"`,
			"sent":    `[{"vendor":"fake-a","vendor_model":"large-1","tier":0,"level":"high"}]`,
			"message": `"` + msgB + `"`},
	}
	if len(ans.Mismatches) != len(want) {
		t.Fatalf("mismatches: %s", body)
	}
	for i, w := range want {
		for k, v := range w {
			if got := string(ans.Mismatches[i][k]); got != v {
				t.Errorf("row %d %s: %s, want %s", i, k, got, v)
			}
		}
	}
	if out := srv.MustCLI(t, "thinking", "mismatches"); out != msgA+"\n"+msgB+"\n" {
		t.Errorf("CLI: %q", out)
	}
}

// TestThinkingMismatchesMCPAndProject: the MCP tool answers the route's rows; another project's key sees only its
// own project, and a deleted operation leaves the list.
func TestThinkingMismatchesMCPAndProject(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.BootstrapToken = "tok" })
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	srv.MustCLI(t, "group", "add", "plain", "--thinking", "max")
	srv.MustCLI(t, "op", "add", "support.plain", "--group", "plain", "--model", "small-1")

	_, body := srv.Do(t, "GET", "/admin/v1/thinking/mismatches", "")
	var route, tool any
	if err := json.Unmarshal(body, &route); err != nil {
		t.Fatal(err)
	}
	text := mcpText(mcpTool(t, srv, "thinking_mismatches", map[string]any{}))
	if err := json.Unmarshal([]byte(text), &tool); err != nil {
		t.Fatalf("tool answer: %v: %s", err, text)
	}
	if !reflect.DeepEqual(route, tool) || !strings.Contains(text, "support.plain") {
		t.Errorf("tool %s, route %s", text, body)
	}

	resp, body := srv.Do(t, "POST", "/admin/v1/projects", `{"name":"other"}`, "Authorization", "Bearer tok")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("project other: %d %s", resp.StatusCode, body)
	}
	otherAdmin, _ := decode(t, body)["key"].(string)
	resp, body = srv.Do(t, "GET", "/admin/v1/thinking/mismatches", "", "Authorization", "Bearer "+otherAdmin)
	if resp.StatusCode != http.StatusOK || string(body) != `{"mismatches":[]}`+"\n" && string(body) != `{"mismatches":[]}` {
		t.Errorf("other project: %d %s", resp.StatusCode, body)
	}

	srv.MustCLI(t, "delete", "operation", "support.plain", "--reason", "r")
	if out := srv.MustCLI(t, "thinking", "mismatches"); out != "no setting asks for a thinking level its model lacks\n" {
		t.Errorf("after delete: %q", out)
	}
}

// TestThinkingMismatchesCallStillRounds: listing a mismatch changes nothing a call does. The call still rounds the
// level its model lacks, and what the vendor gets is what the row's sent says.
func TestThinkingMismatchesCallStillRounds(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	srv.MustCLI(t, "group", "add", "plain", "--thinking", "max")
	srv.MustCLI(t, "op", "add", "support.plain", "--group", "plain", "--model", "small-1")
	if out := srv.MustCLI(t, "thinking", "mismatches"); !strings.HasSuffix(out, ": it is sent high\n") {
		t.Fatalf("CLI: %q", out)
	}

	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"messages":[{"role":"user","content":"Say hi"}]}`,
		"Content-Type", "application/json", "X-Bobr-Operation", "support.plain")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("call: %d %s", resp.StatusCode, body)
	}
	var sent map[string]any
	got := fakeA.Requests()
	if len(got) != 1 || json.Unmarshal(got[0].Body, &sent) != nil || sent["reasoning_effort"] != "high" {
		t.Fatalf("vendor requests: %+v", got)
	}
	var list struct {
		Calls []core.CallRow `json:"calls"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "calls", "list", "--op", "support.plain", "--json")), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Calls) != 1 || list.Calls[0].ThinkingAsked != core.ThinkingMax || list.Calls[0].ThinkingSent != core.ThinkingHigh {
		t.Errorf("calls: %+v", list.Calls)
	}
}
