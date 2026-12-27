-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- The summaries stored before 1210 have no root_status and no first_failed_step, and nothing summarizes a settled
-- trace again, so their rows in the list would keep the status guessed from their names. The job observability.traces
-- reads them a few hundred at a time, in key order after the key this row holds, in the time its round has left once
-- no trace coming in waits: it marks each that has no root_status dirty, so the same job rebuilds its summary, and
-- deletes the row at the end. So no migration reads or rewrites the whole traces table, and no statement marks every
-- trace at once: this one reads one row of traces. A database with no trace has nothing to read and gets no row.
CREATE TABLE traces_summary_scan (project text NOT NULL, trace_id text NOT NULL);
INSERT INTO traces_summary_scan SELECT '', '' WHERE EXISTS (SELECT 1 FROM traces);
