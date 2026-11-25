-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- 0901: the agent trace store (observability task 40).

-- spans: one row per span an app sent. Text never sits in a column: it is a capture under id.
CREATE TABLE spans (
  project text NOT NULL,
  trace_id text NOT NULL,
  span_id text NOT NULL,
  id uuid NOT NULL,
  parent_span_id text NOT NULL DEFAULT '',
  name text NOT NULL,
  type text NOT NULL CHECK (type IN ('span', 'generation', 'embedding', 'agent', 'tool', 'retriever', 'chain', 'evaluator', 'guardrail', 'event')),
  kind text NOT NULL CHECK (kind IN ('internal', 'server', 'client', 'producer', 'consumer')),
  started_at timestamptz NOT NULL,
  ended_at timestamptz NOT NULL,
  latency_ms bigint NOT NULL DEFAULT 0,
  status text NOT NULL CHECK (status IN ('ok', 'error', 'unset')),
  error_type text NOT NULL DEFAULT '',
  level text NOT NULL DEFAULT 'default' CHECK (level IN ('debug', 'default', 'warning', 'error')),
  service text NOT NULL DEFAULT '',
  operation text NOT NULL DEFAULT '',
  tool text NOT NULL DEFAULT '',
  agent text NOT NULL DEFAULT '',
  model text NOT NULL DEFAULT '',
  call_id uuid,
  via_gateway boolean NOT NULL DEFAULT false,
  trace_name text NOT NULL DEFAULT '',
  user_id text NOT NULL DEFAULT '',
  session_id text NOT NULL DEFAULT '',
  tenant text NOT NULL DEFAULT '',
  environment text NOT NULL DEFAULT '',
  release text NOT NULL DEFAULT '',
  version text NOT NULL DEFAULT '',
  tags text[] NOT NULL DEFAULT '{}',
  trace_metadata jsonb NOT NULL DEFAULT '{}',
  attributes jsonb NOT NULL DEFAULT '{}',
  events jsonb NOT NULL DEFAULT '[]',
  has_text boolean NOT NULL DEFAULT false,
  sensitive boolean NOT NULL DEFAULT false,
  caller text NOT NULL DEFAULT '',
  received_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (project, trace_id, span_id));
CREATE UNIQUE INDEX spans_id ON spans (id);
CREATE INDEX spans_project_time ON spans (project, started_at);
CREATE INDEX spans_call ON spans (call_id) WHERE call_id IS NOT NULL;

-- traces: one summary per trace, recomputed from spans and calls by the observability.traces job.
CREATE TABLE traces (
  project text NOT NULL,
  trace_id text NOT NULL,
  name text NOT NULL DEFAULT '',
  root_span_id text NOT NULL DEFAULT '',
  started_at timestamptz NOT NULL,
  ended_at timestamptz NOT NULL,
  duration_ms bigint NOT NULL DEFAULT 0,
  status text NOT NULL DEFAULT 'ok',
  errors bigint NOT NULL DEFAULT 0,
  spans bigint NOT NULL DEFAULT 0,
  calls bigint NOT NULL DEFAULT 0,
  cost_usd numeric(18,9) NOT NULL DEFAULT 0,
  input_tokens bigint NOT NULL DEFAULT 0,
  cache_read_tokens bigint NOT NULL DEFAULT 0,
  cache_write_tokens bigint NOT NULL DEFAULT 0,
  reasoning_tokens bigint NOT NULL DEFAULT 0,
  output_tokens bigint NOT NULL DEFAULT 0,
  unpriced_calls bigint NOT NULL DEFAULT 0,
  user_id text NOT NULL DEFAULT '',
  session_id text NOT NULL DEFAULT '',
  tenant text NOT NULL DEFAULT '',
  environment text NOT NULL DEFAULT '',
  release text NOT NULL DEFAULT '',
  tags text[] NOT NULL DEFAULT '{}',
  metadata jsonb NOT NULL DEFAULT '{}',
  operations text[] NOT NULL DEFAULT '{}',
  models text[] NOT NULL DEFAULT '{}',
  names text[] NOT NULL DEFAULT '{}',
  tools text[] NOT NULL DEFAULT '{}',
  agents text[] NOT NULL DEFAULT '{}',
  failed_steps text[] NOT NULL DEFAULT '{}',
  truncated boolean NOT NULL DEFAULT false,
  sensitive boolean NOT NULL DEFAULT false,
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (project, trace_id));
CREATE INDEX traces_project_time ON traces (project, started_at DESC);
CREATE INDEX traces_session ON traces (project, session_id, started_at) WHERE session_id <> '';
CREATE INDEX traces_user ON traces (project, user_id, started_at) WHERE user_id <> '';
CREATE INDEX traces_tags ON traces USING gin (tags);
CREATE INDEX traces_tools ON traces USING gin (tools);
CREATE INDEX traces_failed_steps ON traces USING gin (failed_steps);
CREATE INDEX traces_operations ON traces USING gin (operations);
CREATE INDEX traces_models ON traces USING gin (models);
CREATE INDEX traces_metadata ON traces USING gin (metadata jsonb_path_ops);

