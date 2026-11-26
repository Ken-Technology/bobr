// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat"
)

func TestCatalogRetiringRoute(t *testing.T) {
	srv := startCatalog(t, config.Config{})
	for _, bad := range []string{"0", "abc", "3651", "1.5", ""} {
		resp, body := srv.Do(t, "GET", "/admin/v1/catalog/retiring?within_days="+bad, "")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "within_days must be a whole number from 1 to 3650")
	}

	resp, body := srv.Do(t, "GET", "/admin/v1/catalog/retiring", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("no catalog data: %d %s", resp.StatusCode, body)
	}
	var empty modelcat.Retiring
	if err := json.Unmarshal(body, &empty); err != nil || empty.WithinDays != 90 || empty.Models == nil || len(empty.Models) != 0 {
		t.Fatalf("no catalog data: %s %v, want within_days 90 and models []", body, err)
	}

	// demo-v6: both acme/swift-2 offers retire in 20 days. support.pinned names swift-2, which family swift runs.
	m := startMove(t, "off", nil)
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "catalog", "demo-v6.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.dir, "demo.yaml"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if rr, err := m.Parts.Catalog.Run(context.Background(), "demo", "", modelcat.RunOptions{}); err != nil || rr.Run.Status != "ok" {
		t.Fatalf("demo-v6 run: %+v %v", rr.Run, err)
	}
	reader, _ := rolesNewKey(t, m.Server, "reader", core.RoleRead)
	resp, body = m.Do(t, "GET", "/admin/v1/catalog/retiring?within_days=30", "", rolesAs(reader)...)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("read key: %d %s", resp.StatusCode, body)
	}
	var ans modelcat.Retiring
	if err := json.Unmarshal(body, &ans); err != nil {
		t.Fatal(err)
	}
	if ans.WithinDays != 30 || len(ans.Models) != 1 {
		t.Fatalf("answer %s, want swift-2 only", body)
	}
	got := ans.Models[0]
	if got.Model != "swift-2" || got.Catalog != "acme/swift-2" || got.DaysLeft != 20 || got.Source != "offer demo-a/swift-2" {
		t.Errorf("model %+v", got)
	}
	names := map[string]bool{}
	for _, ref := range got.NamedBy {
		names[ref.Kind+" "+ref.Name] = true
		if ref.Kind == "operation" && (ref.Calls == nil || ref.SpendUSD == nil) {
			t.Errorf("operation ref %+v without its calls and spend", ref)
		}
	}
	if !names["operation support.pinned"] || !names["family swift"] {
		t.Errorf("named_by %+v, want operation support.pinned and family swift", got.NamedBy)
	}

	resp, body = m.Do(t, "GET", "/admin/v1/catalog/retiring?within_days=10", "", rolesAs(reader)...)
	if err := json.Unmarshal(body, &ans); resp.StatusCode != http.StatusOK || err != nil || len(ans.Models) != 0 {
		t.Errorf("within 10 days: %d %s, want no model", resp.StatusCode, body)
	}
}
