// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"math"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

const importPath = "/admin/v1/catalog/models/acme/swift-1/import"

// importServer is demo-v1 synced from a file source, the slice registered, and fake-a bound to demo-a listing
// swift-1 and swift-2, both matched by a vendors sync. fake-b lists nothing.
func importServer(t *testing.T) *catalogServer {
	t.Helper()
	srv, v := vendorSlice(t)
	setList(v, "swift-1", "swift-2")
	if res := srv.syncCLI(t, "vendors"); len(res.Runs) != 1 || res.Runs[0].Status != "ok" || res.Runs[0].Counts["matched"] != 2 {
		t.Fatalf("vendors run %+v", res.Runs)
	}
	return srv
}

// importWrite is the answer of an import: the written model and its change.
type importWrite struct {
	Object core.Object `json:"object"`
	Change core.Change `json:"change"`
}

func importDecode(t *testing.T, body []byte) (importWrite, core.ModelSpec) {
	t.Helper()
	var w importWrite
	if err := json.Unmarshal(body, &w); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	var spec core.ModelSpec
	if err := json.Unmarshal(w.Object.Spec, &spec); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return w, spec
}

// importWant checks the spec of swift-1 imported on fake-a.
func importWant(t *testing.T, spec core.ModelSpec) {
	t.Helper()
	p := spec.Price
	if spec.Catalog != "acme/swift-1" || spec.Family != "" || !slices.Equal(spec.Types, []core.OperationType{core.TypeChat}) {
		t.Errorf("catalog %q, family %q, types %v", spec.Catalog, spec.Family, spec.Types)
	}
	if want := []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "swift-1"}}}}; !reflect.DeepEqual(spec.Route, want) {
		t.Errorf("route %+v, want fake-a=swift-1", spec.Route)
	}
	if _, err := time.Parse(time.DateOnly, p.AsOf); err != nil || p.Input != 1 || p.Output != 4 || p.Source != "catalog" ||
		p.SourceURL != "https://example.com/acme/catalog" {
		t.Errorf("price %+v, want 1 and 4 from the catalog, with its URL and date", p)
	}
	c := spec.Capabilities
	if !slices.Equal(c.ThinkingLevels, []core.ThinkingLevel{core.ThinkingLow, core.ThinkingMedium, core.ThinkingHigh}) || !c.Tools ||
		!c.JSONSchema || !c.Streaming || c.ContextWindow != 128000 || c.MaxOutputTokens != 8192 {
		t.Errorf("capabilities %+v", c)
	}
}

func TestCatalogImportWritesOneModel(t *testing.T) {
	srv := importServer(t)
	key, _ := rolesNewKey(t, srv.Server, "importer", core.RoleChange)
	resp, body := srv.Do(t, "POST", importPath, `{"name": "swift-1", "tiers": [["fake-a"]]}`,
		"Authorization", "Bearer "+key, core.HeaderReason, "demo", core.HeaderOnBehalf, "DEMO-1")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("import: %d %s", resp.StatusCode, body)
	}
	w, spec := importDecode(t, body)
	importWant(t, spec)
	if o, c := w.Object, w.Change; o.Kind != core.KindModel || o.Name != "swift-1" || o.Version != 1 || c.ID == 0 ||
		c.Actor != "importer" || c.ActorKind != "key" || c.Reason != "demo" || c.OnBehalfOf != "DEMO-1" {
		t.Errorf("object %+v, change %+v", o, c)
	}

	resp, body = srv.Do(t, "GET", "/admin/v1/objects/model/swift-1", "")
	var obj core.Object
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &obj) != nil || obj.Version != 1 {
		t.Fatalf("get model swift-1: %d %s", resp.StatusCode, body)
	}
	var stored core.ModelSpec
	if err := json.Unmarshal(obj.Spec, &stored); err != nil || !reflect.DeepEqual(stored, spec) {
		t.Errorf("stored spec %+v (%v), want the answered one", stored, err)
	}
	var audit struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "audit", "list", "--kind", "model", "--name", "swift-1", "--json")), &audit); err != nil {
		t.Fatal(err)
	}
	if len(audit.Changes) != 1 || audit.Changes[0].ID != w.Change.ID {
		t.Errorf("audit list: %+v, want the one change", audit.Changes)
	}
}

