// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"net/http"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// triageFile is the chat prompt file of acceptance step 11.
const triageFile = `---
name: support/triage
type: chat
---
## system
Sort the ticket for {{product}}.

## placeholder: messages

## assistant
Category:
`

// triageSlice is acceptance step 11 up to the call: support/triage v1 set from triageFile, labeled production,
// and bound to a new operation support.triage on small-1, each through the CLI or an object write.
func triageSlice(t *testing.T) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t)
	fv := fakevendor.Start(t)
	srv.RegisterSlice(t, fv, nil)
	srv.MustCLI(t, "prompt", "set", "support/triage", "--file", admFile(t, "triage.prompt.md", triageFile), "--reason", "t")
	srv.MustCLI(t, "prompt", "label", "set", "support/triage", "production", "--version", "1", "--reason", "t")
	promptWrite(t, srv, "PUT", "/admin/v1/objects/operation/support.triage",
		`{"spec":{"group":"support","type":"chat","settings":{"model":"small-1"}}}`)
	srv.MustCLI(t, "prompt", "bind", "support.triage", "support/triage@production", "--reason", "t")
	return srv, fv
}

// triageCall is a POST /v1/calls on support.triage with two user messages and body variables (a JSON object, or "").
func triageCall(t *testing.T, srv *servertest.Server, variables string) (*http.Response, []byte) {
	t.Helper()
	body := `{"operation":"support.triage",`
	if variables != "" {
		body += `"variables":` + variables + `,`
	}
	body += `"request":{"messages":[{"role":"user","content":[{"type":"text","text":"Order 1 is late"}]},` +
		`{"role":"user","content":[{"type":"text","text":"And order 2"}]}]}}`
	return srv.Do(t, "POST", "/v1/calls", body)
}

// TestChatPromptEndToEnd is acceptance step 11: a chat prompt set from a file puts its system message first and its
// assistant message after the caller's messages, in the vendor's request.
func TestChatPromptEndToEnd(t *testing.T) {
	srv, fv := triageSlice(t)
	resp, body := triageCall(t, srv, `{"product":"Widget"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	want := []sentTurn{
		{"system", "Sort the ticket for Widget."},
		{"user", "Order 1 is late"},
		{"user", "And order 2"},
		{"assistant", "Category:"},
	}
	if got := lastSent(t, fv); !slices.Equal(got, want) {
		t.Fatalf("the vendor received %+v, want %+v", got, want)
	}
	rows := nativeRows(t, srv, "support.triage")
	if len(rows) == 0 {
		t.Fatal("support.triage has no rows")
	}
	if row := rows[0]; row.Status != "ok" || row.PromptName != "support/triage" || row.PromptVersion != 1 {
		t.Fatalf("newest row %+v", row)
	}
}

// TestChatPromptMissingVariable: a chat prompt's missing variable refuses the call before any vendor attempt.
func TestChatPromptMissingVariable(t *testing.T) {
	srv, fv := triageSlice(t)
	resp, body := triageCall(t, srv, "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "support/triage v1 needs variable product")
	if n := len(vendorChats(fv)); n != 0 {
		t.Fatalf("the vendor received %d requests", n)
	}
	rows := nativeRows(t, srv, "support.triage")
	if len(rows) == 0 {
		t.Fatal("support.triage has no rows")
	}
	if row := rows[0]; row.Status != "refused" || row.PromptName != "support/triage" || row.PromptVersion != 1 ||
		row.ErrorKind != core.ErrBadRequest {
		t.Fatalf("newest row %+v", row)
	}
}
