-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- Batch: jobs of many rows for one operation, the rows, the chunks sent to one target together, each job's
-- events, and the OpenAI file objects over jobs. Row text (batch_rows.request) and results (batch_rows.result)
-- arrive sealed with the secretbox purpose "batch"; this schema never holds them in the clear. The calls columns
-- batch rows use (lane, job_id, external_id and its unique index calls_external_id) are in 0001.

CREATE TABLE batch_jobs (
  id uuid PRIMARY KEY,
  project text NOT NULL REFERENCES projects(name),
  operation text NOT NULL,
  state text NOT NULL,
  source text NOT NULL DEFAULT 'native',
  spec jsonb NOT NULL,
  open boolean NOT NULL DEFAULT false,
  sensitive boolean NOT NULL DEFAULT false,
  created_by text NOT NULL,
  created_by_kind text NOT NULL,
  idempotency_key text NOT NULL DEFAULT '',
  deadline_at timestamptz,
  counts jsonb NOT NULL DEFAULT '{}',
  totals jsonb NOT NULL DEFAULT '{}',
  bytes bigint NOT NULL DEFAULT 0,
  lease_node text NOT NULL DEFAULT '',
  lease_until timestamptz,
  next_tick_at timestamptz,
  cancel_reason text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  started_at timestamptz,
  ended_at timestamptz,
  results_expire_at timestamptz);
CREATE INDEX batch_jobs_project ON batch_jobs (project, created_at DESC);
CREATE INDEX batch_jobs_due ON batch_jobs (next_tick_at) WHERE state IN ('running', 'canceling');
CREATE UNIQUE INDEX batch_jobs_idempotency ON batch_jobs (project, created_by_kind, created_by, idempotency_key)
  WHERE idempotency_key <> '';

CREATE TABLE batch_rows (
  job_id uuid NOT NULL REFERENCES batch_jobs(id) ON DELETE CASCADE,
  seq bigint NOT NULL,
  id uuid NOT NULL,
  custom_id text NOT NULL,
  state text NOT NULL,
  lane text NOT NULL DEFAULT '',
  attempts integer NOT NULL DEFAULT 0,
  attempt_log jsonb NOT NULL DEFAULT '[]',
  chunk_id uuid,
  excluded text[] NOT NULL DEFAULT '{}',
  tenant text NOT NULL DEFAULT '',
  entity text NOT NULL DEFAULT '',
  unit text NOT NULL DEFAULT '',
  est_input_tokens integer NOT NULL DEFAULT 0,
  bytes bigint NOT NULL DEFAULT 0,
  sensitive boolean NOT NULL DEFAULT false,
  request bytea,
  result bytea,
  error_kind text NOT NULL DEFAULT '',
  error_message text NOT NULL DEFAULT '',
  cost_usd double precision NOT NULL DEFAULT 0,
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (job_id, seq));
CREATE UNIQUE INDEX batch_rows_custom_id ON batch_rows (job_id, custom_id);
CREATE INDEX batch_rows_state ON batch_rows (job_id, state, seq);
CREATE INDEX batch_rows_chunk ON batch_rows (chunk_id) WHERE chunk_id IS NOT NULL;

CREATE TABLE batch_chunks (
  id uuid PRIMARY KEY,
  job_id uuid NOT NULL REFERENCES batch_jobs(id) ON DELETE CASCADE,
  project text NOT NULL,
  lane text NOT NULL,
  model text NOT NULL,
  vendor text NOT NULL,
  vendor_model text NOT NULL,
  tier integer NOT NULL DEFAULT 0,
  state text NOT NULL,
  vendor_batch_id text NOT NULL DEFAULT '',
  vendor_files text[] NOT NULL DEFAULT '{}',
  rows integer NOT NULL DEFAULT 0,
  counts jsonb NOT NULL DEFAULT '{}',
  est_usd double precision NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now(),
  submitted_at timestamptz,
  cancel_requested_at timestamptz,
  ended_at timestamptz,
  next_poll_at timestamptz,
  poll_lease_until timestamptz,
  poll_every_s integer NOT NULL DEFAULT 30,
  error text NOT NULL DEFAULT '');
CREATE INDEX batch_chunks_job ON batch_chunks (job_id, state);
CREATE INDEX batch_chunks_active ON batch_chunks (project, vendor) WHERE state IN ('submitting', 'running', 'canceling');
CREATE INDEX batch_chunks_ended ON batch_chunks (project, vendor, vendor_model, lane, ended_at DESC) WHERE state = 'ended';

CREATE TABLE batch_events (
  id bigserial PRIMARY KEY,
  job_id uuid NOT NULL REFERENCES batch_jobs(id) ON DELETE CASCADE,
  at timestamptz NOT NULL DEFAULT now(),
  kind text NOT NULL,
  chunk_id uuid,
  rows integer NOT NULL DEFAULT 0,
  detail jsonb,
  node text NOT NULL DEFAULT '');
CREATE INDEX batch_events_job ON batch_events (job_id, id);

CREATE TABLE batch_files (
  id text PRIMARY KEY,
  project text NOT NULL REFERENCES projects(name),
  created_by text NOT NULL,
  created_by_kind text NOT NULL,
  purpose text NOT NULL,
  filename text NOT NULL,
  bytes bigint NOT NULL DEFAULT 0,
  job_id uuid REFERENCES batch_jobs(id) ON DELETE SET NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz);
CREATE INDEX batch_files_project ON batch_files (project, created_at DESC);
