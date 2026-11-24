// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

const familySwift = `{"catalog_family":"acme/swift","current":"small-1","follow":"latest"}`

// A family is a registry kind like any other: the generic commands write, read, list and export it.
func TestFamilyGenericCommands(t *testing.T) {
	srv := refsSlice(t)
	if _, stderr, code := srv.CLI(t, "set", "family", "swift", "--spec", familySwift, "--reason", "r"); code != 0 {
		t.Fatalf("set family: exit %d: %s", code, stderr)
	}

	var obj core.Object
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "get", "family", "swift", "--json")), &obj); err != nil {
		t.Fatal(err)
	}
	if obj.Kind != core.KindFamily || obj.Name != "swift" || !sameJSON(t, decodeAny(t, obj.Spec), familySwift) {
		t.Fatalf("get family swift: %+v %s", obj, obj.Spec)
	}

	var objs []core.Object
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "list", "family", "--json")), &objs); err != nil || len(objs) != 1 {
		t.Fatalf("list family --json: %v %+v", err, objs)
	}

	if out := srv.MustCLI(t, "export"); !strings.Contains(out, "kind: family") || !strings.Contains(out, "name: swift") {
		t.Fatalf("export has no family swift:\n%s", out)
	}
	type doc struct {
		Kind core.Kind `json:"kind"`
		Name string    `json:"name"`
	}
	var docs []doc
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "export", "--json")), &docs); err != nil {
		t.Fatal(err)
	}
	family := slices.IndexFunc(docs, func(d doc) bool { return d.Kind == core.KindFamily && d.Name == "swift" })
	if family < 0 {
		t.Fatalf("export --json has no family swift: %+v", docs)
	}
	for i, d := range docs {
		if d.Kind == core.KindModel && i > family {
			t.Errorf("export writes model %s after family swift: %+v", d.Name, docs)
		}
	}
}

// A family whose current names a model that does not exist is refused, on the API and in the CLI.
func TestFamilyMissingModelRefused(t *testing.T) {
	srv := refsSlice(t)
	const want = "family swift names model swift-9, which does not exist"
	spec := `{"catalog_family":"acme/swift","current":"swift-9"}`
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/family/swift", `{"spec":`+spec+`}`, core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	if msg, _ := at(decode(t, body), "error", "message").(string); !strings.Contains(msg, want) {
		t.Fatalf("message %q does not hold %q", msg, want)
	}
	if _, stderr, code := srv.CLI(t, "set", "family", "swift", "--spec", spec, "--reason", "r"); code == 0 || !strings.Contains(stderr, want) {
		t.Fatalf("set family: exit %d, stderr %q", code, stderr)
	}
}

// A model a family runs cannot be deleted.
func TestModelRunByFamilyCannotBeDeleted(t *testing.T) {
	srv := refsSlice(t)
	srv.MustCLI(t, "set", "family", "swift", "--spec", familySwift, "--reason", "r")
	resp, body := srv.Do(t, "DELETE", "/admin/v1/objects/model/small-1", "", core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusConflict, "conflict", "")
	if msg, _ := at(decode(t, body), "error", "message").(string); !strings.Contains(msg, "is still used by") || !strings.Contains(msg, "family swift") {
		t.Fatalf("message %q does not name family swift as a user", msg)
	}
}

// A change key writes an unlocked family, and never a locked one: not to lock it, not to change it, not to unlock it.
func TestLockedFamilyNeedsAdmin(t *testing.T) {
	srv := refsSlice(t)
	change := "Bearer " + registryChangeKey(t, srv)
	locked := `{"catalog_family":"acme/swift","current":"small-1","locked":true}`

	if resp, body := srv.Do(t, "PUT", "/admin/v1/objects/family/swift", `{"spec":`+familySwift+`}`,
		"Authorization", change, core.HeaderReason, "r"); resp.StatusCode != http.StatusOK {
		t.Fatalf("change key, unlocked family: %d %s", resp.StatusCode, body)
	}
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/family/swift", `{"spec":`+locked+`}`, "Authorization", change, core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")

	if resp, body := srv.Do(t, "PUT", "/admin/v1/objects/family/swift", `{"spec":`+locked+`}`, core.HeaderReason, "r"); resp.StatusCode != http.StatusOK {
		t.Fatalf("admin, locked family: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "PATCH", "/admin/v1/objects/family/swift", `{"patch":{"locked":false}}`, "Authorization", change, core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
}

// Every catalog_source write needs admin, and is audited.
func TestCatalogSourceNeedsAdmin(t *testing.T) {
	srv := refsSlice(t)
	change := "Bearer " + registryChangeKey(t, srv)
	spec := `{"spec":{"kind":"file","location":"demo.yaml"}}`

	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/catalog_source/demo", spec, "Authorization", change, core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	if resp, body := srv.Do(t, "PUT", "/admin/v1/objects/catalog_source/demo", spec, core.HeaderReason, "r"); resp.StatusCode != http.StatusOK {
		t.Fatalf("admin: %d %s", resp.StatusCode, body)
	}
	var list struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "audit", "list", "--kind", "catalog_source", "--name", "demo", "--json")), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Changes) != 1 || list.Changes[0].Kind != core.KindCatalogSource || list.Changes[0].Reason != "r" {
		t.Fatalf("audit list: %+v", list.Changes)
	}

	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/catalog_source/demo", `{"spec":{"kind":"file","location":"demo.yaml","every_seconds":30}}`,
		core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	if msg, _ := at(decode(t, body), "error", "message").(string); !strings.Contains(msg, "every_seconds") {
		t.Fatalf("message %q does not name every_seconds", msg)
	}
}

