-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- Migration 0503 changed before its release. Its first form, built from the source for a few hours, cleared the expiry
-- of every imported result, in projects that set tests.output_days too, and the migrator records versions only, so a
-- database that ran that form never runs 0503 as released: in such a project its imports never expire. This gives
-- them the expiry this release stores for an import there, the import plus tests.output_days: on the results of runs
-- of kind import that still hold an output and have no expiry, in projects whose settings set tests.output_days above
-- 0 and do not set tests.imported_output_days. It runs after 0504, so tests.output_days is at most 36500.
--
-- On a database that never ran that form no such result exists: a release before took every imported output's expiry
-- from tests.output_days or its default, 0503 as released clears none in such a project, and this release sets one on
-- each import there. Only a database that a build from the source served before this migration existed could hold
-- one more: an import into a project that set tests.output_days only after it, which then follows that setting too.
-- A second run finds no row.
UPDATE eval_results r
SET output_expires_at = r.created_at + make_interval(days => (o.spec #>> '{tests,output_days}')::int)
FROM eval_runs run, registry_objects o
WHERE r.output_expires_at IS NULL AND r.output IS NOT NULL
  AND run.id = r.run_id AND run.kind = 'import'
  AND o.project = r.project AND o.kind = 'settings' AND o.name = 'project' AND NOT o.deleted
  AND jsonb_typeof(o.spec #> '{tests,output_days}') = 'number' AND o.spec #> '{tests,output_days}' > '0'
  AND o.spec #> '{tests,imported_output_days}' IS NULL;
