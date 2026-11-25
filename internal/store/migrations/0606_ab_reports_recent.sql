-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- The report job reads each project's newest stored report every round.
CREATE INDEX ab_reports_recent ON ab_reports (project, computed_at DESC);
