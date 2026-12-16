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
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

func TestDuplicateModel(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	post := func(path, body string) (*http.Response, []byte) {
		return srv.Do(t, "POST", path, body, core.HeaderReason, "test")
	}

	// A dry run answers the copy and writes nothing.
	resp, body := post("/admin/v1/models/small-1/duplicate?dry_run=true", `{"to":"large-1"}`)
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "change", "id") != float64(0) {
		t.Fatalf("dry run: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/objects/model/large-1", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "")

	resp, body = post("/admin/v1/models/small-1/duplicate", `{"to":"large-1","catalog":"acme/large-1","vendor_models":{"fake-b":"b-large-1"}}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("duplicate: %d %s", resp.StatusCode, body)
	}
	var ans struct {
		Object   core.Object        `json:"object"`
		Warnings []core.CheckResult `json:"warnings"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		t.Fatal(err)
	}
	var spec core.ModelSpec
	if err := json.Unmarshal(ans.Object.Spec, &spec); err != nil {
		t.Fatal(err)
	}
	if ans.Object.Name != "large-1" || spec.Catalog != "acme/large-1" || len(spec.Route) != 2 ||
		spec.Route[0].Vendors[0].VendorModel != "large-1" || spec.Route[1].Vendors[0].VendorModel != "b-large-1" ||
		spec.Price.Input != 1 || spec.Price.Output != 2 ||
		!slices.Equal(spec.Capabilities.ThinkingLevels, []core.ThinkingLevel{"low", "medium", "high"}) {
		t.Fatalf("copy %s", ans.Object.Spec)
	}
	if len(ans.Warnings) != 2 || ans.Warnings[0].Name != "duplicate" || !ans.Warnings[0].Advisory ||
		ans.Warnings[0].Message != "the prices and capabilities are small-1's: check them for acme/large-1" ||
		ans.Warnings[1].Name != "duplicate" || !ans.Warnings[1].Advisory || ans.Warnings[1].Message !=
		"fake-a is asked for large-1, the new name, in place of small-1: give its id for large-1 as the vendor model if fake-a calls it something else" {
		t.Fatalf("warnings %+v", ans.Warnings)
	}

	// A duplicate never overwrites.
	resp, body = post("/admin/v1/models/small-1/duplicate", `{"to":"large-1"}`)
	wantError(t, resp, body, http.StatusConflict, "conflict", "model large-1 already exists, at version 1; the write expected version 0")

	resp, body = post("/admin/v1/models/nope-9/duplicate", `{"to":"x-1"}`)
	wantError(t, resp, body, http.StatusNotFound, "not_found", "model nope-9 does not exist")
	resp, body = post("/admin/v1/models/small-1/duplicate", `{}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "to is required: the new model's name")
	resp, body = post("/admin/v1/models/small-1/duplicate", `{"to":"small-1"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "to must differ from small-1")
	resp, body = post("/admin/v1/models/small-1/duplicate", `{"to":"small-2","vendor_models":{"fake-z":"z-1","fake-c":"c-1"}}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "vendor_models names fake-c, which is not in the route of small-1")
	resp, body = post("/admin/v1/models/small-1/duplicate", `{"to":"small-2","colour":"red"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	resp, body = post("/admin/v1/models/small-1/duplicate", `{"to":"no such name"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")

	// The change role may duplicate, and below admin the role check refuses an existing name the same way.
	key := pinChangeKey(t, srv)
	asChange := func(body string) (*http.Response, []byte) {
		return srv.Do(t, "POST", "/admin/v1/models/small-1/duplicate", body, "Authorization", "Bearer "+key,
			core.HeaderReason, "test", core.HeaderOnBehalf, "demo")
	}
	resp, body = asChange(`{"to":"large-1"}`)
	wantError(t, resp, body, http.StatusConflict, "conflict", "model large-1 already exists, at version 1; the write expected version 0")
	if resp, body = asChange(`{"to":"small-2"}`); resp.StatusCode != http.StatusOK || at(decode(t, body), "object", "name") != "small-2" {
		t.Fatalf("a change key's duplicate: %d %s", resp.StatusCode, body)
	}

	// The CLI on the demo slice: both of small-1's entries name small-1 at their vendor, so both name the copy.
	out, errOut, code := srv.CLI(t, "model", "duplicate", "small-1", "--to", "medium-1")
	if code != 0 || !strings.HasPrefix(out, "model medium-1 is now version 1 (change ") || errOut != "" {
		t.Fatalf("bobr model duplicate: exit %d\n%s%s", code, out, errOut)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/objects/model/medium-1", "")
	var copied core.Object
	if err := json.Unmarshal(body, &copied); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("medium-1: %d %s", resp.StatusCode, body)
	}
	spec = core.ModelSpec{}
	if err := json.Unmarshal(copied.Spec, &spec); err != nil {
		t.Fatal(err)
	}
	var route []string
	for _, tier := range spec.Route {
		for _, rv := range tier.Vendors {
			route = append(route, rv.Vendor+"="+rv.VendorModel)
		}
	}
	if !slices.Equal(route, []string{"fake-a=medium-1", "fake-b=medium-1"}) {
		t.Fatalf("medium-1 routes %q", route)
	}
}