-- traces_dirty: traces whose summary must be recomputed. The triggers below fill it.
CREATE TABLE traces_dirty (
  project text NOT NULL,
  trace_id text NOT NULL,
  marked_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (project, trace_id));
CREATE INDEX traces_dirty_marked ON traces_dirty (marked_at);

-- Marks the trace of every inserted span dirty, once per insert statement. It never fails: it only inserts,
-- with ON CONFLICT DO NOTHING. It adds the marks in byte order of project, then trace id, so two inserts never
-- wait on each other in a cycle.
CREATE FUNCTION spans_mark_traces_dirty() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  INSERT INTO traces_dirty (project, trace_id)
  SELECT DISTINCT project COLLATE "C", trace_id COLLATE "C" FROM new_spans
  ORDER BY 1, 2
  ON CONFLICT DO NOTHING;
  RETURN NULL;
END $$;

CREATE TRIGGER spans_traces_dirty AFTER INSERT ON spans
  REFERENCING NEW TABLE AS new_spans
  FOR EACH STATEMENT EXECUTE FUNCTION spans_mark_traces_dirty();

-- Marks the trace of every inserted ledger row made inside an app span (a trace id and a parent span id) dirty,
-- the same way.
CREATE FUNCTION calls_mark_traces_dirty() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  INSERT INTO traces_dirty (project, trace_id)
  SELECT DISTINCT project COLLATE "C", trace_id COLLATE "C" FROM new_calls
  WHERE trace_id <> '' AND parent_span_id <> ''
  ORDER BY 1, 2
  ON CONFLICT DO NOTHING;
  RETURN NULL;
END $$;

CREATE TRIGGER calls_traces_dirty AFTER INSERT ON calls
  REFERENCING NEW TABLE AS new_calls
  FOR EACH STATEMENT EXECUTE FUNCTION calls_mark_traces_dirty();

-- trace_comments: people's comments on a trace, a span of it, or a session. The text is sealed.
CREATE TABLE trace_comments (
  id uuid PRIMARY KEY,
  project text NOT NULL,
  trace_id text NOT NULL DEFAULT '',
  span_id text NOT NULL DEFAULT '',
  session_id text NOT NULL DEFAULT '',
  author text NOT NULL,              -- the key's or person's name, as rows' caller
  body bytea NOT NULL,               -- sealed, secretbox purpose trace_comments
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK (trace_id <> '' OR session_id <> ''));
CREATE INDEX trace_comments_trace ON trace_comments (project, trace_id) WHERE trace_id <> '';
CREATE INDEX trace_comments_session ON trace_comments (project, session_id) WHERE session_id <> '';

-- trace_media: media items of spans' text, one copy per project by SHA-256. The bytes are sealed.
CREATE TABLE trace_media (
  id uuid PRIMARY KEY,
  project text NOT NULL,
  trace_id text NOT NULL DEFAULT '',
  span_id text NOT NULL DEFAULT '',
  content_type text NOT NULL,
  size bigint NOT NULL,
  sha256 text NOT NULL,
  source text NOT NULL CHECK (source IN ('data_uri', 'upload')),
  data bytea,                        -- sealed, purpose trace_media; null until uploaded
  created_at timestamptz NOT NULL DEFAULT now(),
  uploaded_at timestamptz,
  expires_at timestamptz NOT NULL);
CREATE UNIQUE INDEX trace_media_sha256 ON trace_media (project, sha256);
CREATE INDEX trace_media_trace ON trace_media (project, trace_id);
CREATE INDEX trace_media_expires ON trace_media (expires_at);

-- calls_session: the calls of a session, for the session pages.
CREATE INDEX calls_session ON calls (project, session_id, started_at) WHERE session_id <> '';
