-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- The report looks up each unit's outcomes by the unit's subject. 0600 indexes unit_key only; these index the
-- other subjects, so a unit that is a call, a tenant or an entity reads its own outcomes, not every outcome of
-- the name inside its window.
CREATE INDEX ab_outcomes_call ON ab_outcomes (project, name, call_id) WHERE call_id <> '';
CREATE INDEX ab_outcomes_tenant ON ab_outcomes (project, name, tenant) WHERE tenant <> '';
CREATE INDEX ab_outcomes_entity ON ab_outcomes (project, name, entity) WHERE entity <> '';
