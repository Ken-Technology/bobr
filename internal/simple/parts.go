// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package simple

import (
	"context"
	"log/slog"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Gate always allows: no circuit breaker, no limits.
type Gate struct{}

var _ core.Gate = Gate{}

// Allow returns a done that does nothing with the usage and the error, and a nil refusal.
func (Gate) Allow(core.Target) (func(core.Usage, *core.VendorError), *core.VendorError) {
	return func(core.Usage, *core.VendorError) {}, nil
}

// Thinking sends the level that was asked, whatever the model declares.
type Thinking struct{}

var _ core.ThinkingMapper = Thinking{}

// Map returns asked.
func (Thinking) Map(_ core.Capabilities, asked core.ThinkingLevel) core.ThinkingLevel { return asked }

// Pricer prices an attempt from the price table: the route vendor's price, else the model's.
type Pricer struct{}

var _ core.Pricer = Pricer{}

// Cost is each token class times its price per million, plus units times the unit price.
// No usage, or no price, is 0 with core.CostNone. A cache price of 0 is not free: cache reads and
// writes bill at the input price and long writes at the write price, and the source is then
// core.CostEstimate. Under-reporting is the worse error for a ledger. Reasoning at 0 bills as output.
func (Pricer) Cost(model core.ModelSpec, rv core.RouteVendor, u core.Usage) (float64, core.CostSource) {
	p := model.Price
	if rv.Price != nil {
		p = *rv.Price
	}
	noUsage := u.InputTokens == 0 && u.CacheReadTokens == 0 && u.CacheWriteTokens == 0 && u.CacheWriteLongTokens == 0 &&
		u.ReasoningTokens == 0 && u.OutputTokens == 0 && u.Units == 0
	noPrice := p.Input == 0 && p.CacheRead == 0 && p.CacheWrite == 0 && p.CacheWriteLong == 0 &&
		p.Reasoning == 0 && p.Output == 0 && p.PerUnit == 0
	if noUsage || noPrice {
		return 0, core.CostNone
	}
	source := core.CostPriceTable
	// or is price, or fallback when price is 0; a fallback that prices tokens makes the cost an estimate.
	or := func(price, fallback float64, tokens int64) float64 {
		if price != 0 {
			return price
		}
		if tokens != 0 {
			source = core.CostEstimate
		}
		return fallback
	}
	read := or(p.CacheRead, p.Input, u.CacheReadTokens)
	write := or(p.CacheWrite, p.Input, u.CacheWriteTokens+u.CacheWriteLongTokens)
	long := or(p.CacheWriteLong, write, u.CacheWriteLongTokens)
	reasoning := p.Reasoning
	if reasoning == 0 {
		reasoning = p.Output
	}
	usd := (float64(u.InputTokens)*p.Input + float64(u.CacheReadTokens)*read + float64(u.CacheWriteTokens)*write +
		float64(u.CacheWriteLongTokens)*long + float64(u.ReasoningTokens)*reasoning + float64(u.OutputTokens)*p.Output) / 1e6
	return usd + u.Units*p.PerUnit, source
}

// Capturer stores nothing.
type Capturer struct{}

var _ core.Capturer = Capturer{}

// Capture stores nothing and returns false, so every row says has_capture false.
func (Capturer) Capture(context.Context, core.CallRow, []byte, []byte) bool { return false }

// Ledger inserts each row as it is recorded, on the call path. A failed
// insert logs a warning and never fails the call.
type Ledger struct {
	st  core.Store
	log *slog.Logger
}

var _ core.Ledger = (*Ledger)(nil)

// NewLedger returns a ledger that writes to st.
func NewLedger(st core.Store, log *slog.Logger) *Ledger {
	return &Ledger{st: st, log: log}
}

// Record inserts the row with its own 5-second context, so a cancelled request still records.
func (l *Ledger) Record(row core.CallRow) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := l.st.InsertCalls(ctx, []core.CallRow{row}); err != nil {
		l.log.Warn("ledger: row not stored", "call_id", row.CallID, "attempt", row.Attempt, "err", err)
	}
}

// Close has nothing to flush.
func (l *Ledger) Close(context.Context) error { return nil }
