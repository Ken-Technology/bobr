-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- 0904: agent traces part 2: the text search index and trace evals (observability task 70).

-- trace_search_projects: the projects with observability.traces.search_text on. The marking trigger below reads it.
CREATE TABLE trace_search_projects (
  project text PRIMARY KEY REFERENCES projects(name),
  started_at timestamptz NOT NULL DEFAULT now(),
  backfill_before timestamptz);           -- the next backfill batch marks text older than this; null when done

-- trace_text_dirty: captures whose text the indexer must read.
CREATE TABLE trace_text_dirty (
  capture_id uuid PRIMARY KEY,
  project text NOT NULL,
  marked_at timestamptz NOT NULL DEFAULT now());

-- trace_text_index: one row per indexed capture, deleted with it.
CREATE TABLE trace_text_index (
  capture_id uuid PRIMARY KEY REFERENCES captures(call_id) ON DELETE CASCADE,
  project text NOT NULL,
  trace_id text NOT NULL,
  span_id text NOT NULL DEFAULT '',       -- the span whose text this is; '' for a gateway call
  call_id uuid,                           -- the ledger row whose text this is, else null
  operation text NOT NULL DEFAULT '',
  tenant text NOT NULL DEFAULT '',
  expires_at timestamptz NOT NULL,        -- the capture's
  input tsvector NOT NULL,                -- the words, unsealed, so Postgres can search them
  output tsvector NOT NULL,
  indexed_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX trace_text_index_trace ON trace_text_index (project, trace_id);
CREATE INDEX trace_text_index_rules ON trace_text_index (project, operation, tenant);
CREATE INDEX trace_text_index_input ON trace_text_index USING gin (input);
CREATE INDEX trace_text_index_output ON trace_text_index USING gin (output);

CREATE INDEX traces_ended ON traces (project, ended_at);

ALTER TABLE eval_datasets ADD COLUMN subject text NOT NULL DEFAULT 'call'
  CHECK (subject IN ('call', 'trace', 'session'));
ALTER TABLE eval_cases ADD COLUMN trace bytea;          -- sealed, purpose evals: the transcript
ALTER TABLE eval_results ADD COLUMN trace_id text, ADD COLUMN session_id text;
ALTER TABLE eval_label_items ADD COLUMN trace_id text, ADD COLUMN session_id text;
CREATE INDEX eval_results_trace ON eval_results (project, trace_id) WHERE trace_id IS NOT NULL;
CREATE INDEX eval_results_session ON eval_results (project, session_id) WHERE session_id IS NOT NULL;

-- Marks every inserted capture of a project with search on, once per insert statement. It never fails: it only
-- inserts, with ON CONFLICT DO NOTHING, and does nothing for a project that is not listed.
CREATE FUNCTION trace_text_mark() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  INSERT INTO trace_text_dirty (capture_id, project)
    SELECT n.call_id, n.project FROM new_rows n
    WHERE EXISTS (SELECT 1 FROM trace_search_projects p WHERE p.project = n.project)
    ON CONFLICT DO NOTHING;
  RETURN NULL;
END $$;
CREATE TRIGGER captures_trace_text AFTER INSERT ON captures
  REFERENCING NEW TABLE AS new_rows FOR EACH STATEMENT EXECUTE FUNCTION trace_text_mark();

-- The trace evals' run kinds, beside every kind 0500 allows.
ALTER TABLE eval_runs DROP CONSTRAINT eval_runs_kind_check;
ALTER TABLE eval_runs ADD CONSTRAINT eval_runs_kind_check
  CHECK (kind IN ('run', 'calibration', 'backfill', 'online', 'rescore', 'import', 'trace_backfill', 'trace_online'));
