// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"time"
)

// ClientGoneRoundForTest runs one round of the loop client_gone as if the time were now.
func ClientGoneRoundForTest(ctx context.Context, s *Service, now time.Time) error {
	return s.clientGoneRound(ctx, now)
}
