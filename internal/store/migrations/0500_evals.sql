-- Copyright 2026 The bobr Authors
-- SPDX-License-Identifier: Apache-2.0

-- The evals workstream's tables. Text columns that can hold customer text are bytea, sealed with the box of purpose evals; fingerprints are keyed HMACs.

CREATE TABLE eval_datasets (
  project text NOT NULL REFERENCES projects(name), name text NOT NULL,
  kind text NOT NULL CHECK (kind IN ('cases','labels')), operation text NOT NULL DEFAULT '', rubric text NOT NULL DEFAULT '',
  description text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), deleted boolean NOT NULL DEFAULT false,
  PRIMARY KEY (project, name));
CREATE TABLE eval_cases (
  project text NOT NULL, dataset text NOT NULL, id text NOT NULL,
  valid_from timestamptz NOT NULL, valid_to timestamptz,
  split text NOT NULL CHECK (split IN ('dev','holdout')), content_mac text NOT NULL,
  input bytea NOT NULL, expected bytea, recorded bytea, meta jsonb NOT NULL DEFAULT '{}',
  PRIMARY KEY (project, dataset, id, valid_from));
CREATE INDEX eval_cases_live ON eval_cases (project, dataset, id) WHERE valid_to IS NULL;
CREATE TABLE eval_runs (
  id uuid PRIMARY KEY, project text NOT NULL REFERENCES projects(name),
  kind text NOT NULL CHECK (kind IN ('run','calibration','backfill','online','rescore','import')),
  suite text NOT NULL DEFAULT '', suite_version bigint NOT NULL DEFAULT 0, specs jsonb NOT NULL,
  dataset text NOT NULL DEFAULT '', dataset_as_of timestamptz, split text NOT NULL DEFAULT 'all',
  sample_n integer NOT NULL DEFAULT 0, sample_seed bigint NOT NULL DEFAULT 0, repeats integer NOT NULL DEFAULT 1,
  fresh boolean NOT NULL DEFAULT false, stop_precision double precision NOT NULL DEFAULT 0,
  candidates jsonb NOT NULL, baseline text NOT NULL DEFAULT '', call_filter jsonb,
  executor text NOT NULL CHECK (executor IN ('server','client')),
  status text NOT NULL CHECK (status IN ('running','paused','done','stopped','failed')), stop_reason text NOT NULL DEFAULT '',
  resume_at timestamptz, cap_usd numeric(18,9) NOT NULL, spent_usd numeric(18,9) NOT NULL DEFAULT 0,
  owner text NOT NULL DEFAULT '', heartbeat_at timestamptz,
  parent_run uuid REFERENCES eval_runs(id), context jsonb NOT NULL DEFAULT '{}', summary jsonb,
  created_by text NOT NULL, created_by_kind text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), finished_at timestamptz);
CREATE INDEX eval_runs_project ON eval_runs (project, created_at DESC);
CREATE INDEX eval_runs_active ON eval_runs (status, heartbeat_at) WHERE status IN ('running','paused');
CREATE TABLE eval_results (
  id uuid PRIMARY KEY, run_id uuid NOT NULL REFERENCES eval_runs(id), project text NOT NULL,
  case_id text NOT NULL, case_valid_from timestamptz, call_id uuid, candidate text NOT NULL, repeat integer NOT NULL DEFAULT 0,
  split text NOT NULL, config_hash text NOT NULL DEFAULT '',
  status text NOT NULL CHECK (status IN ('ok','error','reused','skipped')), error_kind text NOT NULL DEFAULT '',
  gen_call_id uuid, score double precision, code_score double precision, state text NOT NULL, decided_by text NOT NULL DEFAULT '',
  cost_usd numeric(18,9) NOT NULL DEFAULT 0, gen_cost_usd numeric(18,9) NOT NULL DEFAULT 0, latency_ms bigint NOT NULL DEFAULT 0, reused_from uuid,
  output bytea, output_mac text NOT NULL DEFAULT '', output_expires_at timestamptz, created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (run_id, case_id, candidate, repeat));
