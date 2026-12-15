// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/redact"
)

// The admitter, asked once per row before its vendor batch is sent, and the book that keeps what each admitted
// row needs at ingest: its Settle, its budget mark and what preparing it gave its ledger row.

// admitRow asks the admitter for one prepared row (the Spec's AdmitInput, the target's APIKey cleared). The
// admitter borrows the request for the time of Admit: it gets a copy that is emptied when Admit returns, so a
// Settle that keeps its input (the book holds it for the vendor's window) never keeps the row's text.
func admitRow(ctx context.Context, tk *Tick, job *core.BatchJob, res *core.Resolved, t core.Target, vb core.VendorBatch, p prepared) core.Admission {
	t.APIKey = "" // the admitter never sees a key
	window := vb.WindowHours
	if window == 0 {
		window = 24
	}
	in := core.AdmitInput{CallID: p.Row.ID, Project: job.Project, Tenant: p.Row.Tenant, Caller: job.CreatedBy, Entity: p.Row.Entity, UnitKey: p.Row.Unit,
		Resolved: res, Target: t, InputTokens: p.Row.EstInputTokens,
		HoldFor: time.Duration(window)*time.Hour + time.Hour} // the vendor's window, and an hour to read the results
	var lent core.Request
	if p.Item.Request != nil {
		lent = *p.Item.Request
		in.Request, in.MaxTokens = &lent, lent.MaxTokens
	}
	adm := tk.Parts.Admitter.Admit(ctx, in)
	lent = core.Request{} // what a kept input points at holds no text
	return adm
}

// admitted is what the book keeps of one admitted row until its chunk is ingested. It never holds row text.
type admitted struct {
	Settle   func(float64)    // nil for none
	Budget   *core.BudgetMark // the admission's mark, else exemptMark's
	Res      *core.Resolved   // the resolve the row was prepared and admitted under; its ledger row is recorded under it
	Prepared prepared         // its Row and Item cleared
}

// settles keeps each admitted row's Settle until its chunk is ingested, by chunk id and seq. It lives in
// the process that submitted: a process that loses a chunk to another never settles it (the admitter's
// own expiry bounds that).
type settles struct {
	mu sync.Mutex
	by map[string]map[int64]admitted
}

// book serves every Env in the process: chunk ids are UUIDs, so two servers in one test never share a key.
var book settles

// put keeps a's Settle, budget mark and prepared fields; never its text.
func (s *settles) put(chunkID string, seq int64, a admitted) {
	a.Prepared.Row, a.Prepared.Item = core.BatchRow{}, core.BatchItem{}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.by == nil {
		s.by = map[string]map[int64]admitted{}
	}
	if s.by[chunkID] == nil {
		s.by[chunkID] = map[int64]admitted{}
	}
	s.by[chunkID][seq] = a
}

// peek answers the row's entry and keeps it, so a write that fails leaves it for the retry; false, with a
// no-op Settle, when there is none.
func (s *settles) peek(chunkID string, seq int64) (admitted, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.by[chunkID][seq]
	if a.Settle == nil {
		a.Settle = func(float64) {}
	}
	return a, ok
}

// take answers the row's entry once and forgets it; false, with a no-op Settle, when there is none.
func (s *settles) take(chunkID string, seq int64) (admitted, bool) {
	a, ok := s.peek(chunkID, seq)
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.by[chunkID], seq)
	return a, ok
}

// rest answers every Settle left for a chunk and forgets them.
func (s *settles) rest(chunkID string) []func(float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []func(float64)
	for _, a := range s.by[chunkID] {
		if a.Settle != nil {
			out = append(out, a.Settle)
		}
	}
	delete(s.by, chunkID)
	return out
}

// settleRest settles every admission left for a chunk with 0: its rows were never billed.
func settleRest(chunkID string) {
	for _, settle := range book.rest(chunkID) {
		settle(0)
	}
}

