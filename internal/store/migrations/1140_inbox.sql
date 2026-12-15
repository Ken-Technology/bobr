-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- The inbox: what bobr detected upstream (a price change, a newer version, a new model, a change of limits), what it
-- applied on its own, and the derived items a person dismissed. Keyed (project, key): storing a key that has a row
-- changes nothing, so a dismissed or undone key never opens again. item is the whole item as the API answers it;
-- the columns beside it are the row's own and win over the same fields in item.
CREATE TABLE inbox_items (
  id          bigserial   PRIMARY KEY,
  project     text        NOT NULL,
  key         text        NOT NULL,
  kind        text        NOT NULL,
  state       text        NOT NULL CHECK (state IN ('open', 'auto_applied', 'applied', 'dismissed', 'undone')),
  item        jsonb       NOT NULL DEFAULT '{}',
  change_ids  bigint[]    NOT NULL DEFAULT '{}',
  created_at  timestamptz NOT NULL,
  updated_at  timestamptz NOT NULL,
  resolved_by text        NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX inbox_items_key ON inbox_items (project, key);
CREATE INDEX inbox_items_state ON inbox_items (project, state, updated_at DESC, id DESC);
