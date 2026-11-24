-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- The response cache and cache prediction (cache workstream). Forward-only: never edit this file once released.

-- An unlogged table: a cache needs no write-ahead log, and losing it after a crash costs only refills.
CREATE UNLOGGED TABLE response_cache (
  key bytea PRIMARY KEY, base_key bytea NOT NULL, project text NOT NULL, scope text NOT NULL,
  operation text NOT NULL, variant text NOT NULL, parts bytea NOT NULL, answer bytea NOT NULL,
  size_bytes integer NOT NULL, source_call_id uuid NOT NULL, vendor text NOT NULL, vendor_model text NOT NULL,
  cost_usd numeric(18,9) NOT NULL DEFAULT 0, tokens bigint NOT NULL DEFAULT 0, latency_ms bigint NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL, expires_at timestamptz NOT NULL,
  hits bigint NOT NULL DEFAULT 0, last_hit_at timestamptz);
CREATE INDEX response_cache_base_key ON response_cache (base_key);
CREATE INDEX response_cache_expires ON response_cache (expires_at);
CREATE INDEX response_cache_project_scope ON response_cache (project, scope);
CREATE INDEX response_cache_project_operation ON response_cache (project, operation);

CREATE TABLE call_prefixes (
  call_id uuid PRIMARY KEY, project text NOT NULL, operation text NOT NULL, variant text NOT NULL,
  started_at timestamptz NOT NULL, prompt_bytes integer NOT NULL,
  signature bigint NOT NULL DEFAULT 0, affinity bigint NOT NULL DEFAULT 0,
  breakpoints jsonb NOT NULL DEFAULT '[]', key_parts bytea NOT NULL, marks bytea NOT NULL);
CREATE INDEX call_prefixes_project_operation_started ON call_prefixes (project, operation, started_at);

CREATE TABLE cache_predictions (
  project text NOT NULL, operation text NOT NULL, variant text NOT NULL, vendor text NOT NULL,
  vendor_model text NOT NULL, day date NOT NULL, calls bigint NOT NULL DEFAULT 0,
  predicted_read double precision, predicted_write double precision, modeled_read double precision,
  achieved_read double precision, achieved_write double precision,
  tier text NOT NULL DEFAULT '', plan_id bigint NOT NULL DEFAULT 0, calibration_id bigint NOT NULL DEFAULT 0,
  computed_at timestamptz NOT NULL,
  CONSTRAINT cache_predictions_row UNIQUE (project, operation, variant, vendor, vendor_model, day, plan_id));

CREATE TABLE cache_calibrations (
  id bigserial PRIMARY KEY, project text NOT NULL, vendor text NOT NULL, vendor_model text NOT NULL,
  replicas integer NOT NULL, stickiness double precision NOT NULL, error double precision NOT NULL,
  calls bigint NOT NULL, window_start timestamptz NOT NULL, window_end timestamptz NOT NULL,
  computed_at timestamptz NOT NULL);
CREATE INDEX cache_calibrations_vendor ON cache_calibrations (project, vendor, vendor_model, computed_at);

CREATE TABLE cache_plans (
  id bigserial PRIMARY KEY, project text NOT NULL, operation text NOT NULL, variant text NOT NULL,
  plan jsonb NOT NULL, expected_read_share double precision NOT NULL, saving_usd_day double precision NOT NULL,
  levers jsonb NOT NULL DEFAULT '[]', reason text NOT NULL DEFAULT '', active boolean NOT NULL,
  created_at timestamptz NOT NULL, ended_at timestamptz, end_reason text NOT NULL DEFAULT '');
CREATE UNIQUE INDEX cache_plans_one_active ON cache_plans (project, operation, variant) WHERE active;
CREATE INDEX cache_plans_history ON cache_plans (project, operation, variant, created_at);

CREATE TABLE cache_alerts (
  id bigserial PRIMARY KEY, project text NOT NULL, type text NOT NULL, operation text NOT NULL,
  variant text NOT NULL DEFAULT '', day date NOT NULL, body jsonb NOT NULL,
  created_at timestamptz NOT NULL, delivered jsonb NOT NULL DEFAULT '{}',
  CONSTRAINT cache_alerts_once UNIQUE (project, type, operation, variant, day));
CREATE INDEX cache_alerts_project_created ON cache_alerts (project, created_at);