// admit prepares and admits each of the chunk's running rows for its vendor batch, the Spec's AdmitInput once per
// row. A row whose group does not resolve on the chunk's model, whose resolve LaneAllowed keeps off batch (kind
// privacy), whose text does not prepare, or that the admitter refuses gets its ledger row and goes to the Outcome
// step. It answers the admitted rows, in seq order, also when
// recording the others failed (with that error); the book keeps each one's admission until the chunk is ingested.
func (rc *recorder) admit(ctx context.Context, vb core.VendorBatch, rows []core.BatchRow) ([]prepared, error) {
	var sends []prepared
	var refused []attempt
	for _, r := range rows {
		if r.State != core.RowRunning || r.ChunkID != rc.c.ID {
			continue
		}
		a := attempt{Job: rc.job, Chunk: rc.c, Target: rc.tg, Row: rc.rows[r.Seq], Attempt: r.Attempts + 1, Status: "error",
			Started: rc.tk.Now, Ended: rc.tk.Now, Move: failMove(rc.job)} // the row without its text
		res, err := rc.g.of(ctx, r)
		if err != nil {
			a.Res, a.Kind, a.Message = chunkResolved(rc.job, rc.snap, rc.c), core.ErrBadRequest, cut(redact.Text(errText(err)), maxMessage)
			refused = append(refused, a)
			continue
		}
		a.Res = res
		// The chunk may predate the row's requirement (an older process planned it, or an override came after):
		// a row the batch lane cannot serve never reaches the vendor batch. Nothing was sent, so its row is refused.
		if err := LaneAllowed(res, core.LaneBatch); err != nil {
			a.Status, a.Kind, a.Message = "refused", core.ErrPrivacy, cut(errText(err), maxMessage)
			refused = append(refused, a)
			continue
		}
		p, fail, fillErr := prepareRow(ctx, rc.tk, rc.job, res, rc.tg, r)
		if fail != nil {
			a.Kind, a.Message = fail.Kind, fail.Message
			if fillErr {
				a.Status = "refused"
			}
			refused = append(refused, a)
			continue
		}
		adm := admitRow(ctx, rc.tk, rc.job, res, rc.tg, vb, p)
		if adm.Refused != nil {
			a.Kind, a.Message = cmp.Or(adm.Refused.Kind, core.ErrBudget), adm.Refused.Message
			a.Prepared, a.Budget, a.Settle = &p, adm.Budget, adm.Settle
			refused = append(refused, a)
			continue
		}
		mark := adm.Budget
		if mark == nil {
			mark = exemptMark(rc.snap, rc.job.Project, res, rc.tg, r.Tenant, rc.job.CreatedBy, rc.started)
		}
		book.put(rc.c.ID, r.Seq, admitted{Settle: adm.Settle, Budget: mark, Res: res, Prepared: p})
		sends = append(sends, p)
	}
	return sends, rc.record(ctx, refused, nil)
}

// exemptMark is the mark of an admitted row no budget acted on, as the router wrapper marks a call (a batch
// row goes through the admitter only, never the router): exempt, naming the first enforced budget by name
// that exempts the row's model at its start and matches the row on the chunk's vendor, with its bucket. A
// budget the resolver switched the row for counts it, so it never exempts it. nil when no budget exempts it.
func exemptMark(snap *core.Snapshot, project string, res *core.Resolved, t core.Target, tenant, caller string, at time.Time) *core.BudgetMark {
	if snap == nil || res == nil {
		return nil
	}
	scope := core.CallScope{Project: project, Group: res.Group, Operation: res.Operation, Variant: res.Variant, Model: res.ModelName, Tenant: tenant, Caller: caller}
	payer, _ := core.PayerOf(t.Route)
	for _, name := range slices.Sorted(maps.Keys(snap.Budgets)) {
		spec := snap.Budgets[name]
		if spec.Mode == core.BudgetObserve || (res.BudgetSwitch != nil && slices.Contains(res.BudgetSwitch.Budgets, name)) ||
			!spec.ExemptAt(res.ModelName, at) || !spec.MatchesCall(scope, t.Vendor, payer) {
			continue
		}
		if bucket, ok := spec.BucketOf(scope, t.Vendor); ok {
			return &core.BudgetMark{Action: core.BudgetExempt, Budget: name, Bucket: bucket}
		}
	}
	return nil
}
