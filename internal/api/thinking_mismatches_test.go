// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"testing"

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
	const msg = "operation support.plain asks for thinking max, but model small-1 has only low, medium and high: it is sent high"
	if m.Kind != core.KindOperation || m.Name != "support.plain" || m.Variant != "" || m.Level != core.ThinkingMax ||
		m.LevelFrom != "group plain" || m.Model != "small-1" || m.Family != "" || m.ModelFrom != "operation support.plain" ||
		m.OwnLevel || !m.OwnModel || len(m.Levels) != 3 || m.Nearest != "high" || m.Message != msg {
		t.Errorf("row: %+v", m)
	}
	if len(m.Sent) != 2 || m.Sent[0].Vendor != "fake-a" || m.Sent[0].VendorModel != "small-1" || m.Sent[0].Tier != 1 ||
		m.Sent[0].Level != "high" || m.Sent[1].Vendor != "fake-b" || m.Sent[1].VendorModel != "small-1" || m.Sent[1].Tier != 2 ||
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
	const msg = "override t0 asks for thinking high, but model large-1 has no thinking control: no level is sent"
	want := map[string]string{"kind": `"override"`, "name": `"t0"`, "variant": `""`, "level": `"high"`,
		"level_from": `"group plain"`, "model": `"large-1"`, "family": `""`, "model_from": `"override t0"`,
		"own_level": `false`, "own_model": `true`, "levels": `[]`, "nearest": `""`,
		"sent": `[{"vendor":"fake-a","vendor_model":"large-1","tier":1,"level":""}]`, "message": `"` + msg + `"`}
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
