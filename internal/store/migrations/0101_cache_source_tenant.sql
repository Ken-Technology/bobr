-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- The tenant whose call wrote a response cache entry, "" for none (cache workstream). A tenant purge finds the
-- tenant's project-scope entries by it instead of through the ledger, whose row of the source call may not be
-- written yet. Entries stored before this migration take it from the ledger once.
ALTER TABLE response_cache ADD COLUMN source_tenant text NOT NULL DEFAULT '';
UPDATE response_cache r SET source_tenant = c.tenant FROM calls c
  WHERE c.call_id = r.source_call_id AND c.project = r.project AND c.tenant <> '';
