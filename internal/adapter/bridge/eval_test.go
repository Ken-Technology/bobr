// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package bridge

import (
	"context"
	"errors"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Task 09 replaces this test when it builds the bridge.
func TestEvalBridgeStub(t *testing.T) {
	resp, err := Evaluate(context.Background(), nil, core.Target{Via: core.TypeChat}, &core.EvalRequest{})
	var ve *core.VendorError
	if resp != nil || !errors.As(err, &ve) || ve.Kind != core.ErrBadRequest ||
		ve.Message != "bobr: evaluation through chat is not built yet" {
		t.Fatalf("Evaluate = %v, %v", resp, err)
	}
}