CREATE INDEX eval_results_reuse ON eval_results (project, case_id, case_valid_from, config_hash, repeat) WHERE output IS NOT NULL;
CREATE TABLE eval_scores (
  id uuid PRIMARY KEY, project text NOT NULL, result_id uuid, call_id uuid, run_id uuid,
  name text NOT NULL, criterion text NOT NULL DEFAULT '',
  source text NOT NULL CHECK (source IN ('code','judge','human','feedback','imported')),
  rubric text NOT NULL DEFAULT '', rubric_version bigint NOT NULL DEFAULT 0,
  judge text NOT NULL DEFAULT '', judge_version bigint NOT NULL DEFAULT 0, judge_model_version bigint NOT NULL DEFAULT 0,
  labeler text NOT NULL DEFAULT '', state text NOT NULL CHECK (state IN ('scored','unscored','grader_error')),
  choice text NOT NULL DEFAULT '', codes jsonb NOT NULL DEFAULT '[]', value double precision, reason bytea, comment bytea,
  output_mac text NOT NULL DEFAULT '', external_id text, created_at timestamptz NOT NULL DEFAULT now(),
  CHECK (result_id IS NOT NULL OR call_id IS NOT NULL));
CREATE UNIQUE INDEX eval_scores_external ON eval_scores (project, external_id) WHERE external_id IS NOT NULL;
CREATE INDEX eval_scores_result ON eval_scores (result_id) WHERE result_id IS NOT NULL;
CREATE INDEX eval_scores_call ON eval_scores (project, call_id) WHERE call_id IS NOT NULL;
CREATE INDEX eval_scores_verdict ON eval_scores (project, judge, judge_version, judge_model_version, output_mac) WHERE source = 'judge';
CREATE TABLE eval_label_items (
  id uuid PRIMARY KEY, project text NOT NULL, rubric text NOT NULL, subject_key text NOT NULL,
  result_id uuid, call_id uuid, priority integer NOT NULL DEFAULT 0, reason text NOT NULL,
  labels_needed integer NOT NULL DEFAULT 1, labels_done integer NOT NULL DEFAULT 0, labelers jsonb NOT NULL DEFAULT '[]',
  locked_by text, locked_until timestamptz,
  status text NOT NULL CHECK (status IN ('pending','done','skipped','expired')), created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (project, rubric, subject_key));
CREATE INDEX eval_label_items_next ON eval_label_items (project, rubric, status, priority DESC, created_at);
CREATE TABLE eval_calibrations (
  id uuid PRIMARY KEY, project text NOT NULL, judge text NOT NULL, judge_version bigint NOT NULL,
  rubric_version bigint NOT NULL, judge_model_version bigint NOT NULL, run_id uuid REFERENCES eval_runs(id),
  metrics jsonb NOT NULL, status text NOT NULL CHECK (status IN ('uncalibrated','advisory','gate')),
  reason text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX eval_calibrations_judge ON eval_calibrations (project, judge, created_at DESC);
CREATE TABLE test_spend_runs (
  project text NOT NULL REFERENCES projects(name), run text NOT NULL,
  cap_usd numeric(18,9) NOT NULL, spent_usd numeric(18,9) NOT NULL DEFAULT 0, reserved_usd numeric(18,9) NOT NULL DEFAULT 0,
  closed boolean NOT NULL DEFAULT false, created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (project, run));
CREATE TABLE test_spend_days (
  project text NOT NULL REFERENCES projects(name), day date NOT NULL,
  spent_usd numeric(18,9) NOT NULL DEFAULT 0, reserved_usd numeric(18,9) NOT NULL DEFAULT 0,
  playground_spent_usd numeric(18,9) NOT NULL DEFAULT 0, playground_reserved_usd numeric(18,9) NOT NULL DEFAULT 0,
  PRIMARY KEY (project, day));
