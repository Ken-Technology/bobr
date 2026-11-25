// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// TestBudgetStubs held a row for each budget store method that was not built yet, and the task that built a
// method deleted its row. Every one is built now. SetCountHook, built from the start, keeps the hook, and a nil
// hook clears it, on a store with no database.
func TestBudgetStubs(t *testing.T) {
	st := new(store.PG)
	st.SetCountHook(func([]core.CallRow) {})
	st.SetCountHook(nil)
}
