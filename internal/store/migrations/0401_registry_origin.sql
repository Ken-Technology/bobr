-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- A change can carry the time and author of the version it came from, such as a version imported from another
-- tool. created_at and actor stay the write's own time and key. origin_at NULL means no origin.
ALTER TABLE registry_changes ADD COLUMN origin_at timestamptz, ADD COLUMN origin_by text NOT NULL DEFAULT '';
