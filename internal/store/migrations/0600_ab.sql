-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- The A/B tables: the outcomes apps report per unit, the stored hourly reports of each phase, and the
-- replays of a phase. The ledger column calls.experiment and its index calls_experiment are in 0001.
CREATE TABLE ab_outcomes (
  id uuid PRIMARY KEY, project text NOT NULL REFERENCES projects(name), name text NOT NULL,
  unit_key text NOT NULL DEFAULT '', tenant text NOT NULL DEFAULT '', entity text NOT NULL DEFAULT '',
  call_id text NOT NULL DEFAULT '',
  value double precision NOT NULL DEFAULT 1, occurred_at timestamptz NOT NULL,
  received_at timestamptz NOT NULL DEFAULT now(), external_id text,
  CHECK (unit_key <> '' OR tenant <> '' OR entity <> '' OR call_id <> ''));
CREATE UNIQUE INDEX ab_outcomes_external ON ab_outcomes (project, external_id) WHERE external_id IS NOT NULL;
CREATE INDEX ab_outcomes_name_time ON ab_outcomes (project, name, occurred_at);
CREATE INDEX ab_outcomes_unit ON ab_outcomes (project, name, unit_key) WHERE unit_key <> '';
CREATE TABLE ab_reports (
  project text NOT NULL REFERENCES projects(name), experiment text NOT NULL, phase integer NOT NULL,
  hour timestamptz NOT NULL, computed_at timestamptz NOT NULL, report jsonb NOT NULL,
  PRIMARY KEY (project, experiment, phase, hour));
CREATE TABLE ab_replays (
  project text NOT NULL REFERENCES projects(name), experiment text NOT NULL, phase integer NOT NULL,
  run_id text NOT NULL, dataset text NOT NULL, started_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (project, run_id));
CREATE INDEX ab_replays_phase ON ab_replays (project, experiment, phase, started_at DESC);
