// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"context"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/pricing"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// ledgerRec is a ledger and an observer that keep what they were told, in one log with each settle, and write
// each ledger row to the store at once, as the ledger writer would later.
type ledgerRec struct {
	st *store.PG
	t  *testing.T

	mu      sync.Mutex
	log     []string
	rows    []core.CallRow
	ends    []core.CallEnd
	settled []float64
	// attemptsAtRecord is the row's attempts in the store when Record was called, by call id.
	attemptsAtRecord map[string]int
}

func (r *ledgerRec) Record(row core.CallRow) {
	var attempts int
	if err := r.st.Pool().QueryRow(context.Background(), `SELECT attempts FROM batch_rows WHERE id = $1`, row.CallID).Scan(&attempts); err != nil {
		r.t.Errorf("read the row at Record: %v", err)
	}
	if _, err := r.st.InsertCalls(context.Background(), []core.CallRow{row}); err != nil {
		r.t.Errorf("insert the ledger row: %v", err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.log = append(r.log, "record")
	r.rows = append(r.rows, row)
	r.attemptsAtRecord[row.CallID] = attempts
}

func (r *ledgerRec) Close(context.Context) error { return nil }

func (r *ledgerRec) CallEnded(e core.CallEnd) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.log = append(r.log, "ended")
	r.ends = append(r.ends, e)
}

func (r *ledgerRec) settle(usd float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.log = append(r.log, "settle")
	r.settled = append(r.settled, usd)
}

// ledgerFixture is a running job of 2 rows in one running vendor batch on fake-a@batch, submitted at
// prepNow - 1h, and a round whose ledger and observer are a ledgerRec.
type ledgerFixture struct {
	tk    *Tick
	rec   *ledgerRec
	st    *store.PG
	job   *core.BatchJob
	chunk *core.BatchChunk
	rows  []core.BatchRow
}

func newLedgerFixture(t *testing.T) *ledgerFixture {
	t.Helper()
	ctx := context.Background()
	st := testdb.Store(t)
	admin := core.APIKey{ID: core.NewID(), Project: "p1", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_p1"}
	if _, err := st.CreateProject(ctx, "p1", admin, "hash-p1", false); err != nil {
		t.Fatal(err)
	}
	job := core.BatchJob{ID: core.NewID(), Project: "p1", Operation: "support.reply", State: core.JobDraft, Source: core.JobSourceNative,
		Spec: core.BatchJobSpec{Operation: "support.reply"}, Open: true, CreatedBy: "app-key", CreatedByKind: "key"}
	in := []core.BatchRow{
		{ID: core.NewID(), CustomID: "a", Tenant: "t1", Entity: "e1", Unit: "u1", Bytes: 10, EstInputTokens: 3, Request: []byte("sealed-a")},
		{ID: core.NewID(), CustomID: "b", Tenant: "t2", Bytes: 10, EstInputTokens: 3, Request: []byte("sealed-b")},
	}
	if _, _, err := st.CreateBatchJob(ctx, job, "", in, core.BatchCaps{}); err != nil {
		t.Fatal(err)
	}
	open, started := false, prepNow.Add(-2*time.Hour)
	moved, err := st.MoveBatchJob(ctx, "p1", job.ID, core.JobDraft, core.JobRunning, core.JobMove{Open: &open, StartedAt: &started})
	if err != nil {
		t.Fatal(err)
	}
	c, err := st.CreateChunk(ctx, core.BatchChunk{ID: core.NewID(), JobID: job.ID, Project: "p1", Lane: core.LaneBatch, Model: "small-1",
		Vendor: "fake-a", VendorModel: "small-1", Tier: 0}, []int64{0, 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.MoveChunk(ctx, c.ID, core.ChunkPlanned, core.ChunkSubmitting, core.ChunkMove{}); err != nil {
		t.Fatal(err)
	}
	id, submitted := "vb_1", prepNow.Add(-time.Hour)
	c, err = st.MoveChunk(ctx, c.ID, core.ChunkSubmitting, core.ChunkRunning, core.ChunkMove{VendorBatchID: &id, SubmittedAt: &submitted})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := st.ChunkRows(ctx, c.ID)
	if err != nil || len(rows) != 2 {
		t.Fatalf("chunk rows %v %v", rows, err)
	}
	rec := &ledgerRec{st: st, t: t, attemptsAtRecord: map[string]int{}}
	tk := prepTick(t, func(p *api.Parts) {
		p.Store, p.Ledger, p.Observer, p.Pricer = st, rec, rec, pricing.Pricer{}
	})
	return &ledgerFixture{tk: tk, rec: rec, st: st, job: moved, chunk: c, rows: rows}
}

// okAttempt is attempt 1 of row i, answered: 1,000 input and 500 output tokens, the row moved to succeeded.
func (f *ledgerFixture) okAttempt(i int) attempt {
	row := f.rows[i]
	lane := core.LaneBatch
	return attempt{Job: f.job, Res: prepResolved(), Chunk: f.chunk, Target: prepTarget(), Row: row, Attempt: row.Attempts + 1,
		Status: "ok", HTTP: 200, Usage: core.Usage{InputTokens: 1000, OutputTokens: 500},
		Started: *f.chunk.SubmittedAt, Ended: prepNow,
		Prepared: &prepared{ThinkingAsked: core.ThinkingLow, ThinkingSent: core.ThinkingMedium, Prompt: core.PromptUse{Name: "reply", Version: 3},
			Item: core.BatchItem{Type: core.TypeChat, Request: &core.Request{MaxTokens: 128}}},
		Budget: &core.BudgetMark{Action: core.BudgetOver, Budget: "b1"},
		Move:   core.RowMove{From: core.RowRunning, To: core.RowSucceeded, Result: []byte("sealed answer"), Lane: &lane},
		Settle: f.rec.settle}
}

// rowOf reads one row back by seq.
func (f *ledgerFixture) rowOf(t *testing.T, seq int64) core.BatchRow {
	t.Helper()
	rows, err := f.st.ChunkRows(context.Background(), f.chunk.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Seq == seq {
			return r
		}
	}
	t.Fatalf("no row %d", seq)
	return core.BatchRow{}
}

// One answered attempt's ledger row has every field of the Spec's table, and its cost is the batch entry's price
// of its usage. A money rule.
func TestRecordAttemptRow(t *testing.T) {
	f := newLedgerFixture(t)
	a := f.okAttempt(0)
	if err := recordAttempt(context.Background(), f.tk, a); err != nil {
		t.Fatal(err)
	}
	if len(f.rec.rows) != 1 {
		t.Fatalf("%d ledger rows", len(f.rec.rows))
	}
	got := f.rec.rows[0]
	row := f.rows[0]
	wantCost, _ := pricing.Pricer{}.Cost(prepResolved().Model, prepTarget().Route, a.Usage)
	if wantCost != 0.001 {
		t.Fatalf("the test's own price is off: %v", wantCost)
	}
	want := core.CallRow{
		ID: row.ID, CallID: row.ID, Attempt: 1, Project: "p1", StartedAt: *f.chunk.SubmittedAt,
		Operation: "support.reply", Group: "support", Variant: "default", Type: core.TypeChat, Model: "small-1", ModelVersion: 7,
		ConfigHash: "hash-1", Experiment: "exp-1", Family: "small", CatalogModel: "acme/small-1",
		Vendor: "fake-a", VendorModel: "small-1", Tier: 0, FellBack: false, Status: "ok", HTTPStatus: 200,
		Usage: a.Usage, CostUSD: wantCost, CostSource: core.CostPriceTable, LatencyMS: time.Hour.Milliseconds(), CacheStatus: core.CacheOff,
		ThinkingAsked: core.ThinkingLow, ThinkingSent: core.ThinkingMedium, PromptName: "reply", PromptVersion: 3,
		Tenant: "t1", Entity: "e1", UnitKey: "u1", Trusted: true, Source: core.SourceGateway,
		ExternalID: "batch:" + f.chunk.ID + ":0", BudgetAction: core.BudgetOver, BudgetName: "b1",
		Lane: core.LaneBatch, JobID: f.job.ID, TraceID: strings.ReplaceAll(row.ID, "-", ""), Caller: "app-key",
		Payer: core.PayerOperator, TenantKeyID: "",
	}
	if !callRowsEqual(got, want) {
		t.Fatalf("ledger row\n got %+v\nwant %+v", got, want)
	}

	// The row moved with its attempt appended; the job's totals took the cost on the batch lane.
	r := f.rowOf(t, 0)
	if r.State != core.RowSucceeded || r.Lane != core.LaneBatch || r.Attempts != 1 || len(r.AttemptLog) != 1 || r.CostUSD != wantCost {
		t.Fatalf("row %+v", r)
	}
	if at := r.AttemptLog[0]; !reflect.DeepEqual(at, core.BatchAttemptOf(got)) {
		t.Fatalf("attempt %+v, want %+v", at, core.BatchAttemptOf(got))
	}
	j, err := f.st.GetBatchJob(context.Background(), "p1", f.job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if j.CostUSD != wantCost || j.ByLane[core.LaneBatch].Rows != 1 || j.ByLane[core.LaneBatch].Attempts != 1 || j.Counts.Succeeded != 1 {
		t.Fatalf("job %+v", j)
	}
	if len(f.rec.ends) != 1 || len(f.rec.ends[0].Rows) != 1 || f.rec.ends[0].CallID != row.ID || !callRowsEqual(f.rec.ends[0].Rows[0], got) {
		t.Fatalf("observer heard %+v", f.rec.ends)
	}
	// The max tokens the vendor batch line sent, for the attempt's span.
	if mt := f.rec.ends[0].MaxTokens; len(mt) != 1 || mt[got.ID] != 128 {
		t.Fatalf("observer heard max tokens %v, want 128 for row %s", mt, got.ID)
	}
	if !slices.Equal(f.rec.settled, []float64{wantCost}) {
		t.Fatalf("settled %v", f.rec.settled)
	}

	// An attempt with no usage costs 0 with source none.
	b := f.okAttempt(1)
	b.Usage, b.Status, b.Kind, b.Message, b.HTTP = core.Usage{}, "error", core.ErrRateLimit, "slow down", 429
	b.Move = core.RowMove{From: core.RowRunning, To: core.RowRunning}
	if err := recordAttempt(context.Background(), f.tk, b); err != nil {
		t.Fatal(err)
	}
	if got := f.rec.rows[1]; got.CostUSD != 0 || got.CostSource != core.CostNone || got.Status != "error" || got.ErrorKind != core.ErrRateLimit ||
		got.ErrorMessage != "slow down" || got.HTTPStatus != 429 || got.Tenant != "t2" {
		t.Fatalf("unbilled ledger row %+v", got)
	}
}

// An included price costs 0 as subscription whatever the usage, so an attempt that reports none is still priced:
// the batch entry's price when it sets one, else the model's. The entry's own rates replace an included model price
// whole. A money rule.
func TestCallRowIncludedPriceNoUsage(t *testing.T) {
	f := newLedgerFixture(t)
	included := &core.Price{Included: true}
	for _, c := range []struct {
		name       string
		model      core.Price
		entry      *core.Price
		wantSource core.CostSource
	}{
		{"the entry's price included", core.Price{Input: 1, Output: 2}, included, core.CostSubscription},
		{"the model's price included", *included, nil, core.CostSubscription},
		{"the entry's rates over an included model price", *included, &core.Price{Input: 0.5}, core.CostNone},
	} {
		a := f.okAttempt(0)
		a.Usage = core.Usage{}
		a.Res.Model.Price, a.Target.Route.Price = c.model, c.entry
		if row := callRow(f.tk, a); row.CostUSD != 0 || row.CostSource != c.wantSource {
			t.Errorf("%s: cost %v source %q, want 0 %q", c.name, row.CostUSD, row.CostSource, c.wantSource)
		}
	}
}

// callRowsEqual compares two ledger rows, their start times as instants.
func callRowsEqual(a, b core.CallRow) bool {
	if !a.StartedAt.Equal(b.StartedAt) {
		return false
	}
	a.StartedAt, b.StartedAt = time.Time{}, time.Time{}
	return reflect.DeepEqual(a, b)
}

// Attempt 2 of a row gets a new id, keeps the row id as its call id, and is marked fell_back.
func TestRecordAttemptSecondAttempt(t *testing.T) {
	f := newLedgerFixture(t)
	if _, err := f.st.Pool().Exec(context.Background(), `UPDATE batch_rows SET attempts = 1 WHERE job_id = $1 AND seq = 0`, f.job.ID); err != nil {
		t.Fatal(err)
	}
	f.rows[0].Attempts = 1
	if err := recordAttempt(context.Background(), f.tk, f.okAttempt(0)); err != nil {
		t.Fatal(err)
	}
	got := f.rec.rows[0]
	if got.ID == f.rows[0].ID || !core.ValidID(got.ID) || got.CallID != f.rows[0].ID || got.Attempt != 2 || !got.FellBack {
		t.Fatalf("attempt 2: %+v", got)
	}
	if r := f.rowOf(t, 0); r.Attempts != 2 || len(r.AttemptLog) != 1 || r.AttemptLog[0].Attempt != 2 || !r.AttemptLog[0].FellBack {
		t.Fatalf("row %+v", r)
	}
}

// The same attempt recorded twice: the ledger is told twice under one external_id and the store keeps one; the
// row's attempt log holds it once; the observer and the settle ran once. So for an answer, and for a failed
// attempt whose row stays running.
func TestRecordAttemptAppendsOnce(t *testing.T) {
	f := newLedgerFixture(t)
	failed := f.okAttempt(1)
	failed.Status, failed.Kind, failed.Usage = "error", core.ErrServer, core.Usage{}
	failed.Move = core.RowMove{From: core.RowRunning, To: core.RowRunning}
	for _, a := range []attempt{f.okAttempt(0), failed} {
		for range 2 {
			if err := recordAttempt(context.Background(), f.tk, a); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(f.rec.rows) != 4 || f.rec.rows[0].ExternalID != f.rec.rows[1].ExternalID || f.rec.rows[2].ExternalID != f.rec.rows[3].ExternalID {
		t.Fatalf("ledger rows %+v", f.rec.rows)
	}
	var stored int
	if err := f.st.Pool().QueryRow(context.Background(), `SELECT count(*) FROM calls WHERE job_id = $1`, f.job.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != 2 {
		t.Fatalf("the store keeps %d ledger rows, want 2", stored)
	}
	for seq := range int64(2) {
		if r := f.rowOf(t, seq); r.Attempts != 1 || len(r.AttemptLog) != 1 {
			t.Fatalf("row %d: %d attempts, log %+v", seq, r.Attempts, r.AttemptLog)
		}
	}
	if len(f.rec.ends) != 2 || len(f.rec.settled) != 2 {
		t.Fatalf("the observer heard %d calls and %d settles ran, want 2 and 2", len(f.rec.ends), len(f.rec.settled))
	}
}

// The row's move is in the store before Record is called, and Settle runs after CallEnded.
func TestRecordAttemptOrder(t *testing.T) {
	f := newLedgerFixture(t)
	if err := recordAttempt(context.Background(), f.tk, f.okAttempt(0)); err != nil {
		t.Fatal(err)
	}
	if n := f.rec.attemptsAtRecord[f.rows[0].ID]; n != 1 {
		t.Fatalf("the row held %d attempts when Record was called, want 1", n)
	}
	if !slices.Equal(f.rec.log, []string{"record", "ended", "settle"}) {
		t.Fatalf("order %v", f.rec.log)
	}
}

// An attempt recorded under a resolve of another model than its chunk's is priced at the chunk's model, which the
// vendor ran, when the batch entry has no price of its own. A money rule.
func TestRecordAttemptPricesChunkModel(t *testing.T) {
	f := newLedgerFixture(t)
	snap := &core.Snapshot{Project: "p1", Models: map[string]core.ModelSpec{"small-1": prepResolved().Model}}
	f.tk.Parts.Registry = registry.New(snapStore{snap: snap}, time.Hour, slog.New(slog.DiscardHandler))
	a := f.okAttempt(0)
	a.Target.Route.Price = nil
	other := prepResolved()
	other.ModelName, other.Model.Price = "small-2", core.Price{Input: 10, Output: 20}
	a.Res = other
	if err := recordAttempt(context.Background(), f.tk, a); err != nil {
		t.Fatal(err)
	}
	want, _ := pricing.Pricer{}.Cost(prepResolved().Model, a.Target.Route, a.Usage)
	if len(f.rec.rows) != 1 || f.rec.rows[0].CostUSD != want || want != 0.002 {
		t.Fatalf("ledger rows %+v, want cost %v", f.rec.rows, want)
	}
}
