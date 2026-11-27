// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// promptStatsRow is one ledger row of a prompt version for the stats tests.
func promptStatsRow(project, prompt string, version int64, callID string, attempt int, at time.Time, status string,
	latency int64, cost float64, in, out int64) core.CallRow {
	id := callID
	if attempt > 1 {
		id = core.NewID()
	}
	src := core.CostPriceTable
	if cost == 0 {
		src = core.CostNone
	}
	return core.CallRow{ID: id, CallID: callID, Attempt: attempt, Project: project, StartedAt: at, Operation: "support.reply",
		Group: "support", Variant: "default", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", VendorModel: "small-1",
		Status: status, Usage: core.Usage{InputTokens: in, OutputTokens: out}, CostUSD: cost, CostSource: src, LatencyMS: latency,
		CacheStatus: "off", Trusted: true, Source: "gateway", PromptName: prompt, PromptVersion: version}
}

func TestPromptStats(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	since := time.Now().Add(-24 * time.Hour).UTC()
	at := since.Add(time.Hour)
	const name = "support/reply-system"
	a, b, c, d := core.NewID(), core.NewID(), core.NewID(), core.NewID()
	rows := []core.CallRow{
		// v1, call A: one ok attempt.
		promptStatsRow("ps-p1", name, 1, a, 1, at, "ok", 100, 0.002, 10, 4),
		// v1, call B: a failed attempt, then an ok one.
		promptStatsRow("ps-p1", name, 1, b, 1, at, "error", 50, 0, 0, 0),
		promptStatsRow("ps-p1", name, 1, b, 2, at.Add(time.Second), "ok", 300, 0.004, 30, 8),
		// v1, call C: refused before any vendor attempt.
		promptStatsRow("ps-p1", name, 1, c, 1, at, "refused", 0, 0, 0, 0),
		// v2, call D.
		promptStatsRow("ps-p1", name, 2, d, 1, at, "ok", 200, 0.001, 5, 2),
		// None of these is counted: test spend, another prompt, another project, before since.
		promptStatsRow("ps-p1", name, 1, core.NewID(), 1, at, "ok", 9000, 1, 999, 999),
		promptStatsRow("ps-p1", "other/p", 1, core.NewID(), 1, at, "ok", 9000, 1, 999, 999),
		promptStatsRow("ps-p2", name, 1, core.NewID(), 1, at, "ok", 9000, 1, 999, 999),
		promptStatsRow("ps-p1", name, 1, core.NewID(), 1, since.Add(-time.Minute), "ok", 9000, 1, 999, 999),
	}
	rows[5].Run = "playground-x"
	if _, err := st.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}

	got, err := st.PromptStats(ctx, "ps-p1", name, since)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Version != 2 || got[1].Version != 1 {
		t.Fatalf("PromptStats = %+v, want v2 then v1", got)
	}
	v1, v2 := got[1], got[0]
	if v1.Calls != 3 || v1.Refused != 1 || v1.Errors != 1 || math.Abs(v1.CostUSD-0.006) > 1e-9 || v1.P50MS != 200 ||
		v1.P95MS != 290 || v1.MeanInputTokens != 20 || v1.MeanOutputTokens != 6 {
		t.Errorf("v1 = %+v", v1)
	}
	if v2.Calls != 1 || v2.Refused != 0 || v2.Errors != 0 || math.Abs(v2.CostUSD-0.001) > 1e-9 || v2.P50MS != 200 ||
		v2.P95MS != 200 || v2.MeanInputTokens != 5 || v2.MeanOutputTokens != 2 {
		t.Errorf("v2 = %+v", v2)
	}

	// A version whose calls were all refused has no ok attempt: its latency and token means are 0.
	refused := promptStatsRow("ps-p1", "support/refused", 1, core.NewID(), 1, at, "refused", 0, 0, 0, 0)
	if _, err := st.InsertCalls(ctx, []core.CallRow{refused}); err != nil {
		t.Fatal(err)
	}
	if got, err := st.PromptStats(ctx, "ps-p1", "support/refused", since); err != nil || len(got) != 1 ||
		got[0] != (core.PromptVersionStats{Version: 1, Calls: 1, Refused: 1}) {
		t.Errorf("all refused: %+v, %v", got, err)
	}

	// A prompt with no rows gives an empty slice and no error.
	if got, err := st.PromptStats(ctx, "ps-p1", "support/none", since); err != nil || got == nil || len(got) != 0 {
		t.Errorf("no rows: %#v, %v", got, err)
	}
}

// TestPromptStatsPlan: the generic plan of the stats query, the one a prepared statement can switch to, reads calls
// through the partial index calls_prompt. With sequential scans off, the planner takes an index whenever one serves.
func TestPromptStatsPlan(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SET LOCAL enable_seqscan = off"); err != nil {
		t.Fatal(err)
	}
	// The simple protocol sends the $n parameters to the server as they are, which GENERIC_PLAN plans for.
	res, err := tx.Conn().PgConn().Exec(ctx, "EXPLAIN (GENERIC_PLAN, FORMAT JSON) "+store.PromptStatsSQL).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || len(res[0].Rows) != 1 {
		t.Fatalf("explain answered %d results", len(res))
	}
	if plan := string(res[0].Rows[0][0]); !strings.Contains(plan, `"Index Name": "calls_prompt"`) {
		t.Errorf("the generic plan does not read calls_prompt: %s", plan)
	}
}
