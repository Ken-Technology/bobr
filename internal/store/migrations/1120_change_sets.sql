-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- Change sets and former names. A change set is one bulk edit: the changes one write made together, listed as one
-- history entry and undone together. registry_changes.change_set names the set of each change; it has no foreign key
-- because the set row is always written in the same transaction, and adding a checked key to a large table would
-- scan it. renamed_from is the object's name before a change that renamed it. registry_former_names maps each former
-- name of an object to its current name, so calls, budgets and spend can follow a rename.
CREATE TABLE registry_change_sets (
  id bigserial PRIMARY KEY,
  project text NOT NULL REFERENCES projects(name),
  title text NOT NULL,
  note text NOT NULL DEFAULT '',
  actor text NOT NULL,
  actor_kind text NOT NULL,
  on_behalf_of text NOT NULL DEFAULT '',
  revert_of bigint REFERENCES registry_change_sets(id),
  size integer NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX registry_change_sets_project_id ON registry_change_sets (project, id DESC);

ALTER TABLE registry_changes ADD COLUMN change_set bigint;
ALTER TABLE registry_changes ADD COLUMN renamed_from text NOT NULL DEFAULT '';
CREATE INDEX registry_changes_change_set ON registry_changes (project, change_set, id) WHERE change_set IS NOT NULL;

CREATE TABLE registry_former_names (
  project text NOT NULL REFERENCES projects(name),
  kind text NOT NULL,
  former text NOT NULL,
  name text NOT NULL,
  renamed_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (project, kind, former));
CREATE INDEX registry_former_names_name ON registry_former_names (project, kind, name);
