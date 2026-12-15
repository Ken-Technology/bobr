// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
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
