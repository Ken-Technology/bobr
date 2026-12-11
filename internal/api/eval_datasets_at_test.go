// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestDatasetAddAt(t *testing.T) {
	srv, changeKey := dsStart(t)
	const path = "/admin/v1/eval/datasets/gold"
	resp, body := srv.Do(t, "PUT", path, `{"kind":"cases","operation":"support.reply"}`, dsReason, "test")
	dsWant(t, "create", resp, body, http.StatusOK)
	lines := dsCaseLine("c01", "hello") + "\n" + dsCaseLine("c02", "bye") + "\n"

	resp, body = srv.Do(t, "POST", path+"/cases?at=2025-03-01T10:00:00Z", lines, "Content-Type", ndjson, dsReason, "test",
		core.HeaderOnBehalf, "tester", "Authorization", "Bearer "+changeKey)
	dsWant(t, "change key with at", resp, body, http.StatusForbidden, "at needs an admin key")
	for _, at := range []string{"yesterday", "1999-12-31T23:59:59Z", time.Now().Add(time.Hour).UTC().Format(time.RFC3339)} {
		resp, body = srv.Do(t, "POST", path+"/cases?at="+at, lines, "Content-Type", ndjson, dsReason, "test")
		dsWant(t, "at "+at, resp, body, http.StatusBadRequest)
	}

	resp, body = srv.Do(t, "POST", path+"/cases?at=2025-03-01T10:00:00Z", lines, "Content-Type", ndjson, dsReason, "test")
	dsWant(t, "dated add", resp, body, http.StatusOK, `"added":2`)
	at := time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC)
	resp, body = srv.Do(t, "GET", path, "")
	if d := dsDecode[core.Dataset](t, body); resp.StatusCode != http.StatusOK || !d.CreatedAt.Equal(at) {
		t.Fatalf("dataset %d %s, want created at %s", resp.StatusCode, body, at)
	}
	resp, body = srv.Do(t, "GET", path+"/cases?include_holdout=true", "")
	got := dsDecode[struct {
		Cases []core.Case `json:"cases"`
	}](t, body)
	if resp.StatusCode != http.StatusOK || len(got.Cases) != 2 || !got.Cases[0].ValidFrom.Equal(at) || !got.Cases[1].ValidFrom.Equal(at) {
		t.Fatalf("cases %d %s, want both valid from %s", resp.StatusCode, body, at)
	}

	resp, body = srv.Do(t, "POST", path+"/cases", dsCaseLine("c03", "now")+"\n", "Content-Type", ndjson, dsReason, "test")
	dsWant(t, "undated add", resp, body, http.StatusOK)
	resp, body = srv.Do(t, "POST", path+"/cases?at=2025-03-02T10:00:00Z", dsCaseLine("c04", "late")+"\n", "Content-Type", ndjson, dsReason, "test")
	dsWant(t, "dated add after a newer case", resp, body, http.StatusConflict, `"conflict"`)
	if !strings.Contains(string(body), "gold") {
		t.Fatalf("conflict message %s does not name the dataset", body)
	}
}

func TestCommentAtAndAuthor(t *testing.T) {
	srv := postAgentRun(t, noTraceJob)
	keys := rolesKeys(t, srv)
	const dated = `{"session_id":"sess-42","text":"asked twice","at":"2025-03-01T10:00:00Z","author":"alice@example.com"}`
	if resp, out := postCommentAs(t, srv, keys[core.RoleChange], dated); resp.StatusCode != http.StatusForbidden ||
		!strings.Contains(string(out), "at and author need an admin key") {
		t.Fatalf("change key: %d %s, want 403", resp.StatusCode, out)
	}
	for _, bad := range []string{
		`{"session_id":"sess-42","text":"x","at":"1999-01-01T00:00:00Z"}`,
		`{"session_id":"sess-42","text":"x","at":"` + time.Now().Add(time.Hour).UTC().Format(time.RFC3339) + `"}`,
		`{"session_id":"sess-42","text":"x","author":"` + strings.Repeat("é", 129) + `"}`,
		`{"session_id":"sess-42","text":"x","author":"a\u0007b"}`,
	} {
		if resp, out := postCommentAs(t, srv, keys[core.RoleAdmin], bad); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", bad, resp.StatusCode, out)
		}
	}
	c := commentOK(t, srv, keys[core.RoleAdmin], dated)
	at := time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC)
	if c.Author != "alice@example.com" || !c.CreatedAt.Equal(at) {
		t.Fatalf("answer %+v", c)
	}
	plain := commentOK(t, srv, keys[core.RoleAdmin], `{"session_id":"sess-42","text":"now"}`)
	got := commentList(t, srv, keys[core.RoleRead], "session=sess-42")
	if len(got) != 2 || got[0].ID != c.ID || got[0].Author != "alice@example.com" || !got[0].CreatedAt.Equal(at) ||
		got[1].ID != plain.ID || time.Since(got[1].CreatedAt) > time.Minute {
		t.Fatalf("list %+v", got)
	}
}
