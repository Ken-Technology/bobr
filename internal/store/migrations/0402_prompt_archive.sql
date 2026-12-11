-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- The prompt archive: prompt versions from before bobr, or from another tool, kept to read. It is not the registry:
-- no snapshot, fetch, render or call reads it, so it costs the registry nothing however large it grows (it is built
-- for 100,000 versions and more). POST /admin/v1/prompts/archive/import appends to it, and each (tenant, name)
-- numbers its own versions from 1. The primary key finds a prompt's newest version in one step, external_id makes
-- an import safe to run again, and prompt_archive_names (byte order) serves the list by tenant and name, its
-- prefix filter and its counts.
CREATE TABLE prompt_archive (
  project text NOT NULL REFERENCES projects(name), tenant text NOT NULL DEFAULT '', name text NOT NULL,
  version bigint NOT NULL, spec jsonb NOT NULL, source text NOT NULL DEFAULT '', origin_at timestamptz NOT NULL,
  origin_by text NOT NULL DEFAULT '', meta jsonb NOT NULL DEFAULT '{}', external_id text NOT NULL,
  imported_at timestamptz NOT NULL DEFAULT now(), imported_by text NOT NULL,
  PRIMARY KEY (project, tenant, name, version));
CREATE UNIQUE INDEX prompt_archive_external ON prompt_archive (project, external_id);
CREATE INDEX prompt_archive_names ON prompt_archive (project, tenant, name COLLATE "C");
