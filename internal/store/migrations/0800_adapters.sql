-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- The adapters workstream's columns and tables: usage by modality, counted units and facts on calls, and the
-- verdicts of evaluation calls with their daily rollup.
-- Forward-only: never edit this file once released.

ALTER TABLE calls
  ADD COLUMN facts jsonb NOT NULL DEFAULT '{}',
  ADD COLUMN units_counted boolean NOT NULL DEFAULT false,
  ADD COLUMN audio_input_tokens bigint NOT NULL DEFAULT 0,
  ADD COLUMN image_input_tokens bigint NOT NULL DEFAULT 0,
  ADD COLUMN audio_output_tokens bigint NOT NULL DEFAULT 0,
  ADD COLUMN image_output_tokens bigint NOT NULL DEFAULT 0;

-- One row per (item, question) of an evaluation call's successful attempt. Ids and values only, never item text.
CREATE TABLE call_verdicts (
  call_id uuid NOT NULL,
  item_id text NOT NULL,
  question_id text NOT NULL,
  project text NOT NULL,
  operation text NOT NULL,
  vendor text NOT NULL,
  vendor_model text NOT NULL,
  kind text NOT NULL,
  value_text text NOT NULL DEFAULT '',
  value_num double precision,
  probability double precision,
  confidence double precision,
  abstained boolean NOT NULL DEFAULT false,
  probability_source text NOT NULL,
  created_at timestamptz NOT NULL,
  expires_at timestamptz NOT NULL,
  PRIMARY KEY (call_id, item_id, question_id)
);
CREATE INDEX call_verdicts_question ON call_verdicts (project, operation, question_id, created_at);
CREATE INDEX call_verdicts_expires ON call_verdicts (expires_at);

-- The daily rollup of call_verdicts, kept 400 days. day is computed in Go, in UTC.
CREATE TABLE verdict_daily (
  project text NOT NULL,
  operation text NOT NULL,
  question_id text NOT NULL,
  vendor text NOT NULL,
  vendor_model text NOT NULL,
  day date NOT NULL,
  choice text NOT NULL DEFAULT '',
  kind text NOT NULL,
  n bigint NOT NULL DEFAULT 0,
  abstained bigint NOT NULL DEFAULT 0,
  sum_num double precision NOT NULL DEFAULT 0,
  sum_num_sq double precision NOT NULL DEFAULT 0,
  PRIMARY KEY (project, operation, question_id, kind, vendor, vendor_model, day, choice)
);
