// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// upstreamLines is out's lines with each run of spaces made one.
func upstreamLines(out string) []string {
	var lines []string
	for _, l := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		lines = append(lines, strings.Join(strings.Fields(l), " "))
	}
	return lines
}

// The upstream commands against a real server: set rules for the project and a vendor and read them back, list
// what a vendor lists, add a model from it, and read each model's state and the stats.
func TestUpstreamCLI(t *testing.T) {
	srv := startCatalog(t, config.Config{})
	a := fakevendor.Start(t)
	srv.RegisterSlice(t, a, nil)

	if out := srv.MustCLI(t, "upstream", "set", "price_change", "auto"); !strings.Contains(out, "settings project is now version") {
		t.Fatalf("upstream set price_change auto printed %q", out)
	}
	srv.MustCLI(t, "upstream", "set", "new_model", "ignore", "--vendor", "fake-a")
	srv.MustCLI(t, "upstream", "set", "new_version", "auto", "--vendor", "fake-a")
	srv.MustCLI(t, "upstream", "set", "new_version", "default", "--vendor", "fake-a")
	if got, want := upstreamLines(srv.MustCLI(t, "upstream", "rules")), []string{
		"SCOPE PRICE_CHANGE NEW_VERSION NEW_MODEL LIMITS_CHANGE",
		"project auto ask ask ask",
		"vendor fake-a - - ignore -",
	}; !slices.Equal(got, want) {
		t.Errorf("upstream rules printed %q, want %q", got, want)
	}
	var vendor struct {
		Spec struct {
			Upstream map[string]string `json:"upstream"`
		} `json:"spec"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "get", "vendor", "fake-a", "--json")), &vendor); err != nil ||
		!maps.Equal(vendor.Spec.Upstream, map[string]string{"new_model": "ignore"}) {
		t.Errorf("fake-a's upstream %v %v, want new_model ignore only: default removed new_version", vendor.Spec.Upstream, err)
	}
	if _, errOut, code := srv.CLI(t, "upstream", "set", "price", "auto"); code == 0 || !strings.Contains(errOut, "kind must be price_change") {
		t.Errorf("a bad kind: exit %d, stderr %q", code, errOut)
	}
	res := mcpTool(t, srv.Server, "upstream_rules", map[string]any{})
	var tool, want any
	_ = json.Unmarshal([]byte(`{"project":{"price_change":"auto","new_version":"ask","new_model":"ask","limits_change":"ask"},`+
		`"vendors":[{"vendor":"fake-a","new_model":"ignore"}]}`), &want)
	if err := json.Unmarshal([]byte(mcpText(res)), &tool); err != nil || res["isError"] != false || !reflect.DeepEqual(tool, want) {
		t.Errorf("upstream_rules tool: %v %s", res["isError"], mcpText(res))
	}

	// fake-a is on the openai adapter with no catalog block, so the vendors source lists it.
	setList(a, "small-1-1214")
	srv.syncCLI(t, "vendors")
	if got, want := upstreamLines(srv.MustCLI(t, "vendor", "models", "fake-a")), []string{
		"ID MODEL STATUS PRICE CONTEXT",
		"small-1-1214 - new - -",
	}; !slices.Equal(got, want) {
		t.Errorf("vendor models printed %q, want %q", got, want)
	}
	if got, want := upstreamLines(srv.MustCLI(t, "vendor", "add-models", "fake-a", "--id", "small-1-1214", "--from", "small-1")), []string{
		"MODEL ID PRICE",
		"small-1-1214 small-1-1214 not confirmed",
	}; !slices.Equal(got, want) {
		t.Errorf("vendor add-models printed %q, want %q", got, want)
	}
	out := upstreamLines(srv.MustCLI(t, "upstream", "models"))
	for _, want := range []string{"MODEL STATE PRICE NEWER/RETIRES", "small-1 up_to_date set by hand -",
		"small-1-1214 up_to_date not confirmed at fake-a -"} {
		if !slices.Contains(out, want) {
			t.Errorf("upstream models printed %q, want a line %q", out, want)
		}
	}
	if got, want := upstreamLines(srv.MustCLI(t, "upstream", "stats")), []string{
		"Last 30 days:",
		"KIND SEEN WAITING APPLIED AUTO DISMISSED BY_BOBR UNDONE",
		"price_change 0 0 0 0 0 0 0",
		"new_version 0 0 0 0 0 0 0",
		"new_model 0 0 0 0 0 0 0",
		"limits_change 0 0 0 0 0 0 0",
	}; !slices.Equal(got, want) {
		t.Errorf("upstream stats printed %q, want %q", got, want)
	}
}
