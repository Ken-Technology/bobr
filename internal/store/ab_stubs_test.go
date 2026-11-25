// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TestABStoreStubsAnswerNotBuilt calls one method of each A/B store file: each answers ErrNotBuilt, which is not found.
func TestABStoreStubsAnswerNotBuilt(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	var q core.SumsQuery
	calls := map[string]func() error{
		"ab_sums.go":         func() error { _, err := st.ArmModels(ctx, "demo", q); return err },
		"ab_reports.go":      func() error { _, err := st.LatestReport(ctx, "demo", "", 0); return err },
		"ab_outcomes.go":     func() error { _, _, err := st.InsertOutcomes(ctx, "demo", nil); return err },
		"ab_outcome_sums.go": func() error { _, err := st.OutcomeSums(ctx, "demo", q, "reply"); return err },
		"ab_plan.go": func() error {
			_, _, err := st.PlanBaseline(ctx, "demo", core.ABPlanInput{}, core.MetricPair{})
			return err
		},
		"ab_score_sums.go": func() error { _, err := st.ScoreSums(ctx, "demo", q, "thumbs"); return err },
		"ab_replays.go":    func() error { _, err := st.LatestReplay(ctx, "demo", "x1", 1); return err },
	}
	for file, call := range calls {
		if err := call(); !errors.Is(err, store.ErrNotBuilt) || !errors.Is(err, core.ErrNotFound) {
			t.Errorf("%s: %v, want ErrNotBuilt", file, err)
		}
	}
}
