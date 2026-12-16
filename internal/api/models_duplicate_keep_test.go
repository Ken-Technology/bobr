// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestDuplicateModelLeavesTheSource: a duplicate writes one audited change, for the copy only; the source keeps
// its version, spec and aliases, an operation on it stays on it, and reverting the change removes the copy.
func TestDuplicateModelLeavesTheSource(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	srv.MustCLI(t, "set", "model", "small-1", "--patch", `{"aliases":["Small-1-0101"]}`, "--reason", "test")
	_, before := srv.Do(t, "GET", "/admin/v1/objects/model/small-1", "")
	_, opBefore := srv.Do(t, "GET", "/admin/v1/objects/operation/support.reply", "")

	resp, body := srv.Do(t, "POST", "/admin/v1/models/small-1/duplicate", `{"to":"large-1"}`,
		core.HeaderReason, "copy small-1", core.HeaderOnBehalf, "ops")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("duplicate: %d %s", resp.StatusCode, body)
	}
	ans := decode(t, body)
	if at(ans, "change", "name") != "large-1" || at(ans, "change", "reason") != "copy small-1" ||
		at(ans, "change", "on_behalf_of") != "ops" || at(ans, "change", "version") != float64(1) ||
		at(ans, "object", "spec", "aliases") != nil {
		t.Fatalf("answer %s", body)
	}

	if _, after := srv.Do(t, "GET", "/admin/v1/objects/model/small-1", ""); string(after) != string(before) {
		t.Fatalf("small-1 changed:\n%s\n%s", before, after)
	}
	if _, after := srv.Do(t, "GET", "/admin/v1/objects/operation/support.reply", ""); string(after) != string(opBefore) {
		t.Fatalf("support.reply changed:\n%s\n%s", opBefore, after)
	}

	// The change reverts like any other: the copy is gone, the source stays.
	id := int64(at(ans, "change", "id").(float64))
	resp, body = srv.Do(t, "POST", fmt.Sprintf("/admin/v1/changes/%d/revert", id), "", core.HeaderReason, "undo")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("revert: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/objects/model/large-1", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "")
	if _, after := srv.Do(t, "GET", "/admin/v1/objects/model/small-1", ""); string(after) != string(before) {
		t.Fatalf("small-1 changed by the revert:\n%s\n%s", before, after)
	}

	// A deleted name may be used again: a duplicate expects no live model there.
	resp, body = srv.Do(t, "POST", "/admin/v1/models/small-1/duplicate", `{"to":"large-1"}`, core.HeaderReason, "again")
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "object", "version") != float64(3) {
		t.Fatalf("duplicate over a deleted name: %d %s", resp.StatusCode, body)
	}

	// An empty id in vendor_models is refused in its own words, and nothing is written.
	resp, body = srv.Do(t, "POST", "/admin/v1/models/small-1/duplicate", `{"to":"small-3","vendor_models":{"fake-a":""}}`,
		core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "vendor_models gives fake-a an empty id: give the new model's id at fake-a")
	resp, body = srv.Do(t, "GET", "/admin/v1/objects/model/small-3", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "")

	// The CLI's dry run prints what it would write and each warning, and writes nothing.
	out, errOut, code := srv.CLI(t, "model", "duplicate", "small-1", "--to", "small-3", "--catalog", "acme/small-3",
		"--vendor-model", "fake-b=b-small-3", "--dry-run")
	want := "dry run: model small-3 would be version 1; nothing was written\n" +
		"warn: duplicate: the prices and capabilities are small-1's: check them for acme/small-3\n" +
		"warn: duplicate: fake-a is asked for small-3, the new name, in place of small-1: give its id for small-3 as the vendor model if fake-a calls it something else\n"
	if code != 0 || out != want || errOut != "" {
		t.Fatalf("bobr model duplicate --dry-run: exit %d\n%s%s", code, out, errOut)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/objects/model/small-3", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "")
}
