// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// The 7-day measure. Seven days after a move, the new model's real cost and tokens per call from the family's
// production rows of those 7 days, against the old model's 30 days before the move, on the estimator's filters.
// It is stored on the move and sent as family.measured, predicted against measured: a release that reasons longer
// shows here. It reads token sums and costs only, never call text, makes no call, and never moves or reverts anything.

const (
	measureAfter  = 7 * 24 * time.Hour              // a move is due this long after it was made; the new model's window
	measureBefore = estimateWindow * 24 * time.Hour // the old model's window, before the move
	measureBatch  = 100                             // the most moves one round measures
)

// measureTokens is tokens per call, per class.
type measureTokens struct {
	Input          float64 `json:"input"`
	CacheRead      float64 `json:"cache_read"`
	CacheWrite     float64 `json:"cache_write"`
	CacheWriteLong float64 `json:"cache_write_long"`
	Reasoning      float64 `json:"reasoning"`
	Output         float64 `json:"output"`
}

// measureSide is one model's production calls in its window, per call. A side with no calls has zeros.
type measureSide struct {
	Model          string        `json:"model"`
	From           time.Time     `json:"from"`
	Until          time.Time     `json:"until"` // the window is [from, until)
	Calls          int64         `json:"calls"`
	CostUSD        float64       `json:"cost_usd"`
	CostPerCallUSD float64       `json:"cost_per_call_usd"`
	TokensPerCall  measureTokens `json:"tokens_per_call"`
	UnitsPerCall   float64       `json:"units_per_call"`
}

// measureResult is a move's measured JSON. The deltas are named as in core.Estimate, so the predicted and the
// measured change read alike; each is null when unknown, and Unknown then says why.
type measureResult struct {
	DeltaMonthlyUSD          *float64    `json:"delta_monthly_usd"`
	DeltaPercent             *float64    `json:"delta_percent"`
	PredictedDeltaMonthlyUSD *float64    `json:"predicted_delta_monthly_usd"`
	Unknown                  string      `json:"unknown"`
	Before                   measureSide `json:"before"`
	After                    measureSide `json:"after"`
}

// measuredData is the data of a family.measured notice.
type measuredData struct {
	MoveID    int64         `json:"move_id"`
	Family    string        `json:"family"`
	FromModel string        `json:"from_model"`
	ToModel   string        `json:"to_model"`
	Measured  measureResult `json:"measured"`
}

// Measure measures every due move and sends family.measured for each. No after-move hook: a move is due 7 days
// after created_at. Moves go one at a time: an error on one is logged at warning, it stays unmeasured for the next
// round, and the others go on. The job runs in one process at a time, so no move is measured twice.
func (s *Service) Measure(ctx context.Context) error {
	now := s.clock.Now()
	moves, err := s.store.DueMeasures(ctx, now.Add(-measureAfter), measureBatch)
	if errors.Is(err, store.ErrNotBuilt) {
		s.log.Debug("moves not measured: the measure is not built yet")
		return nil
	}
	if err != nil {
		return err
	}
	for _, m := range moves {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.measureMove(ctx, m, now); err != nil {
			s.log.Warn("move not measured", "project", m.Project, "family", m.Family, "move", m.ID, "err", err)
		}
	}
	return nil
}

