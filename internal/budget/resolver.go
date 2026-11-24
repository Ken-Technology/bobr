// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import "github.com/Ken-Technology/bobr/internal/core"

// Resolver wraps inner with the budget switch: a call whose budgets are spent with no vendor left
// moves to a cheaper model. Until the budgets workstream builds it, it returns inner.
func (s *Service) Resolver(inner core.Resolver) core.Resolver { return inner }
