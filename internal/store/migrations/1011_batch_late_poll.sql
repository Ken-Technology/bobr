-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- The vendor batches escalation polls late (batch task 11, BatchLateStore.LateChunks): abandoned, or cancelled
-- ahead of a deadline, until the vendor ends them. Every process reads the due ones each round, so they are
-- indexed by their next poll.
CREATE INDEX batch_chunks_late ON batch_chunks (next_poll_at) WHERE ended_at IS NULL AND state IN ('abandoned', 'canceling');
