// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

const originObject = "/admin/v1/objects/prompt/support%2Freply-system"

// originChanges is the change rows of support/reply-system, newest first.
func originChanges(t *testing.T, srv *servertest.Server) []core.Change {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/changes?kind=prompt&name=support%2Freply-system&limit=50", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list changes: %d %s", resp.StatusCode, body)
	}
	var page struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	return page.Changes
}

func TestRegistryOriginHeaders(t *testing.T) {
	srv := servertest.Start(t)
	keys := rolesKeys(t, srv)
	const body = `{"spec":{"type":"text","text":"Hello."}}`

	resp, out := srv.Do(t, "PUT", originObject, body, core.HeaderReason, "import", core.HeaderOnBehalf, "tester",
		core.HeaderOriginAt, "2025-03-01T10:00:00Z", "Authorization", "Bearer "+keys[core.RoleChange])
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(out), `"forbidden"`) ||
		!strings.Contains(string(out), "X-Bobr-Origin-At needs an admin key") {
		t.Fatalf("change key with an origin: %d %s, want 403", resp.StatusCode, out)
	}
	for _, h := range [][]string{
		{core.HeaderOriginAt, "yesterday"},
		{core.HeaderOriginAt, "1999-12-31T23:59:59Z"},
		{core.HeaderOriginAt, time.Now().Add(time.Hour).UTC().Format(time.RFC3339)},
		{core.HeaderOriginBy, "git:alice"},
		{core.HeaderOriginAt, "2025-03-01T10:00:00Z", core.HeaderOriginBy, strings.Repeat("a", 257)},
	} {
		args := append([]string{core.HeaderReason, "import"}, h...)
		if resp, out := srv.Do(t, "PUT", originObject, body, args...); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%v: %d %s, want 400", h, resp.StatusCode, out)
		}
	}
	if len(originChanges(t, srv)) != 0 {
		t.Fatal("a refused write left a change")
	}

	resp, out = srv.Do(t, "PUT", originObject, body, core.HeaderReason, "import",
		core.HeaderOriginAt, "2025-03-01T11:00:00.123456+01:00", core.HeaderOriginBy, "git:alice")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin write: %d %s", resp.StatusCode, out)
	}
	want := time.Date(2025, 3, 1, 10, 0, 0, 123456000, time.UTC)
	c := originChanges(t, srv)[0]
	if c.OriginAt == nil || !c.OriginAt.Equal(want) || c.OriginBy != "git:alice" || time.Since(c.CreatedAt) > time.Minute || c.Actor == "git:alice" {
		t.Fatalf("change %+v, want origin %s by git:alice and its own created_at and actor", c, want)
	}
	resp, out = srv.Do(t, "GET", histPath+"/versions", "")
	var versions struct {
		Versions []struct {
			Version  int64      `json:"version"`
			OriginAt *time.Time `json:"origin_at"`
			OriginBy string     `json:"origin_by"`
		} `json:"versions"`
	}
	if err := json.Unmarshal(out, &versions); err != nil || resp.StatusCode != http.StatusOK || len(versions.Versions) != 1 ||
		versions.Versions[0].OriginAt == nil || !versions.Versions[0].OriginAt.Equal(want) || versions.Versions[0].OriginBy != "git:alice" {
		t.Fatalf("versions %d %s", resp.StatusCode, out)
	}

	histText(t, srv, "Hello again.", "plain write")
	_, out = srv.Do(t, "GET", "/admin/v1/changes?kind=prompt&name=support%2Freply-system&limit=1", "")
	if strings.Contains(string(out), "origin_at") || strings.Contains(string(out), "origin_by") {
		t.Fatalf("a change with no origin answers %s", out)
	}
}

