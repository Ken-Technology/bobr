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

// promptArchivePage is the answer of GET /admin/v1/prompts/archive.
type promptArchivePage struct {
	Prompts    []core.ArchivedPromptSummary `json:"prompts"`
	Total      int64                        `json:"total"`
	Tenants    int64                        `json:"tenants"`
	NextCursor string                       `json:"next_cursor"`
}

// promptArchiveVersionPage is the answer of GET /admin/v1/prompts/archive/{name}/versions.
type promptArchiveVersionPage struct {
	Tenant    string                       `json:"tenant"`
	Versions  []core.ArchivedPromptVersion `json:"versions"`
	NextAfter int64                        `json:"next_after"`
}

func TestPromptArchiveReadRoutes(t *testing.T) {
	srv := servertest.Start(t)
	billing := `{"name":"billing/a","spec":{"type":"text","text":"b"},"origin_at":"2024-05-01T00:00:00Z","external_id":"b-1"}` + "\n"
	if status, v := promptArchivePost(t, srv, "", promptArchiveSample+billing); status != http.StatusOK || at(v, "inserted") != 4.0 {
		t.Fatalf("import: %d %v", status, v)
	}
	get := func(path string, into any) {
		t.Helper()
		resp, body := srv.Do(t, "GET", path, "")
		if err := json.Unmarshal(body, into); err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, resp.StatusCode, body)
		}
	}
	list := func(query string) promptArchivePage {
		t.Helper()
		var p promptArchivePage
		get("/admin/v1/prompts/archive"+query, &p)
		return p
	}
	names := func(p promptArchivePage) string {
		var out []string
		for _, s := range p.Prompts {
			out = append(out, s.Tenant+":"+s.Name)
		}
		return strings.Join(out, " ")
	}

	first := list("?limit=2")
	if names(first) != ":billing/a :support/reply-system" || first.Total != 3 || first.Tenants != 2 || first.NextCursor == "" ||
		!first.Prompts[1].ReadOnly || first.Prompts[1].Versions != 2 || first.Prompts[1].Source != "git" {
		t.Fatalf("first page: %+v", first)
	}
	if next := list("?limit=2&cursor=" + first.NextCursor); names(next) != "acme:support/reply-system" || next.NextCursor != "" ||
		next.Total != 3 {
		t.Fatalf("second page: %+v", next)
	}
	for query, want := range map[string]string{
		"?tenant=acme":       "acme:support/reply-system",
		"?tenant=":           ":billing/a :support/reply-system",
		"?prefix=support%2F": ":support/reply-system acme:support/reply-system",
	} {
		if got := names(list(query)); got != want {
			t.Errorf("list %s: %q, want %q", query, got, want)
		}
	}
	for _, c := range []struct{ path, prefix string }{
		{"/admin/v1/prompts/archive?limit=0", "limit must be a number from 1 to 500"},
		{"/admin/v1/prompts/archive?prefix=Support", "prefix must be"},
		{"/admin/v1/prompts/archive?cursor=x", "cursor is not one this route gave"},
		{"/admin/v1/prompts/archive/support%2Freply-system/versions?after=0", "after must be a version"},
		{"/admin/v1/prompts/archive/support%2Freply-system/versions?limit=101", "limit must be a number from 1 to 100"},
	} {
		resp, body := srv.Do(t, "GET", c.path, "")
		wantPrefix(t, resp.StatusCode, decode(t, body), http.StatusBadRequest, "invalid", c.prefix)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/prompts/archive/nope/versions?tenant=acme", "")
	wantPrefix(t, resp.StatusCode, decode(t, body), http.StatusNotFound, "not_found", "the archive holds no prompt nope of tenant acme")

	const versions = "/admin/v1/prompts/archive/support%2Freply-system/versions"
	var one, two, acme promptArchiveVersionPage
	get(versions+"?limit=1", &one)
	var spec core.PromptSpec
	if len(one.Versions) != 1 || one.NextAfter != 1 || json.Unmarshal(one.Versions[0].Spec, &spec) != nil ||
		spec.Text != "ARCHIVED one {{name" || one.Versions[0].OriginBy != "ana" || one.Versions[0].ExternalID != "g-1" {
		t.Fatalf("version 1: %+v", one)
	}
	get(versions+"?after=1", &two)
	if len(two.Versions) != 1 || two.Versions[0].Version != 2 || two.NextAfter != 0 ||
		!strings.Contains(string(two.Versions[0].Spec), `"ARCHIVED two"`) {
		t.Fatalf("version 2: %+v", two)
	}
	get(versions+"?tenant=acme", &acme)
	if len(acme.Versions) != 1 || acme.Tenant != "acme" || acme.Versions[0].ExternalID != "a-1" ||
		string(acme.Versions[0].Meta) != `{"id":7}` {
		t.Fatalf("acme: %+v", acme)
	}

	reader, _ := rolesNewKey(t, srv, "reader", core.RoleRead)
	if resp, body := srv.Do(t, "GET", "/admin/v1/prompts/archive", "", "Authorization", "Bearer "+reader); resp.StatusCode != http.StatusOK {
		t.Fatalf("a read key: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/prompts", "")
	if v := decode(t, body); resp.StatusCode != http.StatusOK || at(v, "archived", "prompts") != 3.0 || at(v, "archived", "tenants") != 2.0 {
		t.Fatalf("prompt list: %d %s", resp.StatusCode, body)
	}

	for _, c := range []struct {
		args []string
		want []string
	}{
		{[]string{"prompt", "list"}, []string{"and 3 archived prompts in 2 tenants: bobr prompt list --archived\n"}},
		{[]string{"prompt", "list", "--archived", "--limit", "2"},
			[]string{"TENANT", "billing/a", "3 archived prompts in 2 tenants, read only\n", "more: --cursor "}},
		{[]string{"prompt", "history", "support/reply-system", "--archived", "--tenant", "acme"},
			[]string{"EXTERNAL ID", "v1", "2024-03-01 00:00", "tool-export", "a-1"}},
	} {
		out := srv.MustCLI(t, c.args...)
		for _, w := range c.want {
			if !strings.Contains(out, w) {
				t.Errorf("bobr %s: no %q in\n%s", strings.Join(c.args, " "), w, out)
			}
		}
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"prompt", "list", "--tenant", "acme"}, "--tenant, --limit and --cursor need --archived"},
		{[]string{"prompt", "list", "--archived", "--label", "production"}, "--label and --tag filter the registry"},
		{[]string{"prompt", "history", "support/reply-system", "--archived", "--before", "3"}, "--before pages the registry's history"},
	} {
		if _, stderr, code := srv.CLI(t, c.args...); code != 2 || !strings.Contains(stderr, c.want) {
			t.Errorf("bobr %s: exit %d, stderr %s", strings.Join(c.args, " "), code, stderr)
		}
	}
}
