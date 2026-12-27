-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- dashboards: the charts of a view of page "dashboard", a JSON list in the dashboard's order; '[]' on any other view.
ALTER TABLE views ADD COLUMN charts jsonb NOT NULL DEFAULT '[]';
