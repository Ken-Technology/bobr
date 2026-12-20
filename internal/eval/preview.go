// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Preview answers the run Start would write for in, with what each candidate would run, and writes nothing: no
// run, no test spend counter, nothing for the executor. It refuses what Start refuses, with the same errors.
func (s *Service) Preview(ctx context.Context, p core.Principal, in core.StartRun) (*core.EvalRun, error) {
	return s.prepare(ctx, p, in, true)
}