// The acceptance check: a person imports swift-1 with the CLI, and the estimator covers the move from swift-2.
func TestCatalogImportAcceptance(t *testing.T) {
	srv := importServer(t)
	srv.MustCLI(t, "set", "model", "swift-2", "--spec", `{"catalog": "acme/swift-2", "types": ["chat"], "price": {"input": 2, "output": 8},
		"capabilities": {"thinking_levels": ["low", "medium", "high"]}, "route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "swift-2"}]}]}`,
		"--reason", "r")
	srv.MustCLI(t, "op", "set", "support.reply", "--model", "swift-2", "--reason", "r")
	for i := range 4 {
		resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"messages":[{"role":"user","content":"hi"}]}`, core.HeaderOperation, "support.reply")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("call %d: %d %s", i, resp.StatusCode, body)
		}
	}
	srv.Settle(t)

	if out := srv.MustCLI(t, "model", "import", "swift-1", "acme/swift-1", "--tier", "fake-a", "--reason", "demo", "--dry-run"); out !=
		"dry run: model swift-1 would be version 1; nothing was written\n" {
		t.Errorf("dry run printed %q", out)
	}
	if out := srv.MustCLI(t, "model", "import", "swift-1", "acme/swift-1", "--tier", "fake-a", "--reason", "demo"); !strings.HasPrefix(out,
		"model swift-1 is now version 1 (change ") {
		t.Errorf("import printed %q", out)
	}
	var obj core.Object
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "get", "model", "swift-1", "--json")), &obj); err != nil {
		t.Fatal(err)
	}
	var spec core.ModelSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		t.Fatal(err)
	}
	importWant(t, spec)

	srv.clock.Add(time.Minute) // the catalog's clock stands still: move it past the calls
	var e core.Estimate
	out := srv.MustCLI(t, "catalog", "estimate", "--from", "swift-2", "--to", "swift-1", "--json")
	if err := json.Unmarshal([]byte(out), &e); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if e.Calls != 4 || e.Basis != "4 calls over 1 day on 1 operation" || e.DeltaPercent == nil || math.Abs(*e.DeltaPercent+50) > 1e-9 {
		t.Errorf("estimate %s, want the 4 swift-2 calls at half the price", out)
	}
}

func TestCatalogImportDryRunWritesNothing(t *testing.T) {
	srv := importServer(t)
	resp, body := srv.Do(t, "POST", importPath+"?dry_run=true", `{"name": "swift-1", "tiers": [["fake-a"]]}`, core.HeaderReason, "demo")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dry run: %d %s", resp.StatusCode, body)
	}
	w, spec := importDecode(t, body)
	importWant(t, spec)
	if w.Change.ID != 0 || w.Change.Name != "swift-1" || w.Change.Version != 1 || len(w.Change.After) == 0 {
		t.Errorf("change %+v, want the change a write would make, id 0", w.Change)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/objects/model/swift-1", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "")
}

func TestCatalogImportRefuses(t *testing.T) {
	srv := importServer(t)
	resp, body := srv.Do(t, "POST", importPath, `{"name": "swift-1", "tiers": [["fake-a"]]}`, core.HeaderReason, longNote)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", tooLongNote)
	resp, body = srv.Do(t, "POST", importPath, `{"name": "swift-1", "tiers": [["fake-a"]], "family": "swift"}`, core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	resp, body = srv.Do(t, "POST", importPath, `{"name": "swift-1", "tiers": [["fake-a"]]`, core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	resp, body = srv.Do(t, "POST", "/admin/v1/catalog/models/acme/swift-9/import", `{"name": "swift-9", "tiers": [["fake-a"]]}`,
		core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "catalog model acme/swift-9 does not exist: find one with bobr catalog search")
	resp, body = srv.Do(t, "POST", importPath, `{"name": "swift-1", "tiers": [["fake-a"], ["fake-b"]]}`, core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusBadRequest, "invalid",
		"fake-b does not list acme/swift-1: run bobr catalog sync --source vendors, or add the model by hand with bobr model add")
	resp, body = srv.Do(t, "POST", importPath, `{"name": "small-1", "tiers": [["fake-a"]]}`, core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusConflict, "conflict", "model small-1 exists; import makes a new model: pick another name")

	resp, body = srv.Do(t, "POST", importPath, `{"name": "swift-1", "tiers": [["fake-a"]]}`, core.HeaderReason, "r")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("first import: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "POST", importPath, `{"name": "swift-1", "tiers": [["fake-a"]]}`, core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusConflict, "conflict", "model swift-1 exists; import makes a new model: pick another name")
	if _, stderr, code := srv.CLI(t, "model", "import", "swift-1", "swift-1", "--tier", "fake-a", "--reason", "r"); code == 0 ||
		stderr == "" {
		t.Errorf("model import with no lab: exit %d, %q", code, stderr)
	}
}

func TestCatalogImportNeedsChange(t *testing.T) {
	srv := importServer(t)
	read, _ := rolesNewKey(t, srv.Server, "reader", core.RoleRead)
	change, _ := rolesNewKey(t, srv.Server, "changer", core.RoleChange)
	resp, body := srv.Do(t, "POST", importPath, `{"name": "swift-1", "tiers": [["fake-a"]]}`, "Authorization", "Bearer "+read,
		core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = srv.Do(t, "POST", importPath, `{"name": "swift-1", "tiers": [["fake-a"]]}`, "Authorization", "Bearer "+change,
		core.HeaderReason, "r", core.HeaderOnBehalf, "OPS-1")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("change key: %d %s", resp.StatusCode, body)
	}
}
