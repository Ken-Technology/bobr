// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import "github.com/Ken-Technology/bobr/internal/core"

// Router wraps inner with the budget filter: it skips spent vendors, lets a call go ahead when
// nothing else is left, or blocks it for a hard budget. Until the budgets workstream builds it, it
// returns inner.
func (s *Service) Router(inner core.Router) core.Router { return inner }
