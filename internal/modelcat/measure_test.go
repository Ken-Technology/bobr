// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/outbound"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/store"
)

// measureRow is a production row of project demo and family swift on model at the given time: the rows the
// measure counts.
func measureRow(model string, at time.Time, cost float64, u core.Usage) core.CallRow {
	id := core.NewID()
	return core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: at, Operation: "support.reply",
		Group: "support", Variant: "default", Type: core.TypeChat, Model: model, Vendor: "fake-a", VendorModel: model + "-v",
		Status: "ok", Usage: u, CostUSD: cost, CostSource: core.CostPriceTable, Trusted: true, Source: core.SourceGateway,
		Family: "swift", Payer: core.PayerOperator}
}

// measureBeforeRow is one of the 20 calls on swift-2 before the move: 12 input and 5 output tokens for 0.001.
func measureBeforeRow(at time.Time) core.CallRow {
	return measureRow("swift-2", at, 0.001, core.Usage{InputTokens: 12, OutputTokens: 5})
}

// measureAfterRow is one of the 14 calls on swift-3 after the move: 12 input, 40 reasoning and 9 output tokens
// for 0.0013.
func measureAfterRow(at time.Time) core.CallRow {
	return measureRow("swift-3", at, 0.0013, core.Usage{InputTokens: 12, ReasoningTokens: 40, OutputTokens: 9})
}

