// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/batch"
	"github.com/Ken-Technology/bobr/internal/core"
)

// New fills Parts.Planner, the plan route's part. More than 10,000 rows are refused before anything else, and
// until the server binds its API a plan is an error, never a plan made without the resolver.
func TestPlannerPartRegistered(t *testing.T) {
	b, err := batch.New(deps())
	if err != nil {
		t.Fatal(err)
	}
	if b.Parts.Planner == nil {
		t.Fatal("New left Parts.Planner nil")
	}
	p := core.Principal{Project: "demo", Name: "app-1", Kind: "key", Role: core.RoleCall}
	spec := core.BatchJobSpec{Operation: "support.summarize"}

	_, err = b.Parts.Planner.Plan(context.Background(), p, core.BatchJobCreate{Spec: spec, Rows: make([]core.BatchRowIn, core.BatchMaxPlanRows+1)})
	if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "at most 10000 rows in a plan") {
		t.Fatalf("10001 rows: %v; want invalid, at most 10000 rows in a plan", err)
	}
	plan, err := b.Parts.Planner.Plan(context.Background(), p, core.BatchJobCreate{Spec: spec})
	if plan != nil || err == nil || !strings.Contains(err.Error(), "not bound") {
		t.Fatalf("before the bind: %v, %v; want an error saying the API is not bound", plan, err)
	}
}
