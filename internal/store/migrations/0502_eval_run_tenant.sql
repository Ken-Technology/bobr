-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- The tenant a run belongs to, '' for none: an import of one tenant's history names it. eval_runs_tenant serves the
-- runs list's tenant filter, newest first; runs with no tenant, every server run, are not in it.
ALTER TABLE eval_runs ADD COLUMN tenant text NOT NULL DEFAULT '';
CREATE INDEX eval_runs_tenant ON eval_runs (project, tenant, created_at DESC) WHERE tenant <> '';
