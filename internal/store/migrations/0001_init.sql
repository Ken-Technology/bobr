-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- The first schema. Migrations are forward-only: never edit this file once released.

CREATE TABLE schema_migrations (version integer PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now());

CREATE TABLE projects (name text PRIMARY KEY, created_at timestamptz NOT NULL DEFAULT now());

CREATE TABLE api_keys (
  id text PRIMARY KEY, project text NOT NULL REFERENCES projects(name), name text NOT NULL,
  role text NOT NULL CHECK (role IN ('call','read','change','admin')),
  sha256 text NOT NULL UNIQUE, prefix text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(), revoked_at timestamptz,
  UNIQUE (project, name));

CREATE TABLE secrets (
  project text NOT NULL REFERENCES projects(name), name text NOT NULL, ciphertext bytea NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (project, name));

CREATE TABLE registry_objects (
  project text NOT NULL REFERENCES projects(name), kind text NOT NULL, name text NOT NULL,
  version bigint NOT NULL, spec jsonb NOT NULL, deleted boolean NOT NULL DEFAULT false,
  updated_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL,
  PRIMARY KEY (project, kind, name));

CREATE TABLE registry_changes (
  id bigserial PRIMARY KEY, project text NOT NULL REFERENCES projects(name), kind text NOT NULL, name text NOT NULL,
  version bigint NOT NULL, before jsonb, after jsonb, reason text NOT NULL,
  actor text NOT NULL, actor_kind text NOT NULL, on_behalf_of text NOT NULL DEFAULT '',
  revert_of bigint REFERENCES registry_changes(id), created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX registry_changes_object ON registry_changes (project, kind, name, id DESC);
CREATE INDEX registry_changes_project_id ON registry_changes (project, id DESC);

-- "group" is a reserved word in SQL, so the column is grp; the JSON field stays "group".
CREATE TABLE calls (
  id uuid PRIMARY KEY, call_id uuid NOT NULL, attempt integer NOT NULL, project text NOT NULL,
  started_at timestamptz NOT NULL, operation text NOT NULL, grp text NOT NULL, variant text NOT NULL,
  type text NOT NULL, model text NOT NULL, model_version bigint NOT NULL DEFAULT 0,
  vendor text NOT NULL, vendor_model text NOT NULL, status text NOT NULL,
  error_kind text NOT NULL DEFAULT '', error_message text NOT NULL DEFAULT '', http_status integer NOT NULL DEFAULT 0,
  finish_reason text NOT NULL DEFAULT '', tier smallint NOT NULL DEFAULT 0,
  fell_back boolean NOT NULL DEFAULT false, stream boolean NOT NULL DEFAULT false,
  input_tokens bigint NOT NULL DEFAULT 0, cache_read_tokens bigint NOT NULL DEFAULT 0,
  cache_write_tokens bigint NOT NULL DEFAULT 0, cache_write_long_tokens bigint NOT NULL DEFAULT 0,
  reasoning_tokens bigint NOT NULL DEFAULT 0,
  output_tokens bigint NOT NULL DEFAULT 0, units double precision NOT NULL DEFAULT 0, usage_raw jsonb,
  vendor_cost_usd numeric(18,9), cost_usd numeric(18,9) NOT NULL DEFAULT 0, cost_source text NOT NULL,
  latency_ms bigint NOT NULL DEFAULT 0, ttft_ms bigint NOT NULL DEFAULT 0,
  cache_status text NOT NULL DEFAULT 'off', thinking_asked text NOT NULL DEFAULT '', thinking_sent text NOT NULL DEFAULT '',
  prompt_name text NOT NULL DEFAULT '', prompt_version bigint NOT NULL DEFAULT 0,
  tenant text NOT NULL DEFAULT '', entity text NOT NULL DEFAULT '', unit_key text NOT NULL DEFAULT '',
  config_hash text NOT NULL DEFAULT '', trusted boolean NOT NULL, source text NOT NULL,
  external_id text, sensitive boolean NOT NULL DEFAULT false, has_capture boolean NOT NULL DEFAULT false,
  cache_reason text NOT NULL DEFAULT '', cache_hit_of text NOT NULL DEFAULT '',
  saved_usd numeric(18,9) NOT NULL DEFAULT 0, cache_plan_id bigint NOT NULL DEFAULT 0,
  budget_action text NOT NULL DEFAULT '', budget_name text NOT NULL DEFAULT '',
  lane text NOT NULL DEFAULT 'sync', job_id text NOT NULL DEFAULT '',
  run text NOT NULL DEFAULT '', variant_forced boolean NOT NULL DEFAULT false,
  experiment text NOT NULL DEFAULT '', family text NOT NULL DEFAULT '', catalog_model text NOT NULL DEFAULT '',
  trace_id text NOT NULL DEFAULT '', parent_span_id text NOT NULL DEFAULT '',
  session_id text NOT NULL DEFAULT '', caller text NOT NULL DEFAULT '',
  payer text NOT NULL DEFAULT 'operator', tenant_key_id text NOT NULL DEFAULT '',
  privacy text NOT NULL DEFAULT '', privacy_met boolean NOT NULL DEFAULT false, picked text NOT NULL DEFAULT '',
  unit_kind text NOT NULL DEFAULT '', dimensions integer NOT NULL DEFAULT 0, schema_mode text NOT NULL DEFAULT '');
CREATE INDEX calls_project_time ON calls (project, started_at DESC, id);
CREATE INDEX calls_project_operation_time ON calls (project, operation, started_at DESC);
CREATE INDEX calls_call_id ON calls (call_id);
CREATE UNIQUE INDEX calls_external_id ON calls (project, external_id) WHERE external_id IS NOT NULL;
CREATE INDEX calls_project_run ON calls (project, run, started_at DESC) WHERE run <> '';
CREATE INDEX calls_trace ON calls (project, trace_id);
CREATE INDEX calls_experiment ON calls (project, experiment, started_at DESC) WHERE experiment <> '';
CREATE INDEX calls_job ON calls (project, job_id) WHERE job_id <> '';
CREATE INDEX calls_tenant_key ON calls (project, tenant_key_id, started_at DESC) WHERE tenant_key_id <> '';

CREATE TABLE captures (
  call_id uuid PRIMARY KEY, project text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz NOT NULL, request bytea NOT NULL, response bytea NOT NULL);
CREATE INDEX captures_expires ON captures (expires_at);
