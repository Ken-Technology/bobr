-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- The traces that are capture off. Every write of a trace's text, media or a score's reason checks whether a span of
-- the trace is stored with capture_off, so the check reads this index, which holds only those spans, and not every
-- span of the trace.
CREATE INDEX IF NOT EXISTS spans_capture_off ON spans (project, trace_id) WHERE capture_off;
