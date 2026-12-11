-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- A batch row's own privacy requirement, in X-Bobr-Privacy's header form; '' for none. Rows group by it, and a
-- row that carries one runs on sync only.
ALTER TABLE batch_rows ADD COLUMN privacy text NOT NULL DEFAULT '';
