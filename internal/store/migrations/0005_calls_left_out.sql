-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- left_out names each route entry a call left out before routing because its input estimate was over the entry's
-- max_input_tokens, with the estimate and the limit. Every row of the call's run carries it; older rows keep ''.
-- Adding a column with a constant default changes only the catalog, but it takes the strongest lock on calls: it
-- waits for every open read of calls, such as an export, and every ledger write and calls read that comes after
-- waits behind it. So it waits 5 seconds at most: then the migration rolls back, bobr serve exits with a lock
-- timeout, and the next start applies it.
SET LOCAL lock_timeout = '5s';
ALTER TABLE calls ADD COLUMN left_out text NOT NULL DEFAULT '';
