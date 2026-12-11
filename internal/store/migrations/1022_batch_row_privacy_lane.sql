-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- A batch row with a privacy requirement runs on sync only. An older process plans rows without reading their
-- privacy, so during an upgrade it could put such a row in a flex or batch chunk: this check makes that move fail
-- instead. NOT VALID: the rows already stored are not scanned, and every insert and update from now on is checked.
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_constraint
      WHERE conrelid = 'batch_rows'::regclass AND conname = 'batch_rows_privacy_sync_only') THEN
    ALTER TABLE batch_rows ADD CONSTRAINT batch_rows_privacy_sync_only
      CHECK (privacy = '' OR lane NOT IN ('flex', 'batch')) NOT VALID;
  END IF;
END
$$;
