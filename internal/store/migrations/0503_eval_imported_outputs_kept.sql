-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- An import is the only copy of its history, so its outputs are kept unless tests.imported_output_days, new with this
-- migration and so set in no project yet, says how long. Before it, an import's results expired at the import plus
-- tests.output_days: this clears that expiry on every result of a run of kind import, and leaves the results of runs
-- bobr generated alone. One UPDATE of one nullable column, with no table rewrite: the outputs stay where they are, and
-- a second run finds no row. A server of the version before reads a NULL expiry as never expiring, as it always has.
UPDATE eval_results SET output_expires_at = NULL
WHERE output_expires_at IS NOT NULL AND run_id IN (SELECT id FROM eval_runs WHERE kind = 'import');
