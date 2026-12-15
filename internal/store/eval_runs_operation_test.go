// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestListRunsByOperation(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	reply := runFixture(t, st)
	classify := *reply
	classify.ID = core.NewID()
	suite := *reply.Specs.Suite
	suite.Operation = "support.classify"
	classify.Specs.Suite = &suite
	if err := st.CreateRun(ctx, &classify); err != nil {
		t.Fatal(err)
	}
	for op, want := range map[string][]string{
		"support.reply":    {reply.ID},
		"support.classify": {classify.ID},
		"agents.plan":      {},
		"":                 {classify.ID, reply.ID},
	} {
		runs, _, err := st.ListEvalRuns(ctx, "demo", core.RunFilter{Operation: op})
		if err != nil {
			t.Fatal(err)
		}
		if got := runIDs(runs); !slices.Equal(got, want) {
			t.Errorf("operation %q: %v, want %v", op, got, want)
		}
	}
}
