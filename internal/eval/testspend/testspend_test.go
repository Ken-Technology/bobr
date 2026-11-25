// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package testspend_test

import (
	"context"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/testspend"
)

// Until evals task 08, the admitter admits every attempt, with a run tag or without one.
func TestAdmitAdmitsEveryAttempt(t *testing.T) {
	a := testspend.New(testspend.Options{})
	for _, run := range []string{"run-1", ""} {
		adm := a.Admit(context.Background(), core.AdmitInput{CallID: core.NewID(), Project: "demo", Run: run})
		if adm.Refused != nil || adm.Budget != nil || adm.Settle != nil {
			t.Errorf("run tag %q: %+v, want a zero Admission", run, adm)
		}
	}
}
