-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- Before any release, 1104 built a partial index of the spans stored with capture off. Building it read the whole
-- spans table while span writes waited, so it does nothing now: 1105 keeps the capture-off traces in a table of their
-- own, and drops the index where 1104 built it. The file stays so a database that applied 1104 keeps its version.
SELECT 1;
