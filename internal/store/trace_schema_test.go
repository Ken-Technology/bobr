// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

const (
	traceA = "0af7651916cd43dd8448eb211c80319a"
	traceB = "0af7651916cd43dd8448eb211c80319b"
	traceC = "0af7651916cd43dd8448eb211c80319c"
	traceD = "0af7651916cd43dd8448eb211c80319d"
)

// insertSpan is a direct insert of one span with the columns that have no default.
const insertSpan = `INSERT INTO spans (project, trace_id, span_id, id, name, type, kind, started_at, ended_at, status, level)
	VALUES ($1, $2, $3, $4, 'lookup_order', $5, 'internal', $6, $6, 'ok', $7)`

// tracesDirty answers the marked traces as "project trace_id", in order.
func tracesDirty(t *testing.T, st *store.PG) []string {
	t.Helper()
	rows, err := st.Pool().Query(context.Background(), `SELECT project || ' ' || trace_id FROM traces_dirty ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// Inserting spans, or ledger rows made inside an app span, marks their traces dirty once each.
func TestTracesDirtyTriggers(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	at := time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)
	check := func(step string, want ...string) {
		t.Helper()
		if got := tracesDirty(t, st); !slices.Equal(got, want) {
			t.Fatalf("%s: marked %q, want %q", step, got, want)
		}
	}

	// Two spans of A and one of B in one statement.
	if _, err := st.Pool().Exec(ctx, `INSERT INTO spans (project, trace_id, span_id, id, name, type, kind, started_at, ended_at, status)
		VALUES ('p1', $1, '00f067aa0ba902b1', $3, 'a1', 'agent', 'internal', $5, $5, 'ok'),
		       ('p1', $1, '00f067aa0ba902b2', $4, 'a2', 'tool', 'client', $5, $5, 'error'),
		       ('p1', $2, '00f067aa0ba902b3', $6, 'b1', 'span', 'server', $5, $5, 'unset')`,
		traceA, traceB, core.NewID(), core.NewID(), at, core.NewID()); err != nil {
		t.Fatal(err)
	}
	check("spans of A and B", "p1 "+traceA, "p1 "+traceB)

	// A call made inside an app span marks its trace; one with no parent span marks nothing.
	inSpan := callRow(core.NewID(), 1, "support.reply", at)
	inSpan.Project, inSpan.TraceID, inSpan.ParentSpanID = "p1", traceC, "00f067aa0ba902b7"
	noParent := callRow(core.NewID(), 1, "support.reply", at)
	noParent.Project, noParent.TraceID = "p1", traceD
	if n, err := st.InsertCalls(ctx, []core.CallRow{inSpan, noParent}); err != nil || n != 2 {
		t.Fatalf("insert calls: %d %v", n, err)
	}
	check("calls of C and D", "p1 "+traceA, "p1 "+traceB, "p1 "+traceC)

	// Another span of A keeps one mark for A.
	if _, err := st.Pool().Exec(ctx, insertSpan, "p1", traceA, "00f067aa0ba902b4", core.NewID(), "chain", at, "default"); err != nil {
		t.Fatal(err)
	}
	check("another span of A", "p1 "+traceA, "p1 "+traceB, "p1 "+traceC)
}

// The tables refuse what the contract rules out.
func TestSpansChecks(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	at := time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)
	if _, err := st.Pool().Exec(ctx, insertSpan, "p1", traceA, "00f067aa0ba902b1", core.NewID(), "tool", at, "warning"); err != nil {
		t.Fatalf("a good span: %v", err)
	}
	for _, c := range []struct{ name, typ, level string }{{"type robot", "robot", "default"}, {"level loud", "tool", "loud"}} {
		if _, err := st.Pool().Exec(ctx, insertSpan, "p1", traceA, "00f067aa0ba902b2", core.NewID(), c.typ, at, c.level); err == nil {
			t.Errorf("%s: stored", c.name)
		}
	}

	comment := `INSERT INTO trace_comments (id, project, trace_id, session_id, author, body) VALUES ($1, 'p1', $2, $3, 'ana', '\x00')`
	if _, err := st.Pool().Exec(ctx, comment, core.NewID(), "", "sess-42"); err != nil {
		t.Fatalf("a comment on a session: %v", err)
	}
	if _, err := st.Pool().Exec(ctx, comment, core.NewID(), "", ""); err == nil {
		t.Error("a comment with neither trace nor session: stored")
	}

	media := `INSERT INTO trace_media (id, project, content_type, size, sha256, source, expires_at)
		VALUES ($1, $2, 'image/png', 4, '9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08', 'upload', $3)`
	if _, err := st.Pool().Exec(ctx, media, core.NewID(), "p1", at); err != nil {
		t.Fatalf("a media row: %v", err)
	}
	if _, err := st.Pool().Exec(ctx, media, core.NewID(), "p1", at); err == nil {
		t.Error("a second media row of p1 with the same sha256: stored")
	}
	if _, err := st.Pool().Exec(ctx, media, core.NewID(), "p2", at); err != nil {
		t.Errorf("the same sha256 in p2: %v", err)
	}
}
