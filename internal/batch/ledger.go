// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/redact"
)

// The one ledger function of the scheduler. Every ledger row it records for a batch row (an answer, a refused
// admission, a failed vendor batch, a late answer) is built here, and the attempt is appended to the row's
// attempt list in the same store write as the row's move.

// attempt is one attempt of a batch row to record.
type attempt struct {
	Job      *core.BatchJob
	Res      *core.Resolved
	Chunk    *core.BatchChunk
	Target   core.Target
	Row      core.BatchRow
	Attempt  int
	Status   string // "ok" | "error" | "refused"
	Kind     core.ErrorKind
	Message  string
	HTTP     int
	Usage    core.Usage
	Started  time.Time
	Ended    time.Time
	Prepared *prepared        // nil when the row was never prepared
	Budget   *core.BudgetMark // from the admission, else exemptMark's
	Move     core.RowMove     // the row's move; recordAttempt sets its Attempt, SyncEquivUSD and UnpricedLane
	Settle   func(float64)    // nil for none
}

// recordAttempt builds the attempt's ledger row (the Spec's table), prices it, applies the row's move with
// the attempt appended in one store write, records the ledger row, calls Observer.CallEnded with that
// one row, and settles the admission with the cost. When the move moved no row (a repeat), the ledger
// row is still recorded (its external_id makes it a no-op), and the observer and settle are skipped.
func recordAttempt(ctx context.Context, tk *Tick, a attempt) error {
	_, err := recordAttempts(ctx, tk, []attempt{a})
	return err
}

// recordAttempts records attempts of one job's rows as recordAttempt records one, with every row's move in
// one store write: an ingest page is one write. It answers the seqs whose move applied; a seq named twice
// counts for its first attempt only. Each of as keeps its move as applied, with the attempt appended (Move.Attempt).
// A failed write still records every ledger row (a billed answer is never dropped, and a repeat is a no-op) and
// skips the observer and settle, which run when the write is retried (the book keeps a row's admission until its
// move applied). A billed answer whose row left the vendor batch between the read and the write is a late answer
// (recordLost).
func recordAttempts(ctx context.Context, tk *Tick, as []attempt) (map[int64]bool, error) {
	if len(as) == 0 {
		return map[int64]bool{}, nil
	}
	rows := make([]core.CallRow, len(as))
	moves := make([]core.RowMove, len(as))
	for i, a := range as {
		rows[i] = callRow(tk, a)
		at := core.BatchAttemptOf(rows[i])
		m := a.Move
		m.Seq, m.Attempt = a.Row.Seq, &at
		// A superseded attempt (a late answer, task 11) adds its cost to superseded_usd and no sync equivalent.
		m.SyncEquivUSD, m.UnpricedLane = attemptSyncUSD(tk, a, rows[i])
		moves[i], as[i].Move = m, m
	}
	seqs, err := tk.store().AppendAttempts(ctx, as[0].Job.ID, moves)
	moved := make(map[int64]bool, len(seqs))
	for _, seq := range seqs {
		moved[seq] = true
	}
	done := make(map[int64]bool, len(as))
	var lost []int
	for i, a := range as {
		if err == nil && !moved[a.Row.Seq] && a.Status == "ok" && hasUsage(a.Usage) && a.Move.To == core.RowSucceeded {
			lost = append(lost, i)
			continue
		}
		tk.Parts.Ledger.Record(rows[i]) // returns at once: the writer queues it
		if err != nil || !moved[a.Row.Seq] || done[a.Row.Seq] {
			continue
		}
		done[a.Row.Seq] = true
		callEnded(tk, a, rows[i])
		if a.Settle != nil {
			a.Settle(rows[i].CostUSD)
		}
	}
	if len(lost) > 0 {
		err = recordLost(ctx, tk, as, rows, lost)
	}
	return moved, err
}

