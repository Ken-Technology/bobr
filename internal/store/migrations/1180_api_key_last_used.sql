-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- keys: when each API key last authenticated a request, written about once a minute by each process.
ALTER TABLE api_keys ADD COLUMN last_used_at timestamptz;
