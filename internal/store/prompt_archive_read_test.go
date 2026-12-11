// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Lists run by tenant and then name in byte order, read a prefix as a byte range and page after a key; counts
// ignore the page; versions read oldest first after a version. Another project's archive is never seen.
func TestPromptArchiveReads(t *testing.T) {
	ctx := context.Background()
	st := outcomeStore(t, "p1", "p2")
	var lines []core.ArchivedPrompt
	for i, k := range []core.PromptArchiveKey{{Name: "support/b"}, {Name: "support/a"}, {Name: "support-x"}, {Name: "supportx/a"},
		{Name: "support/a"}, {Tenant: "acme", Name: "support/a"}, {Name: "support/_z"}} {
		lines = append(lines, promptArchiveVersion(k.Tenant, k.Name, fmt.Sprintf("e%d", i), i))
	}
	if _, err := st.ImportPromptArchive(ctx, "p1", "importer", lines, false); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ImportPromptArchive(ctx, "p2", "importer", lines[:1], false); err != nil {
		t.Fatal(err)
	}

	list := func(f core.PromptArchiveFilter) string {
		t.Helper()
		if f.Limit == 0 {
			f.Limit = 100
		}
		got, err := st.ListPromptArchive(ctx, "p1", f)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, p := range got {
			out = append(out, fmt.Sprintf("%s:%s:%d", p.Tenant, p.Name, p.Versions))
		}
		return strings.Join(out, " ")
	}
	for _, c := range []struct {
		f    core.PromptArchiveFilter
		want string
	}{
		{core.PromptArchiveFilter{}, ":support-x:1 :support/_z:1 :support/a:2 :support/b:1 :supportx/a:1 acme:support/a:1"},
		{core.PromptArchiveFilter{Prefix: "support/"}, ":support/_z:1 :support/a:2 :support/b:1 acme:support/a:1"},
		{core.PromptArchiveFilter{ByTenant: true, Tenant: "acme"}, "acme:support/a:1"},
		{core.PromptArchiveFilter{ByTenant: true, Prefix: "supportx"}, ":supportx/a:1"},
		{core.PromptArchiveFilter{After: &core.PromptArchiveKey{Name: "support/a"}}, ":support/b:1 :supportx/a:1 acme:support/a:1"},
		{core.PromptArchiveFilter{After: &core.PromptArchiveKey{Name: "support/_z"}, Limit: 1}, ":support/a:2"},
	} {
		if got := list(c.f); got != c.want {
			t.Errorf("list %+v: %q, want %q", c.f, got, c.want)
		}
	}
	page, err := st.ListPromptArchive(ctx, "p1", core.PromptArchiveFilter{After: &core.PromptArchiveKey{Name: "support/_z"}, Limit: 1})
	day := func(d int) time.Time { return time.Date(2024, 1, 1+d, 0, 0, 0, 0, time.UTC) }
	if err != nil || len(page) != 1 || !page[0].OldestAt.Equal(day(1)) || !page[0].NewestAt.Equal(day(4)) || page[0].Source != "git" ||
		!page[0].ReadOnly {
		t.Fatalf("support/a: %+v, %v", page, err)
	}

	for _, c := range []struct {
		project string
		f       core.PromptArchiveFilter
		want    core.PromptArchiveCount
	}{
		{"p1", core.PromptArchiveFilter{}, core.PromptArchiveCount{Prompts: 6, Tenants: 2}},
		{"p1", core.PromptArchiveFilter{Prefix: "support/", After: &core.PromptArchiveKey{Name: "zzz"}}, core.PromptArchiveCount{Prompts: 4, Tenants: 2}},
		{"p1", core.PromptArchiveFilter{ByTenant: true}, core.PromptArchiveCount{Prompts: 5, Tenants: 1}},
		{"p2", core.PromptArchiveFilter{}, core.PromptArchiveCount{Prompts: 1, Tenants: 1}},
	} {
		if got, err := st.CountPromptArchive(ctx, c.project, c.f); err != nil || got != c.want {
			t.Errorf("count %s %+v: %+v, %v; want %+v", c.project, c.f, got, err, c.want)
		}
	}

	vs, err := st.ListArchivedPromptVersions(ctx, "p1", "", "support/a", 0, 10)
	if err != nil || len(vs) != 2 || vs[0].Version != 1 || vs[0].ExternalID != "e1" || vs[1].ExternalID != "e4" ||
		!strings.Contains(string(vs[0].Spec), "Hi e1") || vs[0].ImportedBy != "importer" || string(vs[0].Meta) != "{}" {
		t.Fatalf("versions: %+v, %v", vs, err)
	}
	if vs, err := st.ListArchivedPromptVersions(ctx, "p1", "", "support/a", 1, 10); err != nil || len(vs) != 1 || vs[0].Version != 2 {
		t.Fatalf("versions after 1: %+v, %v", vs, err)
	}
	if vs, err := st.ListArchivedPromptVersions(ctx, "p2", "", "support/a", 0, 10); err != nil || len(vs) != 0 {
		t.Fatalf("p2 versions of p1's prompt: %+v, %v", vs, err)
	}
}
