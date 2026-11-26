-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- 0903: scores on traces, spans and sessions (observability task 50).
ALTER TABLE eval_scores
  ADD COLUMN trace_id text,
  ADD COLUMN span_id text,
  ADD COLUMN session_id text;

ALTER TABLE eval_scores DROP CONSTRAINT eval_scores_check;
ALTER TABLE eval_scores ADD CONSTRAINT eval_scores_target
  CHECK (result_id IS NOT NULL OR call_id IS NOT NULL OR trace_id IS NOT NULL OR session_id IS NOT NULL);
ALTER TABLE eval_scores ADD CONSTRAINT eval_scores_span_trace
  CHECK (span_id IS NULL OR trace_id IS NOT NULL);

CREATE INDEX eval_scores_trace ON eval_scores (project, trace_id) WHERE trace_id IS NOT NULL;
CREATE INDEX eval_scores_session ON eval_scores (project, session_id) WHERE session_id IS NOT NULL;
