-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- A vendor batch belongs to one chunk. Recovery adopts a batch it finds at the vendor (AdoptChunk), and
-- Anthropic's lookup matches by request count alone, so it can answer a batch another chunk holds; two chunks on
-- one batch would join one chunk's answers to the other's rows. AdoptChunk refuses a held batch; this index makes
-- the second holder fail in every writer. It leads with vendor_batch_id, so AdoptChunk's lookup by id uses it.
CREATE UNIQUE INDEX batch_chunks_vendor_batch ON batch_chunks (vendor_batch_id, vendor) WHERE vendor_batch_id <> '';
