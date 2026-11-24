-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- Tenancy: each tenant's own vendor keys, the models tenants and entities picked, and API keys bound to a
-- tenant or carrying grants. The gateway reads tenant_keys and picks into the snapshot, never on the call path.
-- The ledger's tenancy columns (payer, tenant_key_id, privacy, privacy_met, picked) are in 0001.

CREATE TABLE tenant_keys (
    id          text PRIMARY KEY,
    project     text NOT NULL,
    tenant      text NOT NULL,
    vendor      text NOT NULL,
    sealed      bytea,                         -- null once revoked
    hint        text NOT NULL,
    privacy     jsonb,                         -- the tenant's own claims; null for none
    verified    text NOT NULL,                 -- ok | unverified
    mode        text NOT NULL DEFAULT 'fallback', -- fallback | exclusive
    created_at  timestamptz NOT NULL DEFAULT now(),
    created_by  text NOT NULL,
    revoked_at  timestamptz,
    revoked_by  text NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX tenant_keys_live ON tenant_keys (project, tenant, vendor) WHERE revoked_at IS NULL;

CREATE TABLE picks (
    project     text NOT NULL,
    operation   text NOT NULL DEFAULT '',
    group_name  text NOT NULL DEFAULT '',
    tenant      text NOT NULL DEFAULT '',
    entity      text NOT NULL DEFAULT '',
    model       text NOT NULL,
    set_at      timestamptz NOT NULL DEFAULT now(),
    set_by      text NOT NULL,
    PRIMARY KEY (project, operation, group_name, tenant, entity)
);

ALTER TABLE api_keys ADD COLUMN tenant text NOT NULL DEFAULT '';
ALTER TABLE api_keys ADD COLUMN grants text NOT NULL DEFAULT '';  -- comma-separated, such as "tenant_keys"
