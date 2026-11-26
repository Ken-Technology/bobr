// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"log/slog"
)

// The rounds of the demote and drift loops, and the reason of a demotion for a model change, for the
// external tests.
var (
	DemoteRound, DriftRound = demoteRound, driftRound
	ModelReason             = modelReason
)

// DemoteRoundLogged runs a demote round on s's store and registry that logs to log.
func DemoteRoundLogged(ctx context.Context, s *Service, log *slog.Logger) error {
	return demoteRound(ctx, &Service{store: s.store, registry: s.registry, clock: s.clock, log: log})
}
