// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"fmt"

	"github.com/Ken-Technology/bobr/internal/core"
)

// OutcomeSumsSQL is the statement OutcomeSums runs for unit, for the store_test tests of its plan.
func OutcomeSumsSQL(unit core.UnitKind) string {
	return fmt.Sprintf(outcomeSumsSQL, unitKeys[unit], outcomeKeys[unit])
}