// recordLost records the billed answers as[i] for i in lost, whose move did not apply: their row left the vendor
// batch between the read and the write (another process escalated or failed it first, its own attempt recorded
// under the same external_id, which would drop this ledger row). Each is a late answer, recorded through the
// no-move form (recordLate) with one superseded event, so a billed answer is never dropped. One whose row
// already holds it (a repeated read) keeps its own ledger row, which is a no-op.
func recordLost(ctx context.Context, tk *Tick, as []attempt, rows []core.CallRow, lost []int) error {
	late := make([]attempt, len(lost))
	for j, i := range lost {
		late[j] = as[i]
	}
	appended, usd, err := recordLate(ctx, tk, late)
	for _, i := range lost {
		if err == nil && !appended[as[i].Row.Seq] {
			tk.Parts.Ledger.Record(rows[i])
		}
	}
	if n := len(appended); n > 0 {
		c := late[0].Chunk
		tk.event(ctx, late[0].Job.ID, eventSuperseded, n, map[string]any{"chunk": c.ID, "target": chunkKey(*c).String(), "rows": n,
			"usd": round9(usd)}, c.ID)
	}
	return err
}

// callEnded tells the observer of one recorded attempt, with the max tokens its vendor batch line sent.
func callEnded(tk *Tick, a attempt, row core.CallRow) {
	var maxTokens map[string]int
	if p := a.Prepared; p != nil && p.Item.Request != nil && p.Item.Request.MaxTokens > 0 {
		maxTokens = map[string]int{row.ID: p.Item.Request.MaxTokens}
	}
	tk.Parts.Observer.CallEnded(core.CallEnd{CallID: a.Row.ID, Project: a.Job.Project,
		Trace: core.TraceContext{TraceID: row.TraceID, Sampled: true}, Resolved: a.Res,
		StartedAt: a.Started, EndedAt: a.Ended, Rows: []core.CallRow{row}, MaxTokens: maxTokens})
}

// recordLate is the no-move form of recordAttempts, for late answers: billed answers a vendor batch gave after
// their row left it. Each attempt's ledger row is built as callRow builds any, with a new id and external_id
// batch:<chunk id>:<seq>:late, so a repeated read records it once; its attempt is appended to its row with no
// state move and no placement counted, and its cost added to the job's superseded_usd, in one store write
// (LateAddAttempts). The ledger row is recorded when the write appended its attempt, and when the write failed
// (a billed answer is never dropped, and a repeat is a no-op); a row that already held the answer had its ledger
// row recorded when it was appended. The observer is told of each attempt the write appended; no admission is
// settled, as the row's was when it left the vendor batch. It answers the seqs appended and their cost.
func recordLate(ctx context.Context, tk *Tick, as []attempt) (map[int64]bool, float64, error) {
	if len(as) == 0 {
		return map[int64]bool{}, 0, nil
	}
	rows := make([]core.CallRow, len(as))
	late := make([]core.LateAttempt, len(as))
	for i, a := range as {
		rows[i] = callRow(tk, a)
		rows[i].ID, rows[i].ExternalID = core.NewID(), rows[i].ExternalID+":late"
		late[i] = core.LateAttempt{Seq: a.Row.Seq, Attempt: core.BatchAttemptOf(rows[i])}
	}
	seqs, usd, err := tk.store().LateAddAttempts(ctx, as[0].Job.ID, late)
	appended := make(map[int64]bool, len(seqs))
	for _, seq := range seqs {
		appended[seq] = true
	}
	told := make(map[int64]bool, len(seqs))
	for i, a := range as {
		if err == nil && !appended[a.Row.Seq] {
			continue
		}
		tk.Parts.Ledger.Record(rows[i])
		if appended[a.Row.Seq] && !told[a.Row.Seq] { // a seq named twice: its first attempt
			told[a.Row.Seq] = true
			callEnded(tk, a, rows[i])
		}
	}
	return appended, usd, err
}

