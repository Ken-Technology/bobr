// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestAcceptanceSteps1And2 runs acceptance steps 1 and 2 through the CLI against bobr on a fresh database.
func TestAcceptanceSteps1And2(t *testing.T) {
	srv := servertest.StartEmpty(t)

	// Step 1: init prints the admin key once and saves it; status reports ready.
	var initOut struct {
		Project    string `json:"project"`
		Key        string `json:"key"`
		ConfigPath string `json:"config_path"`
	}
	mustJSON(t, srv.MustCLI(t, "init", "--project", "demo", "--json"), &initOut)
	if initOut.Project != "demo" || !strings.HasPrefix(initOut.Key, core.KeyPrefix) || len(initOut.Key) != 45 {
		t.Fatalf("init printed %+v", initOut)
	}
	wantPath := filepath.Join(srv.Home, ".config", "bobr", "config.json")
	if initOut.ConfigPath != wantPath {
		t.Fatalf("config_path = %q, want %q", initOut.ConfigPath, wantPath)
	}
	info, err := os.Stat(wantPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("config file: %v %v", info, err)
	}
	raw, _ := os.ReadFile(wantPath)
	var saved struct {
		URL string `json:"url"`
		Key string `json:"key"`
	}
	mustJSON(t, string(raw), &saved)
	if saved.URL != srv.URL || saved.Key != initOut.Key {
		t.Fatalf("config.json = %s", raw)
	}
	if _, _, code := srv.CLI(t, "init", "--project", "other"); code != 1 {
		t.Fatalf("init over an existing config: exit %d, want 1", code)
	}

	var status struct {
		Ready   bool   `json:"ready"`
		Project string `json:"project"`
	}
	mustJSON(t, srv.MustCLI(t, "status", "--json"), &status)
	if !status.Ready || status.Project != "demo" {
		t.Fatalf("status = %+v", status)
	}

	// Step 2: five commands that each exit 0, then op show. A write refuses a level the operation's own model
	// lacks, so small-1 declares low while the operation is written; a model write then drops it, which is warned
	// and never refused, so the specs checked below are the ones these steps always wrote.
	for _, args := range [][]string{
		{"vendor", "add", "fake-a", "--adapter", "openai", "--base-url", "http://127.0.0.1:9901/v1"},
		{"vendor", "add", "fake-b", "--adapter", "anthropic", "--base-url", "http://127.0.0.1:9902"},
		{"model", "add", "small-1", "--tier", "fake-a", "--tier", "fake-b", "--price-input", "1", "--price-output", "2", "--thinking-levels", "low"},
		{"group", "add", "support"},
		{"op", "add", "support.reply", "--group", "support", "--model", "small-1", "--thinking", "low", "--max-tokens", "512"},
		{"set", "model", "small-1", "--patch", `{"capabilities": null}`},
	} {
		srv.MustCLI(t, args...)
	}
	var op struct {
		Kind    string          `json:"kind"`
		Name    string          `json:"name"`
		Version int64           `json:"version"`
		Spec    json.RawMessage `json:"spec"`
	}
	mustJSON(t, srv.MustCLI(t, "op", "show", "support.reply", "--json"), &op)
	if op.Kind != "operation" || op.Name != "support.reply" || op.Version != 1 {
		t.Fatalf("op show = %+v", op)
	}
	assertSameJSON(t, op.Spec, `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"low","max_tokens":512}}`)

	// The model is routed to fake-a, then fake-b, with its price.
	obj, err := srv.Store.GetObject(context.Background(), "demo", core.KindModel, "small-1")
	if err != nil {
		t.Fatal(err)
	}
	var model core.ModelSpec
	mustJSON(t, string(obj.Spec), &model)
	want := core.ModelSpec{
		Types: []core.OperationType{core.TypeChat},
		Price: core.Price{Input: 1, Output: 2},
		Route: []core.Tier{
			{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "small-1"}}},
			{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "small-1"}}},
		},
	}
	if !reflect.DeepEqual(model, want) {
		t.Fatalf("model = %+v, want %+v", model, want)
	}

	// add is create-only: running it again is a conflict, exit 5.
	if _, _, code := srv.CLI(t, "group", "add", "support"); code != 5 {
		t.Fatalf("group add twice: exit %d, want 5", code)
	}
}

func mustJSON(t *testing.T, s string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(s), v); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, s)
	}
}

func assertSameJSON(t *testing.T, got json.RawMessage, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("got %s\nwant %s", got, want)
	}
}
