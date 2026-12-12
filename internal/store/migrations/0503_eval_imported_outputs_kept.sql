-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- An import is the only copy of its history, so its outputs are kept unless the project says how long: with
-- tests.imported_output_days, new with this migration and so set in no project yet, or else with tests.output_days.
-- Before it, an import's results expired at the import plus tests.output_days, default 90. This clears that expiry on
-- the results of runs of kind import that still hold an output, in projects whose settings do not set
-- tests.output_days: a project that set it keeps the expiry it chose, as its new imports do. It leaves the results of
-- runs bobr generated alone. One UPDATE of one nullable column, with no table rewrite: the outputs stay where they are,
-- and a second run finds no row. A server of the version before reads a NULL expiry as never expiring, as it always has.
-- tests.output_days is compared as jsonb, so a value of any form never fails the migration: a number above 0 sets it.
UPDATE eval_results SET output_expires_at = NULL
WHERE output_expires_at IS NOT NULL AND output IS NOT NULL
  AND run_id IN (SELECT id FROM eval_runs WHERE kind = 'import')
  AND NOT EXISTS (
    SELECT 1 FROM registry_objects o
    WHERE o.project = eval_results.project AND o.kind = 'settings' AND o.name = 'project' AND NOT o.deleted
      AND jsonb_typeof(o.spec #> '{tests,output_days}') = 'number' AND o.spec #> '{tests,output_days}' > '0');
