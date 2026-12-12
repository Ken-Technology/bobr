-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- Whether capture was off for the span's trace when the span was stored. Capture off for any span of a trace holds
-- for the whole trace: a span of it that comes in a later request is stored with capture off too, and the trace's
-- summary reads names and metadata only from such spans. Spans stored before this column read false.
ALTER TABLE spans ADD COLUMN IF NOT EXISTS capture_off boolean NOT NULL DEFAULT false;
