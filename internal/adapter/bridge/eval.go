// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package bridge serves a type through a chat model (Target.Via "chat").
package bridge

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Evaluate serves an evaluation through the chat model of t, with ad's Chat. Task 09 builds it.
// Until then it answers bad_request, which stops the call.
func Evaluate(ctx context.Context, ad core.Adapter, t core.Target, req *core.EvalRequest) (*core.EvalResponse, error) {
	return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: evaluation through chat is not built yet"}
}
