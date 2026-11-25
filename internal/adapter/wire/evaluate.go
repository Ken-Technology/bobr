// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package wire

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

var _ core.Evaluator = (*Adapter)(nil)

// evaluateBody is the body of POST {base_url}/evaluate: the request's fields plus the vendor model.
type evaluateBody struct {
	Model string `json:"model"`
	*core.EvalRequest
}

// Evaluate posts the request to {base_url}/evaluate with the vendor model, and returns the answer with
// ProbabilitySource vendor. bobr's route checks the answer.
func (a *Adapter) Evaluate(ctx context.Context, t core.Target, req *core.EvalRequest) (*core.EvalResponse, error) {
	out := &core.EvalResponse{}
	if err := a.post(ctx, t, "/evaluate", evaluateBody{Model: t.VendorModel, EvalRequest: req}, out); err != nil {
		return nil, err
	}
	out.ProbabilitySource = core.ProbabilityVendor
	return out, nil
}
