// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

func promptArchiveVersion(tenant, name, externalID string, day int) core.ArchivedPrompt {
	return core.ArchivedPrompt{Tenant: tenant, Name: name, Spec: core.PromptSpec{Type: "text", Text: "Hi " + externalID},
		Source: "git", OriginAt: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, day), ExternalID: externalID}
}

// promptArchiveStored answers the stored versions of (tenant, name) in project p1 as "version:external_id", oldest first.
func promptArchiveStored(t *testing.T, st *store.PG, tenant, name string) string {
	t.Helper()
	var out string
	err := st.Pool().QueryRow(context.Background(), `SELECT coalesce(string_agg(version || ':' || external_id, ' ' ORDER BY version), '')
		FROM prompt_archive WHERE project = 'p1' AND tenant = $1 AND name = $2`, tenant, name).Scan(&out)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Versions number per (tenant, name) in body order; a stored or repeated external_id is skipped; an older line is
// appended and counted out of order; chunks of 1,000 continue the numbering; a dry run writes nothing.
func TestImportPromptArchive(t *testing.T) {
	ctx := context.Background()
	st := outcomeStore(t, "p1")
	lines := []core.ArchivedPrompt{
		promptArchiveVersion("", "support/reply", "g1", 1),
		promptArchiveVersion("acme", "support/reply", "a1", 1),
		promptArchiveVersion("", "support/reply", "g2", 5),
		promptArchiveVersion("", "support/reply", "g3", 3), // older than g2: appended, out of order
		promptArchiveVersion("", "support/reply", "g1", 9), // g1 again: skipped
	}
	want := core.PromptArchiveResult{Inserted: 4, Skipped: 1, OutOfOrder: 1}
	dry := want
	dry.DryRun = true
	if got, err := st.ImportPromptArchive(ctx, "p1", "importer", lines, true); err != nil || got != dry {
		t.Fatalf("dry run = %+v, %v; want %+v", got, err, dry)
	}
	if v := promptArchiveStored(t, st, "", "support/reply"); v != "" {
		t.Fatalf("a dry run stored %q", v)
	}
	if got, err := st.ImportPromptArchive(ctx, "p1", "importer", lines, false); err != nil || got != want {
		t.Fatalf("import = %+v, %v; want %+v", got, err, want)
	}
	if got, err := st.ImportPromptArchive(ctx, "p1", "importer", lines, false); err != nil || got != (core.PromptArchiveResult{Skipped: 5}) {
		t.Fatalf("import again = %+v, %v; want 5 skipped", got, err)
	}
	more := []core.ArchivedPrompt{promptArchiveVersion("", "support/reply", "g4", 6)}
	for i := range 2500 {
		more = append(more, promptArchiveVersion("", "bulk", fmt.Sprintf("b%d", i), i))
	}
	if got, err := st.ImportPromptArchive(ctx, "p1", "importer", more, false); err != nil || got != (core.PromptArchiveResult{Inserted: 2501}) {
		t.Fatalf("import of 2,501 = %+v, %v", got, err)
	}
	if v := promptArchiveStored(t, st, "", "support/reply"); v != "1:g1 2:g2 3:g3 4:g4" {
		t.Errorf("support/reply versions %q", v)
	}
	if v := promptArchiveStored(t, st, "acme", "support/reply"); v != "1:a1" {
		t.Errorf("acme support/reply versions %q", v)
	}
	if v := strings.Fields(promptArchiveStored(t, st, "", "bulk")); len(v) != 2500 || v[0] != "1:b0" || v[2499] != "2500:b2499" {
		t.Errorf("bulk: %d versions, first %v", len(v), v[:min(2, len(v))])
	}
}

// Two imports of one name at once number its versions 1 to 3,000 with no gap and no clash: each chunk takes the
// project's archive lock before it reads the newest version.
func TestPromptArchiveConcurrentImports(t *testing.T) {
	ctx := context.Background()
	st := outcomeStore(t, "p1")
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for w := range 2 {
		var lines []core.ArchivedPrompt
		for i := range 1500 {
			lines = append(lines, promptArchiveVersion("", "shared", fmt.Sprintf("w%d-%d", w, i), i))
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[w] = st.ImportPromptArchive(ctx, "p1", "importer", lines, false)
		}()
	}
	wg.Wait()
	var n, distinct, newest int64
	err := st.Pool().QueryRow(ctx, `SELECT count(*), count(DISTINCT version), max(version) FROM prompt_archive
		WHERE project = 'p1' AND name = 'shared'`).Scan(&n, &distinct, &newest)
	if err != nil || errs[0] != nil || errs[1] != nil || n != 3000 || distinct != 3000 || newest != 3000 {
		t.Fatalf("%d rows, %d versions, newest %d (%v, %v, %v); want 3000 of each", n, distinct, newest, err, errs[0], errs[1])
	}
}

// 100,000 versions of 1,000 prompts in 10 tenants, the size the archive is built for, import in one call.
func TestPromptArchiveHundredThousand(t *testing.T) {
	if testing.Short() {
		t.Skip("imports 100,000 versions")
	}
	ctx := context.Background()
	st := outcomeStore(t, "p1")
	lines := make([]core.ArchivedPrompt, 0, 100000)
	for v := range 100 {
		for p := range 1000 {
			lines = append(lines, promptArchiveVersion(fmt.Sprintf("t%d", p%10), fmt.Sprintf("app/p%d", p), fmt.Sprintf("x%d-%d", p, v), v))
		}
	}
	if got, err := st.ImportPromptArchive(ctx, "p1", "importer", lines, false); err != nil || got.Inserted != 100000 || got.OutOfOrder != 0 {
		t.Fatalf("import = %+v, %v", got, err)
	}
	var prompts, most, newest int64
	err := st.Pool().QueryRow(ctx, `SELECT count(*), max(n), max(v) FROM (SELECT count(*) AS n, max(version) AS v
		FROM prompt_archive WHERE project = 'p1' GROUP BY tenant, name) g`).Scan(&prompts, &most, &newest)
	if err != nil || prompts != 1000 || most != 100 || newest != 100 {
		t.Fatalf("%d prompts, at most %d versions, newest %d (%v); want 1000, 100, 100", prompts, most, newest, err)
	}
}
