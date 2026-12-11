-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- An imported run's id in the tool it came from: an import whose id the project holds is skipped, not written twice.
ALTER TABLE eval_runs ADD COLUMN external_id text;
CREATE UNIQUE INDEX eval_runs_external ON eval_runs (project, external_id) WHERE external_id IS NOT NULL;
