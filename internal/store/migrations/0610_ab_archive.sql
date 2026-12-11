-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- The A/B archive: experiments run before bobr, or in another tool, kept to read. Nothing on the call path, the
-- registry or its snapshot reads these tables, so an archived experiment never assigns a unit or routes a call.
-- POST /admin/v1/ab/archive/import writes them. An experiment is keyed by name, and an import matches it by
-- external_id; a rename carries its readouts and assignments along. The child keys are deferrable so a dry run
-- can count rows whose experiment an earlier batch of the same file adds.
CREATE TABLE ab_archive_experiments (
  project text NOT NULL REFERENCES projects(name), name text NOT NULL, tenant text NOT NULL DEFAULT '',
  kind text NOT NULL DEFAULT '', title text NOT NULL DEFAULT '', hypothesis text NOT NULL DEFAULT '',
  primary_metric text NOT NULL DEFAULT '', arms jsonb NOT NULL DEFAULT '[]', status text NOT NULL DEFAULT '',
  decision jsonb, started_at timestamptz, ended_at timestamptz, origin_at timestamptz NOT NULL,
  origin_by text NOT NULL DEFAULT '', meta jsonb NOT NULL DEFAULT '{}', external_id text NOT NULL,
  imported_at timestamptz NOT NULL DEFAULT now(), imported_by text NOT NULL,
  PRIMARY KEY (project, name));
CREATE UNIQUE INDEX ab_archive_experiments_external ON ab_archive_experiments (project, external_id);
CREATE INDEX ab_archive_experiments_tenant ON ab_archive_experiments (project, tenant, origin_at DESC);
CREATE TABLE ab_archive_readouts (
  project text NOT NULL, experiment text NOT NULL, at timestamptz NOT NULL, payload jsonb NOT NULL,
  external_id text NOT NULL, imported_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (project, external_id),
  FOREIGN KEY (project, experiment) REFERENCES ab_archive_experiments (project, name) ON UPDATE CASCADE DEFERRABLE);
CREATE INDEX ab_archive_readouts_experiment ON ab_archive_readouts (project, experiment, at);
CREATE TABLE ab_archive_assignments (
  project text NOT NULL, experiment text NOT NULL, unit_key text NOT NULL, arm text NOT NULL, at timestamptz NOT NULL,
  meta jsonb NOT NULL DEFAULT '{}', external_id text NOT NULL,
  PRIMARY KEY (project, external_id),
  FOREIGN KEY (project, experiment) REFERENCES ab_archive_experiments (project, name) ON UPDATE CASCADE DEFERRABLE);
CREATE INDEX ab_archive_assignments_arm ON ab_archive_assignments (project, experiment, arm);
