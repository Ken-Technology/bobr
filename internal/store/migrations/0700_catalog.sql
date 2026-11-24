-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- The model catalog. Server-scope rows have project ''. The gateway never reads these tables on the call path.
-- Dates are date columns; Go carries them as YYYY-MM-DD strings.

CREATE TABLE catalog_source_state (
  name text PRIMARY KEY, etag text NOT NULL DEFAULT '', last_modified text NOT NULL DEFAULT '',
  last_run bigint NOT NULL DEFAULT 0, last_ok_run bigint NOT NULL DEFAULT 0, last_ok_at timestamptz,
  failures integer NOT NULL DEFAULT 0, last_error text NOT NULL DEFAULT '');

CREATE TABLE catalog_runs (
  id bigserial PRIMARY KEY, source text NOT NULL, project text NOT NULL DEFAULT '',
  started_at timestamptz NOT NULL, finished_at timestamptz,
  status text NOT NULL CHECK (status IN ('running','ok','failed','guarded','dry_run','not_modified')),
  payload_sha256 text NOT NULL DEFAULT '', counts jsonb NOT NULL DEFAULT '{}', error text NOT NULL DEFAULT '');
CREATE INDEX catalog_runs_source ON catalog_runs (source, id DESC);
CREATE INDEX catalog_runs_project ON catalog_runs (project, id DESC);

CREATE TABLE catalog_models (
  id text PRIMARY KEY, lab text NOT NULL, name text NOT NULL, family text NOT NULL DEFAULT '',
  release_date date, knowledge_cutoff text NOT NULL DEFAULT '', status text NOT NULL,
  open_weights boolean NOT NULL DEFAULT false,
  input_modalities text[] NOT NULL DEFAULT '{}', output_modalities text[] NOT NULL DEFAULT '{}',
  context_window integer NOT NULL DEFAULT 0, max_input integer NOT NULL DEFAULT 0, max_output integer NOT NULL DEFAULT 0,
  facts jsonb NOT NULL DEFAULT '{}', source text NOT NULL,
  first_seen_run bigint NOT NULL, last_seen_run bigint NOT NULL, updated_run bigint NOT NULL);
CREATE INDEX catalog_models_family ON catalog_models (family, release_date);
CREATE INDEX catalog_models_lab ON catalog_models (lab);

CREATE TABLE catalog_offers (
  provider text NOT NULL, provider_model text NOT NULL, model_id text NOT NULL DEFAULT '',
  linked_by text NOT NULL DEFAULT '', price jsonb NOT NULL DEFAULT '{}',
  context_window integer NOT NULL DEFAULT 0, max_output integer NOT NULL DEFAULT 0,
  capabilities jsonb NOT NULL DEFAULT '{}', quantization text NOT NULL DEFAULT '', status text NOT NULL DEFAULT '',
  deprecated_at date, retires_at date, successor text NOT NULL DEFAULT '', source_url text NOT NULL DEFAULT '',
  fetched_at timestamptz NOT NULL, first_seen_run bigint NOT NULL, last_seen_run bigint NOT NULL,
  PRIMARY KEY (provider, provider_model));
CREATE INDEX catalog_offers_model ON catalog_offers (model_id);

CREATE TABLE catalog_history (
  id bigserial PRIMARY KEY, run_id bigint NOT NULL, subject text NOT NULL, field text NOT NULL,
  before jsonb, after jsonb);
CREATE INDEX catalog_history_run ON catalog_history (run_id);
CREATE INDEX catalog_history_subject ON catalog_history (subject, id DESC);

CREATE TABLE vendor_listings (
  project text NOT NULL, vendor text NOT NULL, vendor_model text NOT NULL, base_id text NOT NULL DEFAULT '',
  model_id text NOT NULL DEFAULT '', matched_by text NOT NULL DEFAULT '', facts jsonb NOT NULL DEFAULT '{}',
  first_seen timestamptz NOT NULL, last_seen timestamptz NOT NULL, missed integer NOT NULL DEFAULT 0,
  gone_since timestamptz, gone_reason text NOT NULL DEFAULT '',
  PRIMARY KEY (project, vendor, vendor_model));
CREATE INDEX vendor_listings_model ON vendor_listings (project, model_id);

CREATE TABLE review_items (
  id bigserial PRIMARY KEY, project text NOT NULL DEFAULT '', kind text NOT NULL, subject text NOT NULL,
  details jsonb NOT NULL DEFAULT '{}',
  status text NOT NULL DEFAULT 'open' CHECK (status IN ('open','accepted','rejected','closed')),
  opened_at timestamptz NOT NULL, resolved_at timestamptz, resolved_by text NOT NULL DEFAULT '',
  reason text NOT NULL DEFAULT '');
CREATE UNIQUE INDEX review_items_open ON review_items (project, kind, subject) WHERE status = 'open';

CREATE TABLE family_moves (
  id bigserial PRIMARY KEY, project text NOT NULL, family text NOT NULL, change_id bigint NOT NULL,
  from_model text NOT NULL, to_model text NOT NULL, to_catalog text NOT NULL DEFAULT '',
  trigger text NOT NULL CHECK (trigger IN ('catalog','person')), template_route jsonb NOT NULL DEFAULT '[]',
  predicted jsonb NOT NULL DEFAULT '{}', measured jsonb, measured_at timestamptz, evals jsonb NOT NULL DEFAULT '[]',
  status text NOT NULL DEFAULT 'moved' CHECK (status IN ('moved','reverted')), created_at timestamptz NOT NULL);
CREATE INDEX family_moves_family ON family_moves (project, family, id DESC);

CREATE TABLE notices (
  id bigserial PRIMARY KEY, project text NOT NULL, type text NOT NULL, subject text NOT NULL DEFAULT '',
  text text NOT NULL, data jsonb NOT NULL DEFAULT '{}', created_at timestamptz NOT NULL,
  delivery text NOT NULL CHECK (delivery IN ('off','pending','sent','failed')),
  deliveries jsonb NOT NULL DEFAULT '{}', next_attempt_at timestamptz);
CREATE INDEX notices_project ON notices (project, id DESC);
CREATE INDEX notices_subject ON notices (project, type, subject);
CREATE INDEX notices_due ON notices (next_attempt_at) WHERE delivery = 'pending';
