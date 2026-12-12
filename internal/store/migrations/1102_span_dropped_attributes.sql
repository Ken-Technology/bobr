-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- How many attributes, trace metadata entries and event attributes a span did not keep because capture was off for
-- it and their names are not on the capture-off allowlist. A count only: never a name or a value. Spans stored before
-- this column read 0.
ALTER TABLE spans ADD COLUMN IF NOT EXISTS dropped_attributes integer NOT NULL DEFAULT 0;
