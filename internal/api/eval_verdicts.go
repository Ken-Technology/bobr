// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evalgate"
)

// runVerdicts answers a verdict for each candidate of run, for GET /admin/v1/eval/runs/{id}; nil leaves verdicts
// out of the answer.
func (a *API) runVerdicts(ctx context.Context, run *core.EvalRun) ([]core.RunVerdict, error) {
	return evalgate.Verdicts(ctx, a.p.Store, run)
}
