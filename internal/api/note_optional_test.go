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

// TestWriteWithoutNote: an audited write with no X-Bobr-Reason is written, dry run or not, and its change has an
// empty note, in the write's answer and in the history. A note that is given is still bounded.
func TestWriteWithoutNote(t *testing.T) {
	srv := servertest.Start(t)
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/group/support?dry_run=true", `{"spec":{}}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dry run with no note: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/group/support", `{"spec":{}}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("write with no note: %d %s", resp.StatusCode, body)
	}
	var res struct{ Change core.Change }
	if err := json.Unmarshal(body, &res); err != nil {
		t.Fatal(err)
	}
	if res.Change.Reason != "" || res.Change.ID == 0 {
		t.Fatalf("change: %+v", res.Change)
	}
	if !strings.Contains(string(body), `"reason":""`) {
		t.Fatalf("the change does not carry an empty reason: %s", body)
	}

	// A blank header is no note too.
	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/group/support", `{"spec":{"owners":["a@example.com"]}}`,
		core.HeaderReason, "  ")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("write with a blank note: %d %s", resp.StatusCode, body)
	}

	resp, body = srv.Do(t, "GET", "/admin/v1/changes?kind=group&name=support", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("changes: %d %s", resp.StatusCode, body)
	}
	var page struct{ Changes []core.Change }
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("changes: %v: %s", err, body)
	}
	if len(page.Changes) != 2 || page.Changes[0].Reason != "" || page.Changes[1].Reason != "" ||
		!strings.Contains(string(body), `"reason":""`) {
		t.Fatalf("changes: %s", body)
	}

	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/group/support", `{"spec":{"owners":["b@example.com"]}}`,
		core.HeaderReason, longNote)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), tooLongNote) {
		t.Fatalf("a 1,001-byte note: %d %s, want 400", resp.StatusCode, body)
	}
}

// longNote is one byte over the 1,000 bytes a note may have; tooLongNote is the refusal it gets. A test that
// checks a write is refused before anything is written sends it.
var longNote = strings.Repeat("a", 1001)

const tooLongNote = core.HeaderReason + " must be at most 1000 bytes of valid UTF-8, with no control characters"

// TestNoteOptionalEndToEnd: with no note, bobr op set writes and audit list shows "-" in its NOTE column; --reason
// still works as the older name of --note; and the MCP tool op_set, called with neither note nor reason, writes.
func TestNoteOptionalEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	srv.MustCLI(t, "model", "add", "small-2", "--tier", "fake-a", "--price-input", "1", "--price-output", "2",
		"--thinking-levels", "low,medium,high")

	srv.MustCLI(t, "op", "set", "support.reply", "--model", "small-2")
	if c := mcpNewestChange(t, srv, core.KindOperation, "support.reply"); c.Reason != "" || c.Version != 2 {
		t.Fatalf("op set with no note: change %+v, want version 2 with no note", c)
	}
	out := srv.MustCLI(t, "audit", "list", "--kind", "operation", "--name", "support.reply")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 || !strings.HasSuffix(lines[0], "NOTE") || !strings.HasSuffix(lines[1], "admin  -") {
		t.Fatalf("audit list after op set with no note:\n%s", out)
	}

	srv.MustCLI(t, "op", "set", "support.reply", "--model", "small-1", "--reason", "old flag")
	if c := mcpNewestChange(t, srv, core.KindOperation, "support.reply"); c.Reason != "old flag" || c.Version != 3 {
		t.Fatalf("op set --reason: change %+v, want version 3 with the note old flag", c)
	}

	res := mcpTool(t, srv, "op_set", map[string]any{"name": "support.reply", "model": "small-2"})
	if res["isError"] == true {
		t.Fatalf("op_set with no note: %s", mcpText(res))
	}
	if c := mcpNewestChange(t, srv, core.KindOperation, "support.reply"); c.Reason != "" || c.Version != 4 {
		t.Fatalf("op_set with no note: change %+v, want version 4 with no note", c)
	}
}

// TestNoteOptionalKeepsOnBehalfOf: the note is the only thing that became optional. A change key's write with no
// note still needs X-Bobr-On-Behalf-Of, dry run or not, and is refused before anything is written; with it, the
// write is made, with an empty note and the person or issue it is for.
func TestNoteOptionalKeepsOnBehalfOf(t *testing.T) {
	srv := servertest.Start(t)
	key, _ := rolesNewKey(t, srv, "changer", core.RoleChange)
	before := lastChange(t, srv)
	for _, path := range []string{"/admin/v1/objects/group/support?dry_run=true", "/admin/v1/objects/group/support"} {
		resp, body := srv.Do(t, "PUT", path, `{"spec":{}}`, "Authorization", "Bearer "+key)
		wantError(t, resp, body, http.StatusBadRequest, "invalid",
			core.HeaderOnBehalf+" is required for a change key: name the person or issue the change is for")
	}
	if after := lastChange(t, srv); after != before {
		t.Fatalf("the refusals wrote changes %d to %d", before, after)
	}

	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/group/support", `{"spec":{}}`, rolesAs(key)...)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("a change key's write with on-behalf-of and no note: %d %s", resp.StatusCode, body)
	}
	var res struct{ Change core.Change }
	if err := json.Unmarshal(body, &res); err != nil {
		t.Fatal(err)
	}
	if c := res.Change; c.ID == 0 || c.Reason != "" || c.OnBehalfOf != "OPS-1" || c.Actor != "changer" {
		t.Fatalf("change %+v, want one by changer for OPS-1 with no note", c)
	}
}
