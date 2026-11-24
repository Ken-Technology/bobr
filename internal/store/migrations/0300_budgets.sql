-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- budgets: counters, leases, alerts, process nodes, learned capacity, billing holds and vendor bills.

CREATE TABLE budget_defs (
    project    text        NOT NULL REFERENCES projects(name),
    budget     text        NOT NULL,
    def_hash   text        NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    counted_at timestamptz,
    PRIMARY KEY (project, budget, def_hash)
);

CREATE TABLE budget_spend (
    project      text          NOT NULL REFERENCES projects(name),
    budget       text          NOT NULL,
    def_hash     text          NOT NULL,
    window_start timestamptz   NOT NULL,
    bucket       text          NOT NULL DEFAULT '',
    spent        numeric(24,9) NOT NULL DEFAULT 0,
    updated_at   timestamptz   NOT NULL DEFAULT now(),
    PRIMARY KEY (project, budget, def_hash, window_start, bucket)
);

CREATE TABLE budget_leases (
    project      text          NOT NULL REFERENCES projects(name),
    budget       text          NOT NULL,
    def_hash     text          NOT NULL,
    window_start timestamptz   NOT NULL,
    bucket       text          NOT NULL DEFAULT '',
    node         text          NOT NULL,
    amount       numeric(24,9) NOT NULL DEFAULT 0, -- unused lease plus tries not yet counted
    unused       numeric(24,9) NOT NULL DEFAULT 0, -- the unused part of amount
    in_flight    integer       NOT NULL DEFAULT 0,
    expires_at   timestamptz   NOT NULL,
    PRIMARY KEY (project, budget, def_hash, window_start, bucket, node)
);
CREATE INDEX budget_leases_node ON budget_leases (node);

CREATE TABLE budget_alerts (
    id             bigserial        PRIMARY KEY,
    project        text             NOT NULL REFERENCES projects(name),
    budget         text             NOT NULL DEFAULT '',
    def_hash       text             NOT NULL DEFAULT '',
    bucket         text             NOT NULL DEFAULT '',
    window_start   timestamptz      NOT NULL,
    kind           text             NOT NULL,
    threshold      double precision NOT NULL DEFAULT 0,
    payload        jsonb            NOT NULL,
    fired_at       timestamptz      NOT NULL DEFAULT now(),
    delivered_at   timestamptz,
    delivery_error text             NOT NULL DEFAULT '',
    UNIQUE (project, budget, def_hash, bucket, window_start, kind, threshold)
);
CREATE INDEX budget_alerts_project_id ON budget_alerts (project, id DESC);

CREATE TABLE budget_nodes (
    id         text        PRIMARY KEY,
    started_at timestamptz NOT NULL DEFAULT now(),
    last_seen  timestamptz NOT NULL DEFAULT now(),
    version    text        NOT NULL DEFAULT ''
);

CREATE TABLE vendor_capacity (
    credential         text             NOT NULL,
    vendor_model       text             NOT NULL,
    node               text             NOT NULL,
    project            text             NOT NULL DEFAULT '',
    vendor             text             NOT NULL DEFAULT '',
    concurrency        double precision NOT NULL DEFAULT 0,
    rpm                integer          NOT NULL DEFAULT 0,
    tpm                bigint           NOT NULL DEFAULT 0,
    in_flight          integer          NOT NULL DEFAULT 0,
    limits_source      text             NOT NULL DEFAULT '',
    last_rate_limit_at timestamptz,
    updated_at         timestamptz      NOT NULL DEFAULT now(),
    PRIMARY KEY (credential, vendor_model, node)
);

CREATE TABLE vendor_holds (
    project    text        NOT NULL REFERENCES projects(name),
    vendor     text        NOT NULL,
    key_id     text        NOT NULL DEFAULT '',
    reason     text        NOT NULL DEFAULT '',
    held_until timestamptz NOT NULL,
    set_at     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project, vendor, key_id)
);

CREATE TABLE vendor_bills (
    project     text          NOT NULL REFERENCES projects(name),
    vendor      text          NOT NULL,
    day         date          NOT NULL,
    amount_usd  numeric(18,6) NOT NULL,
    source      text          NOT NULL DEFAULT '',
    imported_at timestamptz   NOT NULL DEFAULT now(),
    PRIMARY KEY (project, vendor, day)
);

CREATE INDEX calls_project_tenant_time ON calls (project, tenant, started_at) WHERE tenant <> '';
CREATE INDEX calls_project_vendor_time ON calls (project, vendor, started_at);
