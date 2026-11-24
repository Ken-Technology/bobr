// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// The usage columns of migration 0800 round-trip through GetCall and ListCalls, no facts store {} and read back
// nil, and facts that fail core.ValidFacts are stored as {} while the row still goes in.
func TestAdaptersCallColumns(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	t0 := time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)

	full := callRow(core.NewID(), 1, "art.render", t0)
	full.Usage.Facts = map[string]string{"size": "1024x1792"}
	full.Usage.UnitsCounted = true
	full.Usage.AudioInputTokens, full.Usage.ImageInputTokens, full.Usage.AudioOutputTokens, full.Usage.ImageOutputTokens = 1, 2, 3, 4

	none := callRow(core.NewID(), 1, "art.render", t0.Add(time.Second))

	tooMany := callRow(core.NewID(), 1, "art.render", t0.Add(2*time.Second))
	tooMany.Usage.Facts = map[string]string{}
	for i := range 9 {
		tooMany.Usage.Facts[fmt.Sprintf("k%d", i)] = "v"
	}

	if n, err := st.InsertCalls(ctx, []core.CallRow{full, none, tooMany}); err != nil || n != 3 {
		t.Fatalf("insert: %d %v", n, err)
	}

	got, err := st.GetCall(ctx, ledgerProject, full.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(*got, full) {
		t.Errorf("GetCall:\ngot  %+v\nwant %+v", got.Usage, full.Usage)
	}
	listed, _, err := st.ListCalls(ctx, ledgerProject, core.CallFilter{CallID: full.CallID})
	if err != nil || len(listed) != 1 {
		t.Fatalf("ListCalls: %v %d", err, len(listed))
	}
	if !reflect.DeepEqual(listed[0], full) {
		t.Errorf("ListCalls:\ngot  %+v\nwant %+v", listed[0].Usage, full.Usage)
	}

	for _, r := range []core.CallRow{none, tooMany} {
		var facts string
		if err := st.Pool().QueryRow(ctx, `SELECT facts::text FROM calls WHERE id = $1`, r.ID).Scan(&facts); err != nil {
			t.Fatal(err)
		}
		if facts != "{}" {
			t.Errorf("row with %d facts stored facts %s, want {}", len(r.Usage.Facts), facts)
		}
		got, err := st.GetCall(ctx, ledgerProject, r.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Usage.Facts != nil {
			t.Errorf("row with %d facts reads back facts %v, want nil", len(r.Usage.Facts), got.Usage.Facts)
		}
	}
}

// Migration 0800: the verdict tables refuse a second row with the same key, verdict_daily keeps one row per
// kind, and calls rows written without the new columns read their defaults.
func TestAdaptersMigration(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	pool := st.Pool()
	now := time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)

	callID := core.NewID()
	insertVerdict := `INSERT INTO call_verdicts (call_id, item_id, question_id, project, operation, vendor, vendor_model,
		kind, value_num, probability_source, created_at, expires_at)
		VALUES ($1, 'item-1', 'q-1', 'demo', 'grade.reply', 'fake-a', 'judge-1', 'boolean', 1, 'vendor', $2, $3)`
	if _, err := pool.Exec(ctx, insertVerdict, callID, now, now.Add(time.Hour)); err != nil {
		t.Fatalf("first verdict: %v", err)
	}
	if _, err := pool.Exec(ctx, insertVerdict, callID, now, now.Add(time.Hour)); err == nil {
		t.Error("a second call_verdicts row with the same (call_id, item_id, question_id) was accepted")
	}

	insertDaily := `INSERT INTO verdict_daily (project, operation, question_id, kind, vendor, vendor_model, day, choice, n)
		VALUES ('demo', 'grade.reply', 'q-1', $1, 'fake-a', 'judge-1', '2026-11-22', '', 1)`
	if _, err := pool.Exec(ctx, insertDaily, "boolean"); err != nil {
		t.Fatalf("first verdict_daily row: %v", err)
	}
	if _, err := pool.Exec(ctx, insertDaily, "boolean"); err == nil {
		t.Error("a second verdict_daily row with the same key was accepted")
	}
	if _, err := pool.Exec(ctx, insertDaily, "score"); err != nil {
		t.Errorf("a verdict_daily row that differs only in kind was refused: %v", err)
	}

	id := core.NewID()
	if _, err := pool.Exec(ctx, `INSERT INTO calls (id, call_id, attempt, project, started_at, operation, grp, variant,
		type, model, vendor, vendor_model, status, cost_source, trusted, source)
		VALUES ($1, $1, 1, 'demo', $2, 'old.row', 'support', 'default', 'chat', 'small-1', 'fake-a', 'small-1', 'ok',
		'none', true, 'gateway')`, id, now); err != nil {
		t.Fatal(err)
	}
	var facts string
	var counted bool
	var audioIn, imageIn, audioOut, imageOut int64
	if err := pool.QueryRow(ctx, `SELECT facts::text, units_counted, audio_input_tokens, image_input_tokens,
		audio_output_tokens, image_output_tokens FROM calls WHERE id = $1`, id).
		Scan(&facts, &counted, &audioIn, &imageIn, &audioOut, &imageOut); err != nil {
		t.Fatal(err)
	}
	if facts != "{}" || counted || audioIn != 0 || imageIn != 0 || audioOut != 0 || imageOut != 0 {
		t.Errorf("defaults: facts %s, units_counted %v, counts %d %d %d %d", facts, counted, audioIn, imageIn, audioOut, imageOut)
	}
}

// The verdict store methods answer store.ErrNotBuilt until tasks 06 and 21 fill them.
func TestAdaptersVerdictStubs(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	_, listErr := st.ListVerdicts(ctx, "demo", core.NewID())
	_, sweepErr := st.SweepVerdicts(ctx, time.Now())
	_, dailyErr := st.ListVerdictDaily(ctx, core.VerdictFilter{Project: "demo"})
	for name, err := range map[string]error{
		"InsertVerdicts":   st.InsertVerdicts(ctx, []core.VerdictRow{{CallID: core.NewID()}}),
		"ListVerdicts":     listErr,
		"SweepVerdicts":    sweepErr,
		"ListVerdictDaily": dailyErr,
	} {
		if !errors.Is(err, store.ErrNotBuilt) {
			t.Errorf("%s: %v, want store.ErrNotBuilt", name, err)
		}
	}
}
