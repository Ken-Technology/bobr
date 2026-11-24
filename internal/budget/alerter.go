// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import "github.com/Ken-Technology/bobr/internal/core"

// Alerter holds the alerts Fire queued until the alerts job takes them.
type Alerter interface {
	Queue(a core.BudgetAlert) // never blocks
	Take() []core.BudgetAlert // everything queued since the last Take
}

// NewAlerter drops what it is given and takes nothing.
func NewAlerter() Alerter { return dropAlerter{} }

// dropAlerter is NewAlerter's Alerter.
type dropAlerter struct{}

func (dropAlerter) Queue(a core.BudgetAlert) {}

func (dropAlerter) Take() []core.BudgetAlert { return nil }