// callRow is the ledger row of one attempt, priced. It never holds row text: a.Message is bobr's own words or
// the vendor's, and is left out of a sensitive row.
func callRow(tk *Tick, a attempt) core.CallRow {
	id := a.Row.ID
	if a.Attempt > 1 {
		id = core.NewID() // the first attempt's row holds the call id
	}
	c := a.Chunk
	row := core.CallRow{
		ID: id, CallID: a.Row.ID, Attempt: a.Attempt, Project: a.Job.Project, StartedAt: a.Started,
		Operation: a.Job.Operation, Type: core.TypeChat, Model: c.Model,
		Vendor: c.Vendor, VendorModel: c.VendorModel, Tier: c.Tier, FellBack: a.Attempt > 1,
		Status: a.Status, ErrorKind: a.Kind, HTTPStatus: a.HTTP, Usage: a.Usage, CostSource: core.CostNone,
		LatencyMS: max(a.Ended.Sub(a.Started).Milliseconds(), 0), CacheStatus: core.CacheOff,
		Tenant: a.Row.Tenant, Entity: a.Row.Entity, UnitKey: a.Row.Unit, Trusted: true, Source: core.SourceGateway,
		ExternalID: "batch:" + c.ID + ":" + strconv.FormatInt(a.Row.Seq, 10), Sensitive: a.Row.Sensitive,
		Lane: core.LaneBatch, JobID: a.Job.ID, TraceID: strings.ReplaceAll(a.Row.ID, "-", ""), Caller: a.Job.CreatedBy,
		Payer: core.PayerOperator, // a vendor batch goes out with the vendor's own key, never a tenant's
	}
	var model core.ModelSpec
	if res := a.Res; res != nil {
		row.Operation, row.Group, row.Variant, row.Type = res.Operation, res.Group, res.Variant, res.Type
		row.Model, row.ModelVersion, row.ConfigHash, row.Experiment = res.ModelName, res.ModelVersion, res.ConfigHash, res.Experiment
		row.Family, row.CatalogModel, row.Sensitive = res.Model.Family, res.Model.Catalog, row.Sensitive || res.Sensitive
		model = res.Model
		if res.ModelName != c.Model { // the vendor ran the chunk's model: its price is the one billed
			if spec, ok := chunkModel(tk, a.Job.Project, c.Model); ok {
				model = spec
			}
		}
	}
	if p := a.Prepared; p != nil {
		row.ThinkingAsked, row.ThinkingSent = p.ThinkingAsked, p.ThinkingSent
		row.PromptName, row.PromptVersion = p.Prompt.Name, p.Prompt.Version
	}
	if m := a.Budget; m != nil {
		row.BudgetAction, row.BudgetName = m.Action, m.Budget
	}
	if !row.Sensitive {
		row.ErrorMessage = cut(redact.Text(a.Message, a.Target.APIKey), maxMessage)
	}
	// An included price is priced whatever the usage: it costs 0 as subscription, never unpriced.
	if hasUsage(a.Usage) || a.Target.Route.PriceOf(model.Price).Included {
		// The chunk's batch entry: its price is the batch price.
		usd, src := tk.Parts.Pricer.Cost(model, a.Target.Route, a.Usage)
		row.CostUSD, row.CostSource = round9(usd), src
	}
	return row
}

// chunkModel is the snapshot's spec of a chunk's model; false when there is none to read.
func chunkModel(tk *Tick, project, model string) (core.ModelSpec, bool) {
	reg := tk.registry()
	if reg == nil {
		return core.ModelSpec{}, false
	}
	snap, err := reg.Snapshot(project)
	if err != nil {
		return core.ModelSpec{}, false
	}
	spec, ok := snap.Models[model]
	return spec, ok
}

// hasUsage reports whether the vendor billed anything for an attempt, as the call pipeline counts it.
func hasUsage(u core.Usage) bool {
	return u.InputTokens != 0 || u.CacheReadTokens != 0 || u.CacheWriteTokens != 0 || u.CacheWriteLongTokens != 0 ||
		u.ReasoningTokens != 0 || u.OutputTokens != 0 || u.Units != 0 || u.VendorCostUSD != nil
}

// round9 is usd rounded to 9 decimal places, as the call pipeline rounds a cost.
func round9(usd float64) float64 { return math.Round(usd*1e9) / 1e9 }
