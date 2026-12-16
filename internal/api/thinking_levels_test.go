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
