// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/eval"
	"github.com/Ken-Technology/bobr/internal/eval/testspend"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/simple"
)

// TestWireBindsEvals: Wire sets the eval service, bound to the built API, its keys and its outbound client, and
// the test spend admitter is first in the admitter chain.
func TestWireBindsEvals(t *testing.T) {
	srv := servertest.Start(t)
	if svc, ok := srv.Parts.Evals.(*eval.Service); !ok {
		t.Errorf("Parts.Evals is %T, want *eval.Service", srv.Parts.Evals)
	} else if svc.API() == nil {
		t.Error("the eval service is not bound: API() is nil")
	}
	if srv.Parts.EvalHTTP == nil {
		t.Error("Parts.EvalHTTP is nil")
	}
	if !srv.Parts.EvalKeys.Ready() {
		t.Error("Parts.EvalKeys is not ready")
	}
	chain, ok := srv.Parts.Admitter.(simple.Admitters)
	if !ok || len(chain) == 0 {
		t.Fatalf("Parts.Admitter is %T, want a simple.Admitters chain", srv.Parts.Admitter)
	}
	if _, ok := chain[0].(*testspend.Admitter); !ok {
		t.Errorf("the first admitter is %T, want *testspend.Admitter", chain[0])
	}
}