// An admin binds a vendor to the catalog with merge patches; a change key cannot.
func TestVendorCatalogBinding(t *testing.T) {
	srv := refsSlice(t)
	change := "Bearer " + registryChangeKey(t, srv)

	resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/vendor/fake-a", `{"patch":{"catalog":{"provider":"demo-a"}}}`,
		"Authorization", change, core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")

	srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"catalog": {"provider": "demo-a"}}`, "--reason", "r")
	srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"catalog": {"map": {"Swift-2": "acme/swift-2"}}}`, "--reason", "r")
	var obj core.Object
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "get", "vendor", "fake-a", "--json")), &obj); err != nil {
		t.Fatal(err)
	}
	var spec core.VendorSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		t.Fatal(err)
	}
	if spec.Catalog == nil || spec.Catalog.Provider != "demo-a" || spec.Catalog.Map["Swift-2"] != "acme/swift-2" {
		t.Fatalf("vendor fake-a catalog = %+v", spec.Catalog)
	}
}

// Every catalog route answers 404 not_found "<pattern> is not built yet" until its task merges.
func TestCatalogRoutesNotBuilt(t *testing.T) {
	srv := refsSlice(t)
	patterns := []string{
		"POST /admin/v1/catalog/sync",
		"GET /admin/v1/catalog/sources",
		"PUT /admin/v1/catalog/sources/{name}",
		"GET /admin/v1/catalog/models",
		"GET /admin/v1/catalog/models/{lab}/{model}",
		"GET /admin/v1/catalog/families/{lab}/{line}",
		"GET /admin/v1/catalog/listings",
		"GET /admin/v1/families/{name}/status",
		"GET /admin/v1/families/{name}/moves",
		"GET /admin/v1/catalog/estimate",
		"GET /admin/v1/notices",
		"GET /admin/v1/notices/{id}",
		"GET /admin/v1/catalog/review",
		"POST /admin/v1/catalog/review/{id}/accept",
		"POST /admin/v1/catalog/review/{id}/reject",
		"GET /admin/v1/catalog/runs",
		"GET /admin/v1/catalog/status",
		"GET /admin/v1/catalog/runs/{id}",
		"GET /admin/v1/catalog/diff",
		"POST /admin/v1/families/{name}/move",
		"POST /admin/v1/families/{name}/revert",
		"GET /admin/v1/catalog/retiring",
		"GET /admin/v1/catalog/drift",
		"POST /admin/v1/catalog/models/{lab}/{model}/import",
	}
	fill := strings.NewReplacer("{lab}", "acme", "{model}", "swift-3", "{line}", "swift", "{name}", "swift", "{id}", "1")
	for _, pattern := range patterns {
		method, path, _ := strings.Cut(pattern, " ")
		var resp *http.Response
		var body []byte
		if method == http.MethodGet {
			resp, body = srv.Do(t, method, fill.Replace(path), "")
		} else {
			resp, body = srv.Do(t, method, fill.Replace(path), "{}", core.HeaderReason, "r")
		}
		if resp.StatusCode != http.StatusNotFound || at(decode(t, body), "error", "code") != "not_found" ||
			at(decode(t, body), "error", "message") != pattern+" is not built yet" {
			t.Errorf("%s: %d %s, want 404 not_found %q", pattern, resp.StatusCode, body, pattern+" is not built yet")
		}
	}
}

// decodeAny decodes any JSON value.
func decodeAny(t *testing.T, data []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	return v
}
