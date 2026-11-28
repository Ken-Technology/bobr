-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- The operation whose call or span a capture holds the text of, "" for none. The write that marks an operation
-- sensitive deletes its captures by it, so a capture whose call row the ledger has not written yet is not left
-- behind. Captures stored before this migration keep "" and are still found through their calls.
ALTER TABLE captures ADD COLUMN operation text NOT NULL DEFAULT '';
CREATE INDEX captures_project_operation ON captures (project, operation);
