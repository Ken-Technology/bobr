-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- 0905: the Langfuse reads' lookup of a span by its id across traces (observability task 77).
CREATE INDEX spans_span ON spans (project, span_id);
