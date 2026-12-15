// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// runTested answers what run tested, for GET /admin/v1/eval/runs/{id}; nil leaves tested out of the answer.
func (a *API) runTested(ctx context.Context, run *core.EvalRun) (*core.RunTested, error) {
	return nil, nil
}
