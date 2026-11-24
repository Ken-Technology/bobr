-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- The observability workstream's tables: saved views, alert states and events, the ingest funnel, exporter health,
-- and the hourly rollups of the ledger with the trigger that marks the hours to recompute.

-- views: saved queries. owner is '' for a shared view.
CREATE TABLE views (
  project text NOT NULL, owner text NOT NULL, name text NOT NULL, page text NOT NULL,
  query jsonb NOT NULL, updated_at timestamptz NOT NULL, updated_by text NOT NULL,
  PRIMARY KEY (project, owner, name));

-- alert_states: the state of each series of each alert. series is '' without by.
CREATE TABLE alert_states (
  project text NOT NULL, alert text NOT NULL, series text NOT NULL, state text NOT NULL,
  since timestamptz NOT NULL, value double precision NOT NULL DEFAULT 0, calls bigint NOT NULL DEFAULT 0,
  last_notified_at timestamptz,
  PRIMARY KEY (project, alert, series));

-- alert_events: every state change, with what each channel answered.
CREATE TABLE alert_events (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, project text NOT NULL, alert text NOT NULL,
  series text NOT NULL, from_state text NOT NULL, to_state text NOT NULL,
  value double precision NOT NULL DEFAULT 0, threshold double precision NOT NULL DEFAULT 0,
  at timestamptz NOT NULL, channels jsonb NOT NULL DEFAULT '{}');
CREATE INDEX alert_events_alert ON alert_events (project, alert, id DESC);

-- ingest_stats: the ingest funnel, a count per project, UTC day and outcome.
CREATE TABLE ingest_stats (
  project text NOT NULL, day date NOT NULL, outcome text NOT NULL, count bigint NOT NULL DEFAULT 0,
  PRIMARY KEY (project, day, outcome));

-- export_health: each exporter as each process sees it; counts are for the current UTC day.
CREATE TABLE export_health (
  project text NOT NULL, exporter text NOT NULL, instance text NOT NULL,
  last_success_at timestamptz, last_error_at timestamptz, last_error text NOT NULL DEFAULT '',
  sent bigint NOT NULL DEFAULT 0, dropped bigint NOT NULL DEFAULT 0, failed bigint NOT NULL DEFAULT 0,
  updated_at timestamptz NOT NULL,
  PRIMARY KEY (project, exporter, instance));

-- calls_hourly: the hourly rollup, one row per project, hour and the dimensions below. Observability task 13
-- fills it. tagged is run <> ''. attempts counts rows and ok_attempts rows with status ok. wasted_cost_usd is the
-- cost of rows whose status is not ok. length_stops counts ok rows with finish_reason length. unpriced_rows and
-- unpriced_calls count rows of cost source none with usage, and their distinct call ids. drift_cost_usd and
-- drift_vendor_cost_usd sum cost_usd and vendor_cost_usd over rows that have a vendor_cost_usd. first_attempts
-- counts rows with attempt = 1; last_ok and last_failed rows that are the last attempt of their call, by outcome;
-- fell_back_calls last attempts that are ok with attempt > 1. latency_hist and ttft_hist hold 64 counts each:
-- bucket b holds values in (1.25^(b-1), 1.25^b] ms, bucket 0 values up to 1 ms, bucket 63 is open.
CREATE TABLE calls_hourly (
  project text NOT NULL, hour timestamptz NOT NULL,
  operation text NOT NULL, grp text NOT NULL, variant text NOT NULL, model text NOT NULL, vendor text NOT NULL,
  vendor_model text NOT NULL, tier smallint NOT NULL, status text NOT NULL, error_kind text NOT NULL,
  cache_status text NOT NULL, caller text NOT NULL, source text NOT NULL, trusted boolean NOT NULL,
  tagged boolean NOT NULL, payer text NOT NULL,
  attempts bigint NOT NULL DEFAULT 0, ok_attempts bigint NOT NULL DEFAULT 0,
  cost_usd numeric(18,9) NOT NULL DEFAULT 0, wasted_cost_usd numeric(18,9) NOT NULL DEFAULT 0,
  input_tokens bigint NOT NULL DEFAULT 0, cache_read_tokens bigint NOT NULL DEFAULT 0,
  cache_write_tokens bigint NOT NULL DEFAULT 0, cache_write_long_tokens bigint NOT NULL DEFAULT 0,
  reasoning_tokens bigint NOT NULL DEFAULT 0, output_tokens bigint NOT NULL DEFAULT 0,
  units double precision NOT NULL DEFAULT 0,
  length_stops bigint NOT NULL DEFAULT 0, unpriced_rows bigint NOT NULL DEFAULT 0, unpriced_calls bigint NOT NULL DEFAULT 0,
  drift_cost_usd numeric(18,9) NOT NULL DEFAULT 0, drift_vendor_cost_usd numeric(18,9) NOT NULL DEFAULT 0,
  first_attempts bigint NOT NULL DEFAULT 0, last_ok bigint NOT NULL DEFAULT 0, last_failed bigint NOT NULL DEFAULT 0,
  fell_back_calls bigint NOT NULL DEFAULT 0,
  latency_hist bigint[] NOT NULL, ttft_hist bigint[] NOT NULL);
CREATE INDEX calls_hourly_project_hour ON calls_hourly (project, hour);

-- calls_hourly_dirty: the hours whose rollup must be recomputed.
CREATE TABLE calls_hourly_dirty (
  project text NOT NULL, hour timestamptz NOT NULL,
  PRIMARY KEY (project, hour));

-- Marks the UTC hour of every inserted ledger row dirty, once per insert statement. It may wait for another
-- insert of the same new hour and never fails: it only inserts, with ON CONFLICT DO NOTHING. It adds the
-- marks in byte order of project, then by hour, the order InsertCalls queues its rows in, so two inserts
-- never wait on each other.
CREATE FUNCTION calls_mark_hours_dirty() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  INSERT INTO calls_hourly_dirty (project, hour)
  SELECT DISTINCT project COLLATE "C", date_trunc('hour', started_at, 'UTC') AS hour FROM new_calls
  ORDER BY 1, 2
  ON CONFLICT DO NOTHING;
  RETURN NULL;
END $$;

CREATE TRIGGER calls_hours_dirty AFTER INSERT ON calls
  REFERENCING NEW TABLE AS new_calls
  FOR EACH STATEMENT EXECUTE FUNCTION calls_mark_hours_dirty();