func TestChangeOriginPatch(t *testing.T) {
	srv := servertest.Start(t)
	keys := rolesKeys(t, srv)
	histText(t, srv, "Hello.", "written before")
	id := originChanges(t, srv)[0].ID
	path := fmt.Sprintf("/admin/v1/changes/%d/origin", id)
	const body = `{"origin_at":"2025-03-01T10:00:00Z","origin_by":"git:alice"}`

	if resp, out := srv.Do(t, "PATCH", path, body, "Authorization", "Bearer "+keys[core.RoleChange]); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("change key: %d %s, want 403", resp.StatusCode, out)
	}
	for _, bad := range []string{`{"origin_by":"git:alice"}`, `{"origin_at":"1999-01-01T00:00:00Z"}`, `{"origin_at":"soon"}`} {
		if resp, out := srv.Do(t, "PATCH", path, bad); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", bad, resp.StatusCode, out)
		}
	}
	resp, out := srv.Do(t, "PATCH", path, body)
	var c core.Change
	if err := json.Unmarshal(out, &c); err != nil || resp.StatusCode != http.StatusOK || c.ID != id || c.OriginAt == nil ||
		!c.OriginAt.Equal(time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC)) || c.OriginBy != "git:alice" {
		t.Fatalf("stamp: %d %s", resp.StatusCode, out)
	}
	resp, out = srv.Do(t, "PATCH", path, body)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(string(out), fmt.Sprintf("change %d already has an origin", id)) {
		t.Fatalf("second stamp: %d %s, want 409", resp.StatusCode, out)
	}
	if resp, out := srv.Do(t, "PATCH", "/admin/v1/changes/999999/origin", body); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown change: %d %s, want 404", resp.StatusCode, out)
	}

	// The stamp is a write: the one that took left one origin change by the stamping key, the refused ones none.
	resp, out = srv.Do(t, "GET", "/admin/v1/changes?kind=origin&limit=50", "")
	var page struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal(out, &page); err != nil || resp.StatusCode != http.StatusOK || len(page.Changes) != 1 {
		t.Fatalf("origin changes: %d %s", resp.StatusCode, out)
	}
	stamp := page.Changes[0]
	if stamp.Name != strconv.FormatInt(id, 10) || stamp.Actor != originChanges(t, srv)[0].Actor ||
		stamp.Reason != fmt.Sprintf("set the origin of change %d", id) || !strings.Contains(string(stamp.After), `"change_id":`+stamp.Name) ||
		!strings.Contains(string(stamp.After), `"origin_at":"2025-03-01T10:00:00Z"`) || !strings.Contains(string(stamp.After), `"origin_by":"git:alice"`) {
		t.Fatalf("origin change %+v after %s", stamp, stamp.After)
	}
	if resp, out := srv.Do(t, "POST", fmt.Sprintf("/admin/v1/changes/%d/revert", stamp.ID), "", core.HeaderReason, "undo"); resp.StatusCode != http.StatusBadRequest ||
		!strings.Contains(string(out), "an origin change cannot be reverted") {
		t.Fatalf("revert of an origin change: %d %s, want 400", resp.StatusCode, out)
	}

	// A change of a kind that lives only in the change log has no version to date: the origin change the stamp
	// wrote and a key change answer 400 and write no second origin change.
	resp, out = srv.Do(t, "GET", "/admin/v1/changes?kind=key&limit=1", "")
	var keyPage struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal(out, &keyPage); err != nil || resp.StatusCode != http.StatusOK || len(keyPage.Changes) != 1 {
		t.Fatalf("key changes: %d %s", resp.StatusCode, out)
	}
	for _, c := range []struct {
		id   int64
		want string
	}{{stamp.ID, "an origin change has no origin"}, {keyPage.Changes[0].ID, "a key change has no origin"}} {
		resp, out := srv.Do(t, "PATCH", fmt.Sprintf("/admin/v1/changes/%d/origin", c.id), body)
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(out), c.want) {
			t.Errorf("stamp of change %d: %d %s, want 400 %q", c.id, resp.StatusCode, out, c.want)
		}
	}
	resp, out = srv.Do(t, "GET", "/admin/v1/changes?kind=origin&limit=50", "")
	if err := json.Unmarshal(out, &page); err != nil || resp.StatusCode != http.StatusOK || len(page.Changes) != 1 {
		t.Fatalf("origin changes after refused stamps: %d %s, want one", resp.StatusCode, out)
	}
}

func TestPushOrigin(t *testing.T) {
	srv := servertest.Start(t)
	keys := rolesKeys(t, srv)
	const body = `{"prompts":[{"name":"support/reply-system","spec":{"type":"text","text":"Hello."},` +
		`"origin_at":"2025-03-01T10:00:00Z","origin_by":"git:alice"}]}`
	resp, out := srv.Do(t, "POST", "/admin/v1/prompts/push", body, core.HeaderReason, "push", core.HeaderOnBehalf, "tester",
		"Authorization", "Bearer "+keys[core.RoleChange])
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(out), "X-Bobr-Origin-At needs an admin key") {
		t.Fatalf("change key push: %d %s, want 403", resp.StatusCode, out)
	}
	if resp, out := srv.Do(t, "POST", "/admin/v1/prompts/push", body, core.HeaderReason, "push"); resp.StatusCode != http.StatusOK {
		t.Fatalf("admin push: %d %s", resp.StatusCode, out)
	}
	c := originChanges(t, srv)[0]
	if c.OriginAt == nil || !c.OriginAt.Equal(time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC)) || c.OriginBy != "git:alice" {
		t.Fatalf("pushed change %+v", c)
	}
}
