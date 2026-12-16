// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package ab_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// A rename of the operation a running experiment tests moves the experiment with it: the same operation under its
// new name is no change of what the experiment tests. Pointing it at another operation is still refused.
func TestGuardRenameRunningExperiment(t *testing.T) {
	srv := guardSlice(t)
	guardStart(t, srv)
	ans := guardDo(t, srv, http.StatusOK, "POST", "/admin/v1/objects/operation/support.draft/rename", `{"to":"support.compose"}`)
	if changes, _ := ans["changes"].([]any); len(changes) != 2 {
		t.Fatalf("rename: %v, want the operation and the experiment", ans)
	}
	spec, _ := guardState(t, srv)
	if spec.Operation != "support.compose" || spec.State != core.ExperimentRunning {
		t.Fatalf("experiment after the rename: operation %q, state %q", spec.Operation, spec.State)
	}
	v := guardDo(t, srv, http.StatusConflict, "PATCH", "/admin/v1/objects/experiment/draft-concise", `{"patch":{"operation":"support.reply"}}`)
	if e, _ := v["error"].(map[string]any); !strings.Contains(e["message"].(string), "its operation cannot change while it runs") {
		t.Fatalf("pointing a running experiment at another operation: %v", v)
	}
}
