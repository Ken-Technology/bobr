-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- Where each project's change webhook delivery stands: the last change delivered, or skipped
-- because no webhook URL was set, and when to try the next one.
CREATE TABLE change_webhook_cursors (
  project text PRIMARY KEY REFERENCES projects(name),
  change_id bigint NOT NULL,
  tries integer NOT NULL DEFAULT 0,
  next_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now());
-- Existing projects start at their newest change, so an upgrade sends no old change.
INSERT INTO change_webhook_cursors (project, change_id)
SELECT p.name, coalesce((SELECT max(c.id) FROM registry_changes c WHERE c.project = p.name), 0) FROM projects p;
