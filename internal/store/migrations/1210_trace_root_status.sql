-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- What a trace's list row says about its failure, as facts of its summary: root_status is ok or error, whether a step
-- at the top of the trace's tree failed itself, and first_failed_step names the step the trace failed in. A summary
-- stored before these columns reads '' for both until its trace is summarized again; the API leaves an empty one out.
ALTER TABLE traces ADD COLUMN root_status text NOT NULL DEFAULT '';
ALTER TABLE traces ADD COLUMN first_failed_step text NOT NULL DEFAULT '';