// measureSeed stores a swift move from swift-2 to swift-3 made at the clock's time with predicted 0.0192 a month,
// and the given rows. With withRows, 20 calls on swift-2 in the day before the move and 14 on swift-3 in the
// week after come first.
func measureSeed(t *testing.T, e *dbEnv, withRows bool, extra ...core.CallRow) core.Move {
	t.Helper()
	ctx := context.Background()
	at := e.clock.Now()
	var rows []core.CallRow
	if withRows {
		for i := range 20 {
			rows = append(rows, measureBeforeRow(at.Add(-23*time.Hour+time.Duration(i)*time.Hour)))
		}
		for i := range 14 {
			rows = append(rows, measureAfterRow(at.Add(time.Hour+time.Duration(i)*11*time.Hour)))
		}
	}
	rows = append(rows, extra...)
	if len(rows) > 0 {
		if _, err := e.st.InsertCalls(ctx, rows); err != nil {
			t.Fatal(err)
		}
	}
	predicted := 0.0192
	m, err := e.st.AddMove(ctx, core.Move{Project: "demo", Family: "swift", ChangeID: 1, FromModel: "swift-2", ToModel: "swift-3",
		ToCatalog: "acme/swift-3", Trigger: "catalog",
		Predicted: core.Estimate{From: "swift-2", To: "swift-3", DeltaMonthlyUSD: &predicted}, CreatedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// measureRound runs one Measure round.
func measureRound(t *testing.T, s *Service) {
	t.Helper()
	if err := s.Measure(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// measureMoveNow reads the move back.
func measureMoveNow(t *testing.T, e *dbEnv, id int64) core.Move {
	t.Helper()
	moves, err := e.st.ListMoves(context.Background(), "demo", "swift")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range moves {
		if m.ID == id {
			return m
		}
	}
	t.Fatalf("move %d not found", id)
	return core.Move{}
}

// measureNotices answers project demo's family.measured notices, newest first.
func measureNotices(t *testing.T, e *dbEnv) []core.Notice {
	t.Helper()
	ns, err := e.st.ListNotices(context.Background(), core.NoticeQuery{Project: "demo", Type: "family.measured"})
	if err != nil {
		t.Fatal(err)
	}
	return ns
}

// measureDecode decodes JSON into a generic value, so two documents compare by content.
func measureDecode(t *testing.T, raw []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return v
}

// measureExpected is the measured JSON of the seeded move made at at: 20 calls before over one day, 14 after.
func measureExpected(at time.Time) string {
	ts := func(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
	return fmt.Sprintf(`{
		"delta_monthly_usd": 0.18, "delta_percent": 30, "predicted_delta_monthly_usd": 0.0192, "unknown": "",
		"before": {"model": "swift-2", "from": %q, "until": %q, "calls": 20, "cost_usd": 0.02, "cost_per_call_usd": 0.001,
			"tokens_per_call": {"input": 12, "cache_read": 0, "cache_write": 0, "cache_write_long": 0, "reasoning": 0, "output": 5},
			"units_per_call": 0},
		"after": {"model": "swift-3", "from": %q, "until": %q, "calls": 14, "cost_usd": 0.0182, "cost_per_call_usd": 0.0013,
			"tokens_per_call": {"input": 12, "cache_read": 0, "cache_write": 0, "cache_write_long": 0, "reasoning": 40, "output": 9},
			"units_per_call": 0}}`,
		ts(at.Add(-30*24*time.Hour)), ts(at), ts(at), ts(at.Add(7*24*time.Hour)))
}

const measureExampleText = `swift: 7 days on swift-3, measured against swift-2's 30 days before the move.
Monthly change: measured +$0.1800, predicted +$0.0192, at the same calls a month.
Cost per call: $0.0010 on swift-2, $0.0013 on swift-3 (+30%), from 20 calls before and 14 after.
Tokens per call: input 12 -> 12, reasoning 0 -> 40, output 5 -> 9.`

// measureWantMeasured checks that the move is measured as the seeded rows give, at measuredAt.
func measureWantMeasured(t *testing.T, e *dbEnv, mv core.Move, measuredAt time.Time) {
	t.Helper()
	got := measureMoveNow(t, e, mv.ID)
	if got.MeasuredAt == nil || !got.MeasuredAt.Equal(measuredAt) || got.Status != "moved" {
		t.Fatalf("move after the measure: measured_at %v, status %s; want %v and moved", got.MeasuredAt, got.Status, measuredAt)
	}
	if want := measureDecode(t, []byte(measureExpected(mv.CreatedAt))); !reflect.DeepEqual(measureDecode(t, got.Measured), want) {
		t.Fatalf("measured:\n got %s\nwant %s", got.Measured, measureExpected(mv.CreatedAt))
	}
}

func TestMeasureAfterSevenDays(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	mv := measureSeed(t, e, true)

	e.clock.Add(6 * 24 * time.Hour)
	measureRound(t, e.s)
	if got := measureMoveNow(t, e, mv.ID); got.Measured != nil || got.MeasuredAt != nil {
		t.Fatalf("measured after 6 days: %s", got.Measured)
	}
	if ns := measureNotices(t, e); len(ns) != 0 {
		t.Fatalf("notices after 6 days: %+v", ns)
	}

	e.clock.Add(24 * time.Hour)
	measureRound(t, e.s)
	measureWantMeasured(t, e, mv, e.clock.Now())
	ns := measureNotices(t, e)
	if len(ns) != 1 {
		t.Fatalf("%d family.measured notices after 7 days, want 1", len(ns))
	}
	n := ns[0]
	if n.Subject != "family:swift" || n.Text != measureExampleText {
		t.Errorf("notice subject %q, text:\n%s\nwant family:swift and:\n%s", n.Subject, n.Text, measureExampleText)
	}
	var data struct {
		MoveID    int64           `json:"move_id"`
		Family    string          `json:"family"`
		FromModel string          `json:"from_model"`
		ToModel   string          `json:"to_model"`
		Measured  json.RawMessage `json:"measured"`
	}
	if err := json.Unmarshal(n.Data, &data); err != nil {
		t.Fatal(err)
	}
	if data.MoveID != mv.ID || data.Family != "swift" || data.FromModel != "swift-2" || data.ToModel != "swift-3" ||
		!reflect.DeepEqual(measureDecode(t, data.Measured), measureDecode(t, []byte(measureExpected(mv.CreatedAt)))) {
		t.Errorf("notice data %s", n.Data)
	}

	e.clock.Add(time.Hour)
	measureRound(t, e.s)
	if ns := measureNotices(t, e); len(ns) != 1 {
		t.Fatalf("%d family.measured notices after a third round, want 1", len(ns))
	}
}

func TestMeasureUsesProductionRowsOnly(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	at := e.clock.Now()
	var skipped []core.CallRow
	for _, change := range []func(r *core.CallRow){
		func(r *core.CallRow) { r.Status = "error" },
		func(r *core.CallRow) { r.Trusted = false },
		func(r *core.CallRow) { r.Source = "ingest" },
		func(r *core.CallRow) { r.Run = "tag-1" },
		func(r *core.CallRow) { r.Payer, r.TenantKeyID = core.PayerTenant, "tk-1" },
		func(r *core.CallRow) { r.Family = "other" },
		func(r *core.CallRow) { r.Project = "other" },
	} {
		for _, r := range []core.CallRow{measureBeforeRow(at.Add(-2 * time.Hour)), measureAfterRow(at.Add(2 * time.Hour))} {
			r.CostUSD, r.Usage.InputTokens, r.Usage.OutputTokens = 5, 1000, 1000
			change(&r)
			skipped = append(skipped, r)
		}
	}
	big := func(r core.CallRow) core.CallRow {
		r.CostUSD, r.Usage.InputTokens, r.Usage.OutputTokens = 5, 1000, 1000
		return r
	}
	skipped = append(skipped,
		big(measureRow("swift-9", at.Add(-2*time.Hour), 0, core.Usage{})), // another model, before
		big(measureRow("swift-9", at.Add(2*time.Hour), 0, core.Usage{})),  // another model, after
		big(measureAfterRow(at.Add(-2*time.Hour))),                        // the new model before the move
		big(measureBeforeRow(at.Add(2*time.Hour))),                        // the old model after the move
		big(measureBeforeRow(at.Add(-30*24*time.Hour-time.Minute))),       // before the 30 days
		big(measureAfterRow(at.Add(7*24*time.Hour))),                      // after the 7 days
		big(measureAfterRow(at.Add(7*24*time.Hour+time.Minute))),          // after the 7 days
		big(measureBeforeRow(at.Add(-31*24*time.Hour))),                   // before the 30 days
	)
	mv := measureSeed(t, e, true, skipped...)

	e.clock.Add(7*24*time.Hour + time.Hour)
	measureRound(t, e.s)
	measureWantMeasured(t, e, mv, e.clock.Now())
}

func TestMeasureWithNoCallsAfter(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	at := e.clock.Now()
	var before []core.CallRow
	for i := range 20 {
		before = append(before, measureBeforeRow(at.Add(-23*time.Hour+time.Duration(i)*time.Hour)))
	}
	mv := measureSeed(t, e, false, before...)

	e.clock.Add(7 * 24 * time.Hour)
	measureRound(t, e.s)
	got := measureMoveNow(t, e, mv.ID)
	if got.MeasuredAt == nil {
		t.Fatal("not measured")
	}
	var m map[string]any
	if err := json.Unmarshal(got.Measured, &m); err != nil {
		t.Fatal(err)
	}
	after, _ := m["after"].(map[string]any)
	if v, ok := m["delta_monthly_usd"]; !ok || v != nil {
		t.Errorf("delta_monthly_usd %v (present %v), want null", v, ok)
	}
	if v, ok := m["delta_percent"]; !ok || v != nil {
		t.Errorf("delta_percent %v (present %v), want null", v, ok)
	}
	if m["unknown"] != "no calls on swift-3 in the 7 days after the move" || m["predicted_delta_monthly_usd"] != 0.0192 ||
		after["calls"] != 0.0 || after["cost_per_call_usd"] != 0.0 {
		t.Errorf("measured %s", got.Measured)
	}
	ns := measureNotices(t, e)
	if len(ns) != 1 || ns[0].Subject != "family:swift" {
		t.Fatalf("notices %+v, want one about family:swift", ns)
	}
	want := `swift: 7 days on swift-3, measured against swift-2's 30 days before the move.
Monthly change: measured unknown: no calls on swift-3 in the 7 days after the move; predicted +$0.0192.
Cost per call: $0.0010 on swift-2; no calls on swift-3 yet.`
	if ns[0].Text != want {
		t.Errorf("text:\n%s\nwant:\n%s", ns[0].Text, want)
	}
}

// measureRaceStore changes each move DueMeasures reads right after the read, as another writer would.
type measureRaceStore struct {
	*store.PG
	change func(m *core.Move)
}

func (r *measureRaceStore) DueMeasures(ctx context.Context, createdBefore time.Time, limit int) ([]core.Move, error) {
	moves, err := r.PG.DueMeasures(ctx, createdBefore, limit)
	for _, m := range moves {
		r.change(&m)
		if err := r.PG.UpdateMove(ctx, m); err != nil {
			return nil, err
		}
	}
	return moves, err
}

// measureRaceService is e's service on a store that changes each move right after DueMeasures reads it.
func measureRaceService(e *dbEnv, change func(m *core.Move)) *Service {
	st := &measureRaceStore{PG: e.st, change: change}
	log := slog.New(slog.DiscardHandler)
	return New(Options{Store: st, Registry: registry.New(st, time.Minute, log), Client: outbound.NewClient(false),
		Clock: e.clock, Log: log})
}

func TestMeasureKeepsOtherFields(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	mv := measureSeed(t, e, true)
	evals := []core.CompareResult{{ID: "run-1", Operation: "support.reply", Cases: 12, Done: true}}
	s := measureRaceService(e, func(m *core.Move) { m.Evals = evals })

	e.clock.Add(7 * 24 * time.Hour)
	measureRound(t, s)
	measureWantMeasured(t, e, mv, e.clock.Now())
	if got := measureMoveNow(t, e, mv.ID); !reflect.DeepEqual(got.Evals, evals) {
		t.Errorf("evals after the measure %+v, want %+v", got.Evals, evals)
	}
}

func TestMeasureSkipsRevertedMoves(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	mv := measureSeed(t, e, true)

	e.clock.Add(3 * 24 * time.Hour)
	measureRound(t, e.s)
	reverted := measureMoveNow(t, e, mv.ID)
	reverted.Status = "reverted"
	if err := e.st.UpdateMove(context.Background(), reverted); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		e.clock.Add(4 * 24 * time.Hour)
		measureRound(t, e.s)
	}
	if got := measureMoveNow(t, e, mv.ID); got.Measured != nil || got.MeasuredAt != nil {
		t.Errorf("a reverted move was measured: %s", got.Measured)
	}

	// A move reverted after DueMeasures read it is skipped too.
	e2 := newDBEnv(t, config.Config{})
	mv2 := measureSeed(t, e2, true)
	s := measureRaceService(e2, func(m *core.Move) { m.Status = "reverted" })
	e2.clock.Add(7 * 24 * time.Hour)
	measureRound(t, s)
	if got := measureMoveNow(t, e2, mv2.ID); got.Measured != nil || got.MeasuredAt != nil || got.Status != "reverted" {
		t.Errorf("a move reverted during the round was measured: %s (status %s)", got.Measured, got.Status)
	}

	for _, env := range []*dbEnv{e, e2} {
		if ns := measureNotices(t, env); len(ns) != 0 {
			t.Errorf("notices for a reverted move: %+v", ns)
		}
	}
}

// measureFailStore fails UsageSums for the family of the first move it is asked about.
type measureFailStore struct {
	*store.PG
	failFamily string
}

func (f *measureFailStore) UsageSums(ctx context.Context, q core.UsageQuery) ([]core.UsageSum, error) {
	if f.failFamily == "" {
		f.failFamily = q.Family
	}
	if q.Family == f.failFamily {
		return nil, errors.New("connection reset")
	}
	return f.PG.UsageSums(ctx, q)
}

func TestMeasureGoesOnAfterAnError(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	swift := measureSeed(t, e, true)
	quill, err := e.st.AddMove(context.Background(), core.Move{Project: "demo", Family: "quill", ChangeID: 1, FromModel: "quill-1",
		ToModel: "quill-2", ToCatalog: "acme/quill-2", Trigger: "catalog", CreatedAt: e.clock.Now()})
	if err != nil {
		t.Fatal(err)
	}
	st := &measureFailStore{PG: e.st}
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := New(Options{Store: st, Registry: registry.New(st, time.Minute, log), Client: outbound.NewClient(false), Clock: e.clock, Log: log})

	e.clock.Add(7 * 24 * time.Hour)
	measureRound(t, s)
	if st.failFamily != "swift" {
		t.Fatalf("the first move measured is of %q, want swift", st.failFamily)
	}
	if got := measureMoveNow(t, e, swift.ID); got.MeasuredAt != nil {
		t.Errorf("the move whose sums failed was measured: %s", got.Measured)
	}
	moves, err := e.st.ListMoves(context.Background(), "demo", "quill")
	if err != nil || len(moves) != 1 || moves[0].ID != quill.ID || moves[0].MeasuredAt == nil {
		t.Fatalf("quill's moves %+v %v, want its move measured: an error on one move does not stop the others", moves, err)
	}
	if !strings.Contains(logs.String(), "move not measured") || !strings.Contains(logs.String(), fmt.Sprintf("move=%d", swift.ID)) {
		t.Errorf("log %q, want a warning naming move %d", logs.String(), swift.ID)
	}
}

func TestMeasureNullDeltas(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	at := e.clock.Now()
	var rows []core.CallRow
	for i := range 4 {
		rows = append(rows, measureRow("swift-2", at.Add(-time.Duration(i+1)*time.Hour), 0, core.Usage{InputTokens: 12}))
		rows = append(rows, measureAfterRow(at.Add(time.Duration(i+1)*time.Hour)))
	}
	if _, err := e.st.InsertCalls(context.Background(), rows); err != nil {
		t.Fatal(err)
	}
	mv, err := e.st.AddMove(context.Background(), core.Move{Project: "demo", Family: "swift", ChangeID: 1, FromModel: "swift-2",
		ToModel: "swift-3", ToCatalog: "acme/swift-3", Trigger: "catalog", CreatedAt: at}) // nothing predicted
	if err != nil {
		t.Fatal(err)
	}
	e.clock.Add(7 * 24 * time.Hour)
	measureRound(t, e.s)
	var m map[string]any
	if err := json.Unmarshal(measureMoveNow(t, e, mv.ID).Measured, &m); err != nil {
		t.Fatal(err)
	}
	if v, ok := m["delta_percent"]; !ok || v != nil {
		t.Errorf("delta_percent %v (present %v), want null: the old model cost nothing a call", v, ok)
	}
	if v, ok := m["predicted_delta_monthly_usd"]; !ok || v != nil {
		t.Errorf("predicted_delta_monthly_usd %v (present %v), want null: the move predicted nothing", v, ok)
	}
	if v, _ := m["delta_monthly_usd"].(float64); v <= 0 || m["unknown"] != "" {
		t.Errorf("measured %v, want a known monthly change above 0", m)
	}
}

func TestMeasureWithNoCallsBefore(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	at := e.clock.Now()
	mv := measureSeed(t, e, false, measureAfterRow(at.Add(time.Hour)))
	e.clock.Add(7 * 24 * time.Hour)
	measureRound(t, e.s)
	var m map[string]any
	if err := json.Unmarshal(measureMoveNow(t, e, mv.ID).Measured, &m); err != nil {
		t.Fatal(err)
	}
	if m["unknown"] != "no calls on swift-2 in the 30 days before the move" || m["delta_monthly_usd"] != nil {
		t.Errorf("measured %v, want unknown for no calls before", m)
	}
}

func TestMeasureTakesABatchOf100(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	for range 101 {
		measureSeed(t, e, false)
	}
	e.clock.Add(7 * 24 * time.Hour)
	measureRound(t, e.s)
	if n := e.count(t, "family_moves", "measured IS NOT NULL"); n != 100 {
		t.Fatalf("one round measured %d moves, want 100", n)
	}
	measureRound(t, e.s)
	if n := e.count(t, "family_moves", "measured IS NOT NULL"); n != 101 {
		t.Fatalf("two rounds measured %d moves, want 101", n)
	}
}

// measureStubStore is a store whose measure is not built yet.
type measureStubStore struct{ core.Store }

func (measureStubStore) DueMeasures(context.Context, time.Time, int) ([]core.Move, error) {
	return nil, store.ErrNotBuilt
}

func TestMeasureNotBuilt(t *testing.T) {
	st := measureStubStore{}
	s := New(Options{Store: st, Registry: registry.New(st, time.Minute, slog.New(slog.DiscardHandler)), Client: outbound.NewClient(false)})
	if err := s.Measure(context.Background()); err != nil {
		t.Errorf("Measure on a store whose measure is not built: %v, want nil", err)
	}
}
