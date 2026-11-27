-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- The batch target stats (BatchStatsStore) read on indexes that hold only what they count. A vendor batch the
-- vendor failed after it was submitted is a sample too, so the chunks' index holds failed chunks beside ended
-- ones. The batch and flex ledger rows are found without reading the project's other calls: the index holds
-- only those two lanes, so the sync calls of the call path, nearly every row, write nothing to it.
DROP INDEX batch_chunks_ended;
CREATE INDEX batch_chunks_samples ON batch_chunks (project, vendor, vendor_model, lane, ended_at DESC)
  WHERE state IN ('ended', 'failed');
CREATE INDEX calls_project_lane_time ON calls (project, lane, started_at DESC) WHERE lane IN ('batch', 'flex');
