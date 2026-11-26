-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- Batch files by job: an upload's file is found from its draft job (BatchFileByJob, a batch's input file), and
-- deleting a job sets job_id to NULL on the files naming it. The key leads with job_id so that delete uses it too.
CREATE INDEX batch_files_job ON batch_files (job_id, project) WHERE job_id IS NOT NULL;
