// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

func TestABArchiveRead(t *testing.T) {
	srv := servertest.Start(t)
	if out := srv.MustCLI(t, "ab", "list"); out != "no experiments\n" {
		t.Fatalf("ab list on an empty archive: %q", out)
	}
	// subject/a, b and c started on 1, 2 and 3 March; c is globex's, with 5,001 readouts and 5 assignments.
	var b strings.Builder
	for i, name := range []string{"subject/a", "subject/b", "subject/c"} {
		tenant := map[bool]string{true: "globex", false: "acme"}[i == 2]
		fmt.Fprintf(&b, `{"type":"experiment","name":%q,"tenant":%q,"kind":"subject_line","status":"concluded",`+
			`"arms":[{"name":"control","control":true},{"name":"short"}],"origin_at":"2025-03-0%dT00:00:00Z","external_id":"e-%d"}`+"\n",
			name, tenant, i+1, i)
	}
	start := time.Date(2025, 3, 4, 0, 0, 0, 0, time.UTC)
	for i := range 5001 {
		fmt.Fprintf(&b, `{"type":"readout","experiment":"subject/c","at":%q,"payload":{"n":%d},"external_id":"r-%d"}`+"\n",
			start.Add(time.Duration(i)*time.Second).Format(time.RFC3339), i, i)
	}
	for i, arm := range []string{"control", "control", "control", "short", "short"} {
		fmt.Fprintf(&b, `{"type":"assignment","experiment":"subject/c","unit_key":"u%d","arm":%q,"at":"2025-03-03T01:00:00Z","external_id":"a-%d"}`+"\n", i, arm, i)
	}
	if status, v := abArchivePost(t, srv, "", b.String()); status != http.StatusOK {
		t.Fatalf("import: %d %v", status, v)
	}

	page := func(query string, wantStatus int) core.ABArchivePage {
		t.Helper()
		resp, body := srv.Do(t, "GET", "/admin/v1/ab/archive"+query, "")
		var p core.ABArchivePage
		if resp.StatusCode != wantStatus || (wantStatus == http.StatusOK && json.Unmarshal(body, &p) != nil) {
			t.Fatalf("GET %s: %d %s", query, resp.StatusCode, body)
		}
		return p
	}
	first := page("?limit=2", http.StatusOK)
	if len(first.Experiments) != 2 || first.Experiments[0].Name != "subject/c" || first.Experiments[1].Name != "subject/b" ||
		first.Total != 3 || first.NextCursor == "" || !first.Experiments[0].ReadOnly ||
		first.Experiments[0].Readouts != 5001 || first.Experiments[0].Assignments != 5 || first.Experiments[0].Arms != 2 {
		t.Fatalf("first page: %+v", first)
	}
	if last := page("?limit=2&cursor="+first.NextCursor, http.StatusOK); len(last.Experiments) != 1 ||
		last.Experiments[0].Name != "subject/a" || last.NextCursor != "" {
		t.Fatalf("last page: %+v", last)
	}
	if acme := page("?tenant=acme", http.StatusOK); acme.Total != 2 || len(acme.Experiments) != 2 {
		t.Fatalf("tenant acme: %+v", acme)
	}
	if none := page("?kind=pricing", http.StatusOK); none.Total != 0 || none.Experiments == nil || len(none.Experiments) != 0 {
		t.Fatalf("kind pricing: %+v", none)
	}
	for query, prefix := range map[string]string{"?cursor=nope": "the cursor is not one this server returned",
		"?limit=0": "limit must be a whole number from 1 to 500"} {
		resp, body := srv.Do(t, "GET", "/admin/v1/ab/archive"+query, "")
		wantPrefix(t, resp.StatusCode, decode(t, body), http.StatusBadRequest, "invalid", prefix)
	}

	resp, body := srv.Do(t, "GET", "/admin/v1/ab/archive/subject%2Fc", "")
	var d core.ABArchiveDetail
	if err := json.Unmarshal(body, &d); err != nil || resp.StatusCode != http.StatusOK || !d.ReadOnly || d.Tenant != "globex" ||
		len(d.Readouts) != 5000 || !d.ReadoutsTruncated || d.Readouts[0].ExternalID != "r-0" ||
		d.AssignmentsByArm["control"] != 3 || d.AssignmentsByArm["short"] != 2 || len(d.Arms) != 2 {
		t.Fatalf("show subject/c: %d %v %.300s", resp.StatusCode, err, body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/ab/archive/subject%2Fz", "")
	wantPrefix(t, resp.StatusCode, decode(t, body), http.StatusNotFound, "not_found", "the archive holds no experiment subject/z")

	caller, _ := rolesNewKey(t, srv, "caller", core.RoleCall)
	reader, _ := rolesNewKey(t, srv, "reader", core.RoleRead)
	resp, body = srv.Do(t, "GET", "/admin/v1/ab/archive", "", "Authorization", "Bearer "+caller)
	wantPrefix(t, resp.StatusCode, decode(t, body), http.StatusForbidden, "forbidden", "")
	if resp, body = srv.Do(t, "GET", "/admin/v1/ab/archive/subject%2Fa", "", "Authorization", "Bearer "+reader); resp.StatusCode != http.StatusOK {
		t.Fatalf("show with a read key: %d %s", resp.StatusCode, body)
	}

	if out := srv.MustCLI(t, "ab", "archive", "list", "--tenant", "acme"); !strings.Contains(out, "subject/b") ||
		strings.Contains(out, "subject/c") || !strings.Contains(out, "2 of 2 archived experiments; read-only") {
		t.Fatalf("ab archive list --tenant acme:\n%s", out)
	}
	if out := srv.MustCLI(t, "ab", "archive", "show", "subject/c"); !strings.Contains(out, "control (control): 3 assignments") ||
		!strings.Contains(out, "readouts: 5000 (the oldest 5000; more are stored)") {
		t.Fatalf("ab archive show subject/c:\n%s", out)
	}
	out := strings.TrimRight(srv.MustCLI(t, "ab", "list"), "\n")
	if lines := strings.Split(out, "\n"); len(lines) != 2 || lines[0] != "no experiments" || lines[1] != "3 imported experiments: bobr ab archive list" {
		t.Fatalf("ab list:\n%s", out)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/experiments", "")
	if v := decode(t, body); resp.StatusCode != http.StatusOK || at(v, "archived") != 3.0 {
		t.Fatalf("GET /admin/v1/experiments: %d %s, want archived 3", resp.StatusCode, body)
	}
}

// A read holds at most 16 MiB of readouts: 20 readouts of about 1 MB answer the oldest 16, marked truncated.
func TestABArchiveReadPayloadBudget(t *testing.T) {
	srv := servertest.Start(t)
	var b strings.Builder
	b.WriteString(`{"type":"experiment","name":"subject/big","arms":[{"name":"control","control":true}],` +
		`"origin_at":"2025-03-01T00:00:00Z","external_id":"e-big"}` + "\n")
	pad := strings.Repeat("x", 1_000_000)
	for i := range 20 {
		fmt.Fprintf(&b, `{"type":"readout","experiment":"subject/big","at":"2025-03-02T00:00:%02dZ","payload":{"pad":%q},"external_id":"r-%02d"}`+"\n",
			i, pad, i)
	}
	if status, v := abArchivePost(t, srv, "", b.String()); status != http.StatusOK || at(v, "readouts", "inserted") != 20.0 {
		t.Fatalf("import: %d %v", status, v)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/ab/archive/subject%2Fbig", "")
	var d core.ABArchiveDetail
	if err := json.Unmarshal(body, &d); err != nil || resp.StatusCode != http.StatusOK || len(d.Readouts) != 16 || !d.ReadoutsTruncated ||
		d.Readouts[0].ExternalID != "r-00" || d.Readouts[15].ExternalID != "r-15" {
		t.Fatalf("show subject/big: %d %v, %d readouts, truncated %v", resp.StatusCode, err, len(d.Readouts), d.ReadoutsTruncated)
	}
	if out := srv.MustCLI(t, "ab", "archive", "show", "subject/big"); !strings.Contains(out, "readouts: 16 (the oldest 16; more are stored)") {
		t.Fatalf("ab archive show subject/big:\n%.500s", out)
	}
}

// The 16 MiB counts readouts as the answer writes them, not as stored: writeJSON escapes each '<' to six bytes, so 16
// readouts of about 1 MB of '<' would answer about 96 MiB, past the 64 MiB the CLI reads. 20 such readouts answer the
// oldest 2, about 6 MB each, marked truncated, over HTTP, through the MCP tool and through the CLI alike.
func TestABArchiveReadEncodedBudget(t *testing.T) {
	srv := servertest.Start(t)
	var b strings.Builder
	b.WriteString(`{"type":"experiment","name":"subject/tags","arms":[{"name":"control","control":true}],` +
		`"origin_at":"2025-03-01T00:00:00Z","external_id":"e-tags"}` + "\n")
	pad := strings.Repeat("<", 1_000_000)
	for i := range 20 {
		fmt.Fprintf(&b, `{"type":"readout","experiment":"subject/tags","at":"2025-03-02T00:00:%02dZ","payload":{"pad":%q},"external_id":"r-%02d"}`+"\n",
			i, pad, i)
	}
	if status, v := abArchivePost(t, srv, "", b.String()); status != http.StatusOK || at(v, "readouts", "inserted") != 20.0 {
		t.Fatalf("import: %d %v", status, v)
	}
	oldestTwo := func(via string, body []byte) {
		t.Helper()
		var d core.ABArchiveDetail
		if err := json.Unmarshal(body, &d); err != nil || len(body) > 16<<20 || len(d.Readouts) != 2 || !d.ReadoutsTruncated ||
			d.Readouts[0].ExternalID != "r-00" || d.Readouts[1].ExternalID != "r-01" {
			t.Fatalf("%s: %d bytes, %d readouts, truncated %v (%v)", via, len(body), len(d.Readouts), d.ReadoutsTruncated, err)
		}
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/ab/archive/subject%2Ftags", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET subject/tags: %d %.300s", resp.StatusCode, body)
	}
	oldestTwo("GET subject/tags", body)
	oldestTwo("ab_archive_show", []byte(mcpText(mcpTool(t, srv, "ab_archive_show", map[string]any{"name": "subject/tags"}))))
	if out := srv.MustCLI(t, "ab", "archive", "show", "subject/tags"); !strings.Contains(out, "readouts: 2 (the oldest 2; more are stored)") {
		t.Fatalf("ab archive show subject/tags:\n%.500s", out)
	}
}
