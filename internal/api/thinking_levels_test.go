// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

func TestThinkingLevelsRoute(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil) // small-1: low, medium, high; fake-a (openai) then fake-b (anthropic)

	resp, body := srv.Do(t, "GET", "/admin/v1/thinking/levels?model=small-1", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	var ans struct {
		Models []struct {
			Name    string               `json:"name"`
			Model   string               `json:"model"`
			Levels  []core.ThinkingLevel `json:"levels"`
			Vendors []struct {
				Vendor      string `json:"vendor"`
				VendorModel string `json:"vendor_model"`
				Tier        int    `json:"tier"`
				Lane        string `json:"lane"`
				Sends       []struct {
					Level core.ThinkingLevel `json:"level"`
					Sent  string             `json:"sent"`
					Word  string             `json:"word"`
					Wire  string             `json:"wire"`
				} `json:"sends"`
			} `json:"vendors"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		t.Fatal(err)
	}
	if len(ans.Models) != 1 || ans.Models[0].Model != "small-1" || len(ans.Models[0].Vendors) != 2 {
		t.Fatalf("%s", body)
	}
	if got := ans.Models[0].Levels; len(got) != 3 || got[0] != core.ThinkingLow || got[2] != core.ThinkingHigh {
		t.Errorf("levels %v", got)
	}
	a, b := ans.Models[0].Vendors[0], ans.Models[0].Vendors[1]
	if a.Vendor != "fake-a" || a.VendorModel != "small-1" || a.Tier != 1 || a.Lane != "sync" || len(a.Sends) != 6 {
		t.Errorf("fake-a: %+v", a)
	}
	if a.Sends[5].Level != core.ThinkingMax || a.Sends[5].Sent != "high" || a.Sends[5].Word != "High" || a.Sends[5].Wire != "reasoning_effort: high" {
		t.Errorf("fake-a max: %+v", a.Sends[5])
	}
	if b.Vendor != "fake-b" || b.Tier != 2 || b.Sends[2].Word != "Low" || b.Sends[2].Wire != "output_config.effort: low, thinking.type: adaptive" {
		t.Errorf("fake-b low: %+v", b.Sends[2])
	}

	// Without ?model= every chat model and family is listed: here small-1 alone.
	if resp, body := srv.Do(t, "GET", "/admin/v1/thinking/levels", ""); resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"name":"small-1"`) {
		t.Errorf("all models: %d %s", resp.StatusCode, body)
	}
	if resp, body := srv.Do(t, "GET", "/admin/v1/thinking/levels?model=nope-9", ""); resp.StatusCode != http.StatusNotFound || !strings.Contains(string(body), "not_found") {
		t.Errorf("unknown model: %d %s", resp.StatusCode, body)
	}

	out := srv.MustCLI(t, "thinking", "levels", "--model", "small-1")
	for _, want := range []string{
		"model small-1: low, medium and high",
		"  fake-a, tier 1: none -> Low, minimal -> Low, low -> Low, medium -> Medium, high -> High, max -> High",
		"  fake-b, tier 2: none -> Low, minimal -> Low, low -> Low, medium -> Medium, high -> High, max -> High",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("thinking levels: missing %q in\n%s", want, out)
		}
	}
}

// thinkingSends is what GET /admin/v1/thinking/levels?model=<name> says the entry at index entry is sent.
func thinkingSends(t *testing.T, srv *servertest.Server, name string, entry int) []map[string]string {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/thinking/levels?model="+name, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: %d %s", name, resp.StatusCode, body)
	}
	var ans struct {
		Models []struct {
			Vendors []struct {
				Sends []map[string]string `json:"sends"`
			} `json:"vendors"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &ans); err != nil || len(ans.Models) != 1 || len(ans.Models[0].Vendors) <= entry {
		t.Fatalf("%s: %v %s", name, err, body)
	}
	return ans.Models[0].Vendors[entry].Sends
}

// TestThinkingLevelsAreWhatTheVendorGets: for each level an operation asks, the level and the request field the route
// names for fake-a are the ones the vendor gets and the call's row records, and the vendor gets what it got before.
func TestThinkingLevelsAreWhatTheVendorGets(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)

	sends := thinkingSends(t, srv, "small-1", 0)
	// An operation's own level its model lacks is refused, so each level comes from the group: warned, not refused.
	srv.MustCLI(t, "op", "set", "support.reply", "--thinking", "", "--reason", "t")
	for i, l := range core.ThinkingLadder {
		srv.MustCLI(t, "set", "group", "support", "--patch", `{"settings":{"thinking":"`+string(l)+`"}}`, "--reason", "t")
		sent, row := thinkingCall(t, srv, fakeA, "support.reply")
		s := sends[i]
		if s["level"] != string(l) || s["sent"] != string(row.ThinkingSent) || s["wire"] != "reasoning_effort: "+fmt.Sprint(sent["reasoning_effort"]) {
			t.Errorf("asked %s: the route says %v; the row was sent %q and the vendor got reasoning_effort %v", l, s, row.ThinkingSent, sent["reasoning_effort"])
		}
	}
	// What the vendor gets is unchanged: max on a model whose top level is high is high, none rounds up to low.
	if sends[5]["sent"] != "high" || sends[0]["sent"] != "low" {
		t.Errorf("sends %v", sends)
	}
}

// TestThinkingLevelsFamilyAndOtherTypes: a family answers under its own name with its current model, a model that
// serves no chat is left out and is not_found by name, and the MCP tool thinking_levels gives the same answer.
func TestThinkingLevelsFamilyAndOtherTypes(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	srv.MustCLI(t, "model", "add", "embed-1", "--tier", "fake-a", "--type", "embedding", "--price-input", "0.1")
	if resp, body := srv.Do(t, "PUT", "/admin/v1/objects/family/small", `{"spec":{"catalog_family":"acme/small","current":"small-1"}}`,
		core.HeaderReason, "t"); resp.StatusCode >= 300 {
		t.Fatalf("family: %d %s", resp.StatusCode, body)
	}

	resp, body := srv.Do(t, "GET", "/admin/v1/thinking/levels", "")
	var all struct {
		Models []struct {
			Name  string `json:"name"`
			Model string `json:"model"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &all); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %v %s", resp.StatusCode, err, body)
	}
	var names []string
	for _, m := range all.Models {
		names = append(names, m.Name+"="+m.Model)
	}
	if strings.Join(names, " ") != "small=small-1 small-1=small-1" {
		t.Errorf("models %v, want the family and small-1, sorted, and no embed-1", names)
	}
	if got, want := thinkingSends(t, srv, "small", 1), thinkingSends(t, srv, "small-1", 1); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("family small sends %v, want small-1's %v", got, want)
	}
	if resp, body := srv.Do(t, "GET", "/admin/v1/thinking/levels?model=embed-1", ""); resp.StatusCode != http.StatusNotFound {
		t.Errorf("embed-1: %d %s", resp.StatusCode, body)
	}
	if out := srv.MustCLI(t, "thinking", "levels", "--model", "small"); !strings.HasPrefix(out, "family small (now model small-1): low, medium and high\n") {
		t.Errorf("thinking levels --model small:\n%s", out)
	}

	res := mcpTool(t, srv, "thinking_levels", map[string]any{"model": "small-1"})
	if res["isError"] == true || !strings.Contains(mcpText(res), "output_config.effort: low, thinking.type: adaptive") {
		t.Errorf("thinking_levels: %v", res)
	}
}
