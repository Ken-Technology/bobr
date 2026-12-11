// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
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
		len(d.Readouts) != 5000 || !d.ReadoutsTruncated || d.Readouts[0].ExternalID != "r-0" || d.NextAfter == "" ||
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
		!strings.Contains(out, "readouts: 5000 (the oldest 5000; more are stored)") || !strings.HasSuffix(out, "more: --after "+d.NextAfter+"\n") {
		t.Fatalf("ab archive show subject/c:\n%s", out)
	}
	// The next page holds the 5,001st readout, and no more.
	resp, body = srv.Do(t, "GET", "/admin/v1/ab/archive/subject%2Fc?after="+d.NextAfter, "")
	var next core.ABArchiveDetail
	if err := json.Unmarshal(body, &next); err != nil || resp.StatusCode != http.StatusOK || len(next.Readouts) != 1 ||
		next.Readouts[0].ExternalID != "r-5000" || next.ReadoutsTruncated || next.NextAfter != "" || next.AssignmentsByArm["control"] != 3 {
		t.Fatalf("show subject/c after the first page: %d %v %.300s", resp.StatusCode, err, body)
	}
	if out := srv.MustCLI(t, "ab", "archive", "show", "subject/c", "--after", d.NextAfter); !strings.Contains(out, "readouts: 1\n") ||
		strings.Contains(out, "more:") {
		t.Fatalf("ab archive show subject/c --after:\n%s", out)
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

// Every readout can be read: next_after continues a page the 16 MiB cut short. 20 readouts of about 1 MB of '<', all
// at one time, answer 2 a page, and the pages reach all 20 in order of external_id over HTTP, while the MCP tool and
// the CLI read the second page with after. An after no page gave is refused.
func TestABArchiveReadoutPages(t *testing.T) {
	srv := servertest.Start(t)
	var b strings.Builder
	b.WriteString(`{"type":"experiment","name":"subject/tags","arms":[{"name":"control","control":true}],` +
		`"origin_at":"2025-03-01T00:00:00Z","external_id":"e-tags"}` + "\n")
	pad := strings.Repeat("<", 1_000_000)
	for _, i := range []int{7, 3, 19, 0, 12, 5, 1, 18, 9, 14, 2, 16, 11, 4, 8, 17, 6, 13, 10, 15} {
		fmt.Fprintf(&b, `{"type":"readout","experiment":"subject/tags","at":"2025-03-02T00:00:00Z","payload":{"pad":%q},"external_id":"r-%02d"}`+"\n",
			pad, i)
	}
	if status, v := abArchivePost(t, srv, "", b.String()); status != http.StatusOK || at(v, "readouts", "inserted") != 20.0 {
		t.Fatalf("import: %d %v", status, v)
	}
	var ids []string
	var second string // the after of the second page
	after := ""
	for pages := 1; ; pages++ {
		path := "/admin/v1/ab/archive/subject%2Ftags"
		if after != "" {
			path += "?after=" + after
		}
		resp, body := srv.Do(t, "GET", path, "")
		var d core.ABArchiveDetail
		if err := json.Unmarshal(body, &d); err != nil || resp.StatusCode != http.StatusOK || len(body) > 16<<20 || len(d.Readouts) != 2 ||
			d.ReadoutsTruncated != (d.NextAfter != "") {
			t.Fatalf("page %d: %d, %d bytes, %d readouts, truncated %v, next %q (%v)", pages, resp.StatusCode, len(body), len(d.Readouts),
				d.ReadoutsTruncated, d.NextAfter, err)
		}
		for _, r := range d.Readouts {
			ids = append(ids, r.ExternalID)
		}
		if pages == 1 {
			second = d.NextAfter
		}
		if after = d.NextAfter; after == "" {
			if pages != 10 {
				t.Fatalf("%d pages, want 10", pages)
			}
			break
		}
	}
	var want []string
	for i := range 20 {
		want = append(want, fmt.Sprintf("r-%02d", i))
	}
	if strings.Join(ids, " ") != strings.Join(want, " ") {
		t.Fatalf("pages read %v", ids)
	}

	var d core.ABArchiveDetail
	text := mcpText(mcpTool(t, srv, "ab_archive_show", map[string]any{"name": "subject/tags", "after": second}))
	if err := json.Unmarshal([]byte(text), &d); err != nil || len(d.Readouts) != 2 || d.Readouts[0].ExternalID != "r-02" ||
		d.Readouts[1].ExternalID != "r-03" || d.NextAfter == "" {
		t.Fatalf("ab_archive_show after the first page: %d readouts, next %q (%v)", len(d.Readouts), d.NextAfter, err)
	}
	if out := srv.MustCLI(t, "ab", "archive", "show", "subject/tags", "--after", second); !strings.Contains(out, "readouts: 2 (more are stored)\n") ||
		!strings.HasSuffix(out, "more: --after "+d.NextAfter+"\n") {
		t.Fatalf("ab archive show subject/tags --after:\n%.300s", out)
	}
	for _, bad := range []string{"nope", "WyIiLCIiXQ", "WyIyMDI1LTAzLTAyIiwiciJd"} { // not base64 JSON; ["",""]; ["2025-03-02","r"]
		resp, body := srv.Do(t, "GET", "/admin/v1/ab/archive/subject%2Ftags?after="+bad, "")
		wantPrefix(t, resp.StatusCode, decode(t, body), http.StatusBadRequest, "invalid", "after is not a next_after this route gave")
	}
}

// An import refuses a title or a hypothesis past 1,000 bytes, or with a control character, and takes one of 1,000.
func TestABArchiveTitleLimit(t *testing.T) {
	srv := servertest.Start(t)
	line := func(title, hypothesis string) string {
		f, _ := json.Marshal(map[string]any{"type": "experiment", "name": "subject/t", "title": title, "hypothesis": hypothesis,
			"arms": []map[string]any{{"name": "control"}}, "origin_at": "2025-03-01T00:00:00Z", "external_id": "e-t"})
		return string(f) + "\n"
	}
	for _, body := range []string{line(strings.Repeat("x", 1001), ""), line("", strings.Repeat("é", 501)),
		line("two\nlines", ""), line("", "a\tb")} {
		status, v := abArchivePost(t, srv, "", body)
		wantPrefix(t, status, v, http.StatusBadRequest, "invalid", "line 1: title and hypothesis must each be at most 1000 bytes of plain text")
	}
	if status, v := abArchivePost(t, srv, "", line(strings.Repeat("<", 1000), strings.Repeat("é", 500))); status != http.StatusOK ||
		at(v, "experiments", "inserted") != 1.0 {
		t.Fatalf("a title and a hypothesis of 1000 bytes: %d %v", status, v)
	}
}

// A list page stops at 16 MiB of JSON as the answer writes it, with next_cursor at the cut. 12 experiments whose
// titles hold 1,000,000 '<' each, as an import before title had a limit could store, answer about 6 MB each; a page
// holds 2, and the pages reach all 12 in order over HTTP, while the MCP tool and the CLI read the first page.
func TestABArchiveListTitleBytes(t *testing.T) {
	srv := servertest.Start(t)
	var b strings.Builder
	for i := range 12 {
		fmt.Fprintf(&b, `{"type":"experiment","name":"subject/t%02d","arms":[{"name":"control"}],"origin_at":"2025-03-%02dT00:00:00Z",`+
			`"external_id":"e-%02d"}`+"\n", i, i+1, i)
	}
	if status, v := abArchivePost(t, srv, "", b.String()); status != http.StatusOK || at(v, "experiments", "inserted") != 12.0 {
		t.Fatalf("import: %d %v", status, v)
	}
	if _, err := srv.Store.Pool().Exec(context.Background(), `UPDATE ab_archive_experiments SET title = repeat('<', 1000000)`); err != nil {
		t.Fatal(err)
	}
	var names []string
	cursor := ""
	for pages := 1; ; pages++ {
		query := ""
		if cursor != "" {
			query = "?cursor=" + cursor
		}
		resp, body := srv.Do(t, "GET", "/admin/v1/ab/archive"+query, "")
		var p core.ABArchivePage
		if err := json.Unmarshal(body, &p); err != nil || resp.StatusCode != http.StatusOK || len(body) > 16<<20 ||
			len(p.Experiments) != 2 || p.Total != 12 {
			t.Fatalf("page %d: %d, %d bytes, %d experiments, total %d (%v)", pages, resp.StatusCode, len(body), len(p.Experiments), p.Total, err)
		}
		for _, e := range p.Experiments {
			names = append(names, e.Name)
		}
		if cursor = p.NextCursor; cursor == "" {
			if pages != 6 {
				t.Fatalf("%d pages, want 6", pages)
			}
			break
		}
	}
	if got := strings.Join(names, " "); got != "subject/t11 subject/t10 subject/t09 subject/t08 subject/t07 subject/t06 subject/t05 "+
		"subject/t04 subject/t03 subject/t02 subject/t01 subject/t00" {
		t.Fatalf("pages read %s", got)
	}

	text := mcpText(mcpTool(t, srv, "ab_archive_list", map[string]any{}))
	var p core.ABArchivePage
	if err := json.Unmarshal([]byte(text), &p); err != nil || len(text) > 16<<20 || len(p.Experiments) != 2 || p.NextCursor == "" {
		t.Fatalf("ab_archive_list: %d bytes, %d experiments, next %q (%v)", len(text), len(p.Experiments), p.NextCursor, err)
	}
	if out := srv.MustCLI(t, "ab", "archive", "list"); !strings.Contains(out, "2 of 12 archived experiments; read-only") ||
		!strings.Contains(out, "more: --cursor "+p.NextCursor) {
		t.Fatalf("ab archive list:\n%.500s", out)
	}
}
