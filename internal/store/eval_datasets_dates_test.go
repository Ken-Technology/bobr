// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestPutCasesOneTime: a write that replaces a case closes its old row at the time the new row starts, so no
// moment has two versions of the case and none has no version.
func TestPutCasesOneTime(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	for _, text := range []string{"first", "second"} {
		if _, _, err := st.PutCases(ctx, k, "demo", "gold", []core.Case{dsCase("a1", text)}, dsAudit, false); err != nil {
			t.Fatal(err)
		}
	}
	var closedFrom, closedTo, liveFrom time.Time
	if err := st.Pool().QueryRow(ctx, `SELECT valid_from, valid_to FROM eval_cases
		WHERE project = 'demo' AND dataset = 'gold' AND id = 'a1' AND valid_to IS NOT NULL`).Scan(&closedFrom, &closedTo); err != nil {
		t.Fatal(err)
	}
	if err := st.Pool().QueryRow(ctx, `SELECT valid_from FROM eval_cases
		WHERE project = 'demo' AND dataset = 'gold' AND id = 'a1' AND valid_to IS NULL`).Scan(&liveFrom); err != nil {
		t.Fatal(err)
	}
	if !closedTo.Equal(liveFrom) || !closedFrom.Before(closedTo) {
		t.Fatalf("the old row is valid from %s to %s and the new one from %s; want the old row to end when the new one starts",
			closedFrom, closedTo, liveFrom)
	}
}