// measureMove measures one move, writes the measure on the move as it stands now, then sends family.measured.
// A move reverted or measured since DueMeasures read it is skipped.
func (s *Service) measureMove(ctx context.Context, m core.Move, now time.Time) error {
	beforeFrom, afterUntil := m.CreatedAt.Add(-measureBefore), m.CreatedAt.Add(measureAfter)
	before, err := s.measureSum(ctx, m, m.FromModel, beforeFrom, m.CreatedAt)
	if err != nil {
		return err
	}
	after, err := s.measureSum(ctx, m, m.ToModel, m.CreatedAt, afterUntil)
	if err != nil {
		return err
	}
	res := measureResult{PredictedDeltaMonthlyUSD: m.Predicted.DeltaMonthlyUSD,
		Before: measureSideOf(before, beforeFrom, m.CreatedAt), After: measureSideOf(after, m.CreatedAt, afterUntil)}
	switch {
	case before.Calls == 0:
		res.Unknown = fmt.Sprintf("no calls on %s in the 30 days before the move", m.FromModel)
	case after.Calls == 0:
		res.Unknown = fmt.Sprintf("no calls on %s in the 7 days after the move", m.ToModel)
	default:
		// The volume is the estimator's: the old model's calls scaled to 30 days from the days since its first row.
		days := min(max(int(math.Ceil(m.CreatedAt.Sub(before.First).Hours()/24)), 1), estimateWindow)
		monthly := float64(before.Calls) * estimateWindow / float64(days)
		oldPer, newPer := before.CostUSD/float64(before.Calls), after.CostUSD/float64(after.Calls)
		delta := round9((newPer - oldPer) * monthly)
		res.DeltaMonthlyUSD = &delta
		if oldPer > 0 {
			percent := round9((newPer/oldPer - 1) * 100)
			res.DeltaPercent = &percent
		}
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return err
	}

	// UpdateMove writes status, measured, measured_at and evals, and the eval job writes evals on the same rows: read
	// the move again, set only the measure on what was read, and write at once.
	moves, err := s.store.ListMoves(ctx, m.Project, m.Family)
	if err != nil {
		return err
	}
	cur, found := core.Move{}, false
	for _, mm := range moves {
		if mm.ID == m.ID {
			cur, found = mm, true
			break
		}
	}
	switch {
	case !found:
		return core.Errorf(core.ErrNotFound, "move %d is not among the family's moves", m.ID)
	case cur.Status != "moved" || cur.Measured != nil || cur.MeasuredAt != nil:
		s.log.Debug("move not measured: reverted or measured since it was read", "project", m.Project, "family", m.Family, "move", m.ID)
		return nil
	}
	cur.Measured, cur.MeasuredAt = raw, &now
	if err := s.store.UpdateMove(ctx, cur); err != nil {
		return err
	}

	// The move is measured: the notice goes out even when the caller has gone. Writing first and notifying second
	// means a crash between them loses one notice and never sends two.
	data, err := json.Marshal(measuredData{MoveID: m.ID, Family: m.Family, FromModel: m.FromModel, ToModel: m.ToModel, Measured: res})
	if err == nil {
		_, err = s.Notify(context.WithoutCancel(ctx), core.Notice{Project: m.Project, Type: "family.measured",
			Subject: "family:" + m.Family, Data: data})
	}
	if err != nil {
		s.log.Warn("family.measured notice not sent", "project", m.Project, "family", m.Family, "move", m.ID, "err", err)
	}
	return nil
}

// measureSum adds up the family's operator-paid production rows on model in [since, until). It reads them with the
// estimator's query, so both sides of a measure count the rows the estimate counted.
func (s *Service) measureSum(ctx context.Context, m core.Move, model string, since, until time.Time) (core.UsageSum, error) {
	sums, err := s.store.UsageSums(ctx, core.UsageQuery{Project: m.Project, Model: model, Family: m.Family, Since: since, Until: until})
	if err != nil {
		return core.UsageSum{}, err
	}
	total := core.UsageSum{Model: model, Payer: core.PayerOperator}
	for _, u := range sums {
		if u.Payer != core.PayerOperator {
			continue
		}
		total.Calls += u.Calls
		total.InputTokens += u.InputTokens
		total.CacheReadTokens += u.CacheReadTokens
		total.CacheWriteTokens += u.CacheWriteTokens
		total.CacheWriteLongTokens += u.CacheWriteLongTokens
		total.ReasoningTokens += u.ReasoningTokens
		total.OutputTokens += u.OutputTokens
		total.Units += u.Units
		total.CostUSD += u.CostUSD
		if total.First.IsZero() || u.First.Before(total.First) {
			total.First = u.First
		}
	}
	return total, nil
}

// measureSideOf is one side of the measured JSON: the sum over [from, until) and its amounts per call, rounded to
// 9 decimals as the ledger keeps costs.
func measureSideOf(u core.UsageSum, from, until time.Time) measureSide {
	side := measureSide{Model: u.Model, From: from.UTC(), Until: until.UTC(), Calls: u.Calls, CostUSD: round9(u.CostUSD)}
	if u.Calls == 0 {
		return side
	}
	per := func(x float64) float64 { return round9(x / float64(u.Calls)) }
	side.CostPerCallUSD = per(u.CostUSD)
	side.TokensPerCall = measureTokens{Input: per(float64(u.InputTokens)), CacheRead: per(float64(u.CacheReadTokens)),
		CacheWrite: per(float64(u.CacheWriteTokens)), CacheWriteLong: per(float64(u.CacheWriteLongTokens)),
		Reasoning: per(float64(u.ReasoningTokens)), Output: per(float64(u.OutputTokens))}
	side.UnitsPerCall = per(u.Units)
	return side
}
