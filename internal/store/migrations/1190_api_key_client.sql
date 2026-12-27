-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- keys: the client a key was made for, such as "claude-code"; '' for none. Set at creation, never changed.
ALTER TABLE api_keys ADD COLUMN client text NOT NULL DEFAULT '';
