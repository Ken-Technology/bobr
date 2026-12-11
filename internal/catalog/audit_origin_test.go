// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

func TestAuditOriginShowsInHistory(t *testing.T) {
	srv := servertest.Start(t)
	if resp, body := srv.Do(t, "PUT", "/admin/v1/objects/prompt/greeting", `{"spec":{"type":"text","text":"Hello."}}`,
		core.HeaderReason, "written before"); resp.StatusCode != http.StatusOK {
		t.Fatalf("seed: %d %s", resp.StatusCode, body)
	}
	_, body := srv.Do(t, "GET", "/admin/v1/changes?kind=prompt&name=greeting&limit=1", "")
	var page struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal(body, &page); err != nil || len(page.Changes) != 1 {
		t.Fatalf("changes %s %v", body, err)
	}
	id := strconv.FormatInt(page.Changes[0].ID, 10)
	out := srv.MustCLI(t, "audit", "origin", id, "--at", "2025-03-01T10:00:00Z", "--by", "git:alice")
	if !strings.Contains(out, "change "+id+": first made 2025-03-01T10:00:00Z by git:alice") {
		t.Fatalf("audit origin printed %q", out)
	}
	hist := srv.MustCLI(t, "prompt", "history", "greeting")
	if !strings.Contains(hist, "2025-03-01 10:00") || !strings.Contains(hist, "git:alice") {
		t.Fatalf("prompt history %q, want the original date and author", hist)
	}
	if _, errOut, code := srv.CLI(t, "audit", "origin", id, "--at", "not-a-time"); code == 0 || !strings.Contains(errOut, "RFC 3339") {
		t.Fatalf("bad --at: %d %q", code, errOut)
	}
}
