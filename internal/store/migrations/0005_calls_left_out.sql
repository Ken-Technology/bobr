-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- left_out names each route entry a call left out before routing because its input estimate was over the entry's
-- max_input_tokens, with the estimate and the limit. Every row of the call's run carries it; older rows keep ''.
ALTER TABLE calls ADD COLUMN left_out text NOT NULL DEFAULT '';
