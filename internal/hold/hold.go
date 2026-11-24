// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package hold skips a vendor key that ran out of money, a billing hold, until it is released or
// expires. Until the budgets workstream builds it, it passes everything through and starts nothing.
package hold

import (
	"context"
	"log/slog"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// Options is what New builds a Hold from.
type Options struct {
	Store core.Store
	Clock core.Clock
	Log   *slog.Logger
	Node  string
	Fire  func(core.BudgetAlert) // sends a vendor_billing alert
}

// Hold is the billing-hold router of one process.
type Hold struct{ o Options }

// New returns a Hold. It starts nothing.
func New(o Options) *Hold { return &Hold{o: o} }

// Wrap wraps inner with the billing holds: it returns inner until the budgets workstream builds it.
func (h *Hold) Wrap(inner core.Router) core.Router { return inner }

// Close stops the hold's work. It does nothing yet.
func (h *Hold) Close(ctx context.Context) {}

// Jobs returns the hold's background loops: none yet.
func (h *Hold) Jobs() []api.Job { return nil }
