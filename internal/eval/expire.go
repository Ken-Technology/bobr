// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"time"
)

// Output expiry: the loop "expire", every hour and one process at a time, deletes the output of every
// result past its output_expires_at and the reasons of its scores. Numbers, states and fingerprints stay.
// A generated output expires at the run's start plus the project's tests.output_days; an imported one at
// the import plus tests.imported_output_days, and with that setting absent or 0 it has none and is kept.

func init() {
	RegisterLoop(Loop{Name: "expire", Every: time.Hour, Run: func(ctx context.Context, s *Service) error {
		n, err := s.store.ExpireOutputs(ctx, s.clock.Now())
		if err != nil {
			return err
		}
		s.log.Info("eval: expired outputs deleted", "results", n)
		return nil
	}})
}
