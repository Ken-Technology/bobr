// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// Acceptance step 7, in part: an Anthropic vendor's list matches identities by their offers.
func TestAnthropicListingStep7(t *testing.T) {
	srv := startCatalog(t, config.Config{})
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "catalog", "demo-v2.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srv.dir, "demo.yaml"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	srv.demoSource(t)
	a, b := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, a, b)
	srv.MustCLI(t, "vendor", "key", "set", "fake-b", "--value", "sk-fake-b")
	b.Key = "sk-fake-b"
	srv.MustCLI(t, "set", "vendor", "fake-b", "--patch", `{"catalog": {"provider": "demo-b"}}`, "--reason", "t")
	setList(b, "swift-3")

	res := srv.syncCLI(t, "vendors")
	if len(res.Runs) != 1 || res.Runs[0].Status != "ok" || res.Runs[0].Counts["matched"] != 1 || res.Runs[0].Counts["failed_vendors"] != 0 {
		t.Fatalf("vendors run %+v", res.Runs)
	}
	got := srv.listings(t, "--vendor", "fake-b")
	if len(got) != 1 || got[0].VendorModel != "swift-3" || got[0].ModelID != "acme/swift-3" || got[0].MatchedBy != "offer" {
		t.Fatalf("fake-b listings %+v, want swift-3 on acme/swift-3 matched by offer", got)
	}
	var facts map[string]string
	if err := json.Unmarshal(got[0].Facts, &facts); err != nil || len(facts) != 1 || facts["status"] != "ga" {
		t.Fatalf("swift-3 facts %s, want status ga only", got[0].Facts)
	}
	reqs := b.Requests()
	if len(reqs) != 1 || reqs[0].Method != "GET" || reqs[0].Path != "/v1/models" || reqs[0].Header.Get("anthropic-version") != "2023-06-01" ||
		reqs[0].Header.Get("x-api-key") != "sk-fake-b" {
		t.Fatalf("fake-b requests %+v, want one GET /v1/models with anthropic-version and the key", reqs)
	}
}

// A vendor that lists lab ids with a fixed prefix and suffix matches through its declared template.
func TestTemplateVendorStep(t *testing.T) {
	srv := startCatalog(t, config.Config{})
	srv.demoSource(t)
	a := fakevendor.Start(t)
	srv.RegisterSlice(t, a, nil)
	srv.MustCLI(t, "set", "vendor", "fake-a", "--patch",
		`{"catalog": {"provider": "demo-x", "templates": [{"labs": ["acme"], "template": "acme.{model}-v1"}]}}`, "--reason", "t")
	setList(a, "acme.swift-2-v1", "acme.swift-9-v1")

	res := srv.syncCLI(t, "vendors")
	if len(res.Runs) != 1 || res.Runs[0].Status != "ok" || res.Runs[0].Counts["matched"] != 1 || res.Runs[0].Counts["unmatched"] != 1 {
		t.Fatalf("vendors run %+v", res.Runs)
	}
	got := srv.listings(t, "--vendor", "fake-a")
	if len(got) != 2 || got[0].VendorModel != "acme.swift-2-v1" || got[0].ModelID != "acme/swift-2" || got[0].MatchedBy != "template" ||
		got[1].VendorModel != "acme.swift-9-v1" || got[1].ModelID != "" {
		t.Fatalf("fake-a listings %+v, want acme.swift-2-v1 on acme/swift-2 matched by template and acme.swift-9-v1 unmatched", got)
	}
	open := openUnmatched(t, srv)
	if _, ok := open["fake-a/acme.swift-2-v1"]; ok || len(open) != 1 || open["fake-a/acme.swift-9-v1"] != "no rule matched" {
		t.Fatalf("open unmatched items %v, want only acme.swift-9-v1", open)
	}
}
