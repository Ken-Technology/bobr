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

	vs, cut, err := st.ListArchivedPromptVersions(ctx, "p1", "", "support/a", 0, 10, 1<<20)
	if err != nil || cut || len(vs) != 2 || vs[0].Version != 1 || vs[0].ExternalID != "e1" || vs[1].ExternalID != "e4" ||
		!strings.Contains(string(vs[0].Spec), "Hi e1") || vs[0].ImportedBy != "importer" || string(vs[0].Meta) != "{}" {
		t.Fatalf("versions: %+v, %v, %v", vs, cut, err)
	}
	if vs, cut, err := st.ListArchivedPromptVersions(ctx, "p1", "", "support/a", 1, 10, 1<<20); err != nil || cut || len(vs) != 1 ||
		vs[0].Version != 2 {
		t.Fatalf("versions after 1: %+v, %v, %v", vs, cut, err)
	}
	if vs, cut, err := st.ListArchivedPromptVersions(ctx, "p2", "", "support/a", 0, 10, 1<<20); err != nil || cut || len(vs) != 0 {
		t.Fatalf("p2 versions of p1's prompt: %+v, %v, %v", vs, cut, err)
	}
}

// A read of versions stops at maxStored bytes of spec and meta as stored, keeping the first whatever its size, and
// says it stopped with versions left; the next read after the last one kept goes on from there.
func TestPromptArchiveVersionsStoredBytes(t *testing.T) {
	ctx := context.Background()
	st := outcomeStore(t, "p1")
	var lines []core.ArchivedPrompt
	for i := range 5 {
		l := promptArchiveVersion("", "support/big", fmt.Sprintf("b%d", i), i)
		l.Spec.Text = strings.Repeat("x", 100_000)
		lines = append(lines, l)
	}
	if _, err := st.ImportPromptArchive(ctx, "p1", "importer", lines, false); err != nil {
		t.Fatal(err)
	}
	read := func(after int64, maxStored int) string {
		t.Helper()
		vs, cut, err := st.ListArchivedPromptVersions(ctx, "p1", "", "support/big", after, 10, maxStored)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, v := range vs {
			out = append(out, fmt.Sprint(v.Version))
		}
		return fmt.Sprintf("%s cut %v", strings.Join(out, " "), cut)
	}
	for _, c := range []struct {
		after     int64
		maxStored int
		want      string
	}{
		{0, 250_000, "1 2 cut true"}, // a version stores about 100 KB: a third would pass 250,000 bytes
		{2, 250_000, "3 4 cut true"},
		{4, 250_000, "5 cut false"},
		{0, 1, "1 cut true"}, // the first is kept whatever its size
		{0, 1 << 20, "1 2 3 4 5 cut false"},
	} {
		if got := read(c.after, c.maxStored); got != c.want {
			t.Errorf("after %d, at most %d bytes: %s, want %s", c.after, c.maxStored, got, c.want)
		}
	}
}
