// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// ClientGoneRoundForTest runs one round of the loop client_gone as if the time were now.
func ClientGoneRoundForTest(ctx context.Context, s *Service, now time.Time) error {
	return s.clientGoneRound(ctx, now)
}

// ClientGoneRoundWithStoreForTest is ClientGoneRoundForTest on a copy of s that reads and writes
// through st.
func ClientGoneRoundWithStoreForTest(ctx context.Context, s *Service, now time.Time, st core.Store) error {
	c := &Service{store: st, registry: s.registry, ledger: s.ledger, pricer: s.pricer, keys: s.keys, clock: s.clock,
		log: s.log, owner: s.owner, exec: s.exec}
	c.api.Store(s.api.Load())
	return c.clientGoneRound(ctx, now)
}

// SetClientHeartbeatForTest sets how long a client run posts nothing before its empty post, and answers
// a function that sets it back. No client run may be executing meanwhile.
func SetClientHeartbeatForTest(d time.Duration) (restore func()) {
	was := clientHeartbeat
	clientHeartbeat = d
	return func() { clientHeartbeat = was }
}
