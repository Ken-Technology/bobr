// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

const defaultTestDatabaseURL = "postgres://postgres:bobr@127.0.0.1:54329/postgres?sslmode=disable"

// wantSchema is every column after every migration as "name data_type nullable", in table order.
var wantSchema = map[string][]string{
	"schema_migrations": {
		"version integer NO", "applied_at timestamp with time zone NO",
	},
	"projects": {
		"name text NO", "created_at timestamp with time zone NO",
	},
	"api_keys": {
		"id text NO", "project text NO", "name text NO", "role text NO", "sha256 text NO", "prefix text NO",
		"created_at timestamp with time zone NO", "revoked_at timestamp with time zone YES",
		"tenant text NO", "grants text NO", // tenancy: 1100
		"last_used_at timestamp with time zone YES", // keys: 1180
		"client text NO", // keys: 1190
	},
	"secrets": {
		"project text NO", "name text NO", "ciphertext bytea NO", "updated_at timestamp with time zone NO",
	},
	"registry_objects": {
		"project text NO", "kind text NO", "name text NO", "version bigint NO", "spec jsonb NO",
		"deleted boolean NO", "updated_at timestamp with time zone NO", "updated_by text NO",
	},
	"registry_changes": {
		"id bigint NO", "project text NO", "kind text NO", "name text NO", "version bigint NO",
		"before jsonb YES", "after jsonb YES", "reason text NO", "actor text NO", "actor_kind text NO",
		"on_behalf_of text NO", "revert_of bigint YES", "created_at timestamp with time zone NO",
		"origin_at timestamp with time zone YES", "origin_by text NO",
		"change_set bigint YES", "renamed_from text NO", // change sets: 1120
	},
	"registry_change_sets": { // change sets: 1120
		"id bigint NO", "project text NO", "title text NO", "note text NO", "actor text NO", "actor_kind text NO",
		"on_behalf_of text NO", "revert_of bigint YES", "size integer NO", "created_at timestamp with time zone NO",
	},
	"registry_former_names": { // change sets: 1120
		"project text NO", "kind text NO", "former text NO", "name text NO", "renamed_at timestamp with time zone NO",
	},
	"prompt_archive": { // 0402
		"project text NO", "tenant text NO", "name text NO", "version bigint NO", "spec jsonb NO", "source text NO",
		"origin_at timestamp with time zone NO", "origin_by text NO", "meta jsonb NO", "external_id text NO",
		"imported_at timestamp with time zone NO", "imported_by text NO",
	},
	"calls": {
		"id uuid NO", "call_id uuid NO", "attempt integer NO", "project text NO",
		"started_at timestamp with time zone NO", "operation text NO", "grp text NO", "variant text NO",
		"type text NO", "model text NO", "model_version bigint NO",
		"vendor text NO", "vendor_model text NO", "status text NO",
		"error_kind text NO", "error_message text NO", "http_status integer NO",
		"finish_reason text NO", "tier smallint NO",
		"fell_back boolean NO", "stream boolean NO",
		"input_tokens bigint NO", "cache_read_tokens bigint NO",
		"cache_write_tokens bigint NO", "cache_write_long_tokens bigint NO", "reasoning_tokens bigint NO",
		"output_tokens bigint NO", "units double precision NO", "usage_raw jsonb YES",
		"vendor_cost_usd numeric YES", "cost_usd numeric NO", "cost_source text NO",
		"latency_ms bigint NO", "ttft_ms bigint NO",
		"cache_status text NO", "thinking_asked text NO", "thinking_sent text NO",
		"prompt_name text NO", "prompt_version bigint NO",
		"tenant text NO", "entity text NO", "unit_key text NO",
		"config_hash text NO", "trusted boolean NO", "source text NO",
		"external_id text YES", "sensitive boolean NO", "has_capture boolean NO",
		"cache_reason text NO", "cache_hit_of text NO",
		"saved_usd numeric NO", "cache_plan_id bigint NO",
		"budget_action text NO", "budget_name text NO",
		"lane text NO", "job_id text NO",
		"run text NO", "variant_forced boolean NO",
		"experiment text NO", "family text NO", "catalog_model text NO",
		"trace_id text NO", "parent_span_id text NO",
		"session_id text NO", "caller text NO",
		"payer text NO", "tenant_key_id text NO",
		"privacy text NO", "privacy_met boolean NO", "picked text NO",
		"unit_kind text NO", "dimensions integer NO", "schema_mode text NO",
		"thinking_caller text NO", // 0002
		"left_out text NO",        // 0005
		// adapters: 0800
		"facts jsonb NO", "units_counted boolean NO", "audio_input_tokens bigint NO", "image_input_tokens bigint NO",
		"audio_output_tokens bigint NO", "image_output_tokens bigint NO",
	},
	"captures": {
		"call_id uuid NO", "project text NO", "created_at timestamp with time zone NO",
		"expires_at timestamp with time zone NO", "request bytea NO", "response bytea NO",
		"operation text NO", // 0004
	},
	"change_webhook_cursors": { // 0003
		"project text NO", "change_id bigint NO", "tries integer NO",
		"next_at timestamp with time zone NO", "updated_at timestamp with time zone NO",
	},
	"response_cache": { // 0100
		"key bytea NO", "base_key bytea NO", "project text NO", "scope text NO",
		"operation text NO", "variant text NO", "parts bytea NO", "answer bytea NO",
		"size_bytes integer NO", "source_call_id uuid NO", "vendor text NO", "vendor_model text NO",
		"cost_usd numeric NO", "tokens bigint NO", "latency_ms bigint NO",
		"created_at timestamp with time zone NO", "expires_at timestamp with time zone NO",
		"hits bigint NO", "last_hit_at timestamp with time zone YES",
		"source_tenant text NO", // 0101
	},
	"call_prefixes": { // 0100
		"call_id uuid NO", "project text NO", "operation text NO", "variant text NO",
		"started_at timestamp with time zone NO", "prompt_bytes integer NO",
		"signature bigint NO", "affinity bigint NO",
		"breakpoints jsonb NO", "key_parts bytea NO", "marks bytea NO",
	},
	"cache_predictions": { // 0100
		"project text NO", "operation text NO", "variant text NO", "vendor text NO",
		"vendor_model text NO", "day date NO", "calls bigint NO",
		"predicted_read double precision YES", "predicted_write double precision YES", "modeled_read double precision YES",
		"achieved_read double precision YES", "achieved_write double precision YES",
		"tier text NO", "plan_id bigint NO", "calibration_id bigint NO",
		"computed_at timestamp with time zone NO",
	},
	"cache_calibrations": { // 0100
		"id bigint NO", "project text NO", "vendor text NO", "vendor_model text NO",
		"replicas integer NO", "stickiness double precision NO", "error double precision NO",
		"calls bigint NO", "window_start timestamp with time zone NO", "window_end timestamp with time zone NO",
		"computed_at timestamp with time zone NO",
	},
	"cache_plans": { // 0100
		"id bigint NO", "project text NO", "operation text NO", "variant text NO",
		"plan jsonb NO", "expected_read_share double precision NO", "saving_usd_day double precision NO",
		"levers jsonb NO", "reason text NO", "active boolean NO",
		"created_at timestamp with time zone NO", "ended_at timestamp with time zone YES", "end_reason text NO",
	},
	"cache_alerts": { // 0100
		"id bigint NO", "project text NO", "type text NO", "operation text NO",
		"variant text NO", "day date NO", "body jsonb NO",
		"created_at timestamp with time zone NO", "delivered jsonb NO",
		"vendor text NO", // 0102
	},

	// budgets: 0300
	"budget_defs": {
		"project text NO", "budget text NO", "def_hash text NO",
		"created_at timestamp with time zone NO", "counted_at timestamp with time zone YES",
	},
	"budget_spend": {
		"project text NO", "budget text NO", "def_hash text NO", "window_start timestamp with time zone NO",
		"bucket text NO", "spent numeric NO", "updated_at timestamp with time zone NO",
	},
	"budget_leases": {
		"project text NO", "budget text NO", "def_hash text NO", "window_start timestamp with time zone NO",
		"bucket text NO", "node text NO", "amount numeric NO", "unused numeric NO", "in_flight integer NO",
		"expires_at timestamp with time zone NO",
	},
	"budget_alerts": {
		"id bigint NO", "project text NO", "budget text NO", "def_hash text NO", "bucket text NO",
		"window_start timestamp with time zone NO", "kind text NO", "threshold double precision NO", "payload jsonb NO",
		"fired_at timestamp with time zone NO", "delivered_at timestamp with time zone YES", "delivery_error text NO",
	},
	"budget_nodes": {
		"id text NO", "started_at timestamp with time zone NO", "last_seen timestamp with time zone NO", "version text NO",
	},
	"vendor_capacity": {
		"credential text NO", "vendor_model text NO", "node text NO", "project text NO", "vendor text NO",
		"concurrency double precision NO", "rpm integer NO", "tpm bigint NO", "in_flight integer NO",
		"limits_source text NO", "last_rate_limit_at timestamp with time zone YES", "updated_at timestamp with time zone NO",
	},
	"vendor_holds": {
		"project text NO", "vendor text NO", "key_id text NO", "reason text NO",
		"held_until timestamp with time zone NO", "set_at timestamp with time zone NO",
	},
	"vendor_bills": {
		"project text NO", "vendor text NO", "day date NO", "amount_usd numeric NO", "source text NO",
		"imported_at timestamp with time zone NO",
	},

	// evals: 0500
	"eval_datasets": {
		"project text NO", "name text NO", "kind text NO", "operation text NO", "rubric text NO", "description text NO",
		"created_at timestamp with time zone NO", "deleted boolean NO",
		"subject text NO", // observability: 0904
	},
	"eval_cases": {
		"project text NO", "dataset text NO", "id text NO",
		"valid_from timestamp with time zone NO", "valid_to timestamp with time zone YES",
		"split text NO", "content_mac text NO",
		"input bytea NO", "expected bytea YES", "recorded bytea YES", "meta jsonb NO",
		"trace bytea YES", // observability: 0904
	},
	"eval_runs": {
		"id uuid NO", "project text NO", "kind text NO",
		"suite text NO", "suite_version bigint NO", "specs jsonb NO",
		"dataset text NO", "dataset_as_of timestamp with time zone YES", "split text NO",
		"sample_n integer NO", "sample_seed bigint NO", "repeats integer NO",
		"fresh boolean NO", "stop_precision double precision NO",
		"candidates jsonb NO", "baseline text NO", "call_filter jsonb YES",
		"executor text NO", "status text NO", "stop_reason text NO",
		"resume_at timestamp with time zone YES", "cap_usd numeric NO", "spent_usd numeric NO",
		"owner text NO", "heartbeat_at timestamp with time zone YES",
		"parent_run uuid YES", "context jsonb NO", "summary jsonb YES",
		"created_by text NO", "created_by_kind text NO", "created_at timestamp with time zone NO",
		"finished_at timestamp with time zone YES",
		"external_id text YES", "tenant text NO",
	},
	"eval_results": {
		"id uuid NO", "run_id uuid NO", "project text NO",
		"case_id text NO", "case_valid_from timestamp with time zone YES", "call_id uuid YES", "candidate text NO", "repeat integer NO",
		"split text NO", "config_hash text NO", "status text NO", "error_kind text NO",
		"gen_call_id uuid YES", "score double precision YES", "code_score double precision YES", "state text NO", "decided_by text NO",
		"cost_usd numeric NO", "gen_cost_usd numeric NO", "latency_ms bigint NO", "reused_from uuid YES",
		"output bytea YES", "output_mac text NO", "output_expires_at timestamp with time zone YES",
		"created_at timestamp with time zone NO",
		"trace_id text YES", "session_id text YES", // observability: 0904
	},
	"eval_scores": {
		"id uuid NO", "project text NO", "result_id uuid YES", "call_id uuid YES", "run_id uuid YES",
		"name text NO", "criterion text NO", "source text NO",
		"rubric text NO", "rubric_version bigint NO",
		"judge text NO", "judge_version bigint NO", "judge_model_version bigint NO",
		"labeler text NO", "state text NO",
		"choice text NO", "codes jsonb NO", "value double precision YES", "reason bytea YES", "comment bytea YES",
		"output_mac text NO", "external_id text YES", "created_at timestamp with time zone NO",
		"trace_id text YES", "span_id text YES", "session_id text YES", // observability: 0903
	},
	"eval_label_items": {
		"id uuid NO", "project text NO", "rubric text NO", "subject_key text NO",
		"result_id uuid YES", "call_id uuid YES", "priority integer NO", "reason text NO",
		"labels_needed integer NO", "labels_done integer NO", "labelers jsonb NO",
		"locked_by text YES", "locked_until timestamp with time zone YES",
		"status text NO", "created_at timestamp with time zone NO",
		"trace_id text YES", "session_id text YES", // observability: 0904
	},
	"eval_calibrations": {
		"id uuid NO", "project text NO", "judge text NO", "judge_version bigint NO",
		"rubric_version bigint NO", "judge_model_version bigint NO", "run_id uuid YES",
		"metrics jsonb NO", "status text NO",
		"reason text NO", "created_at timestamp with time zone NO",
	},
	"test_spend_runs": {
		"project text NO", "run text NO",
		"cap_usd numeric NO", "spent_usd numeric NO", "reserved_usd numeric NO",
		"closed boolean NO", "created_at timestamp with time zone NO", "updated_at timestamp with time zone NO",
	},
	"test_spend_days": {
		"project text NO", "day date NO",
		"spent_usd numeric NO", "reserved_usd numeric NO",
		"playground_spent_usd numeric NO", "playground_reserved_usd numeric NO",
	},

	"ab_outcomes": { // 0600
		"id uuid NO", "project text NO", "name text NO", "unit_key text NO", "tenant text NO", "entity text NO",
		"call_id text NO", "value double precision NO", "occurred_at timestamp with time zone NO",
		"received_at timestamp with time zone NO", "external_id text YES",
	},
	"ab_reports": { // 0600
		"project text NO", "experiment text NO", "phase integer NO", "hour timestamp with time zone NO",
		"computed_at timestamp with time zone NO", "report jsonb NO",
	},
	"ab_replays": { // 0600
		"project text NO", "experiment text NO", "phase integer NO", "run_id text NO", "dataset text NO",
		"started_at timestamp with time zone NO",
	},
	"ab_archive_experiments": { // 0610
		"project text NO", "name text NO", "tenant text NO", "kind text NO", "title text NO", "hypothesis text NO",
		"primary_metric text NO", "arms jsonb NO", "status text NO", "decision jsonb YES",
		"started_at timestamp with time zone YES", "ended_at timestamp with time zone YES",
		"origin_at timestamp with time zone NO", "origin_by text NO", "meta jsonb NO", "external_id text NO",
		"imported_at timestamp with time zone NO", "imported_by text NO",
	},
	"ab_archive_readouts": { // 0610
		"project text NO", "experiment text NO", "at timestamp with time zone NO", "payload jsonb NO",
		"external_id text NO", "imported_at timestamp with time zone NO",
	},
	"ab_archive_assignments": { // 0610
		"project text NO", "experiment text NO", "unit_key text NO", "arm text NO", "at timestamp with time zone NO",
		"meta jsonb NO", "external_id text NO",
	},

	// catalog: 0700
	"catalog_source_state": {
		"name text NO", "etag text NO", "last_modified text NO",
		"last_run bigint NO", "last_ok_run bigint NO", "last_ok_at timestamp with time zone YES",
		"failures integer NO", "last_error text NO",
	},
	"catalog_runs": {
		"id bigint NO", "source text NO", "project text NO",
		"started_at timestamp with time zone NO", "finished_at timestamp with time zone YES",
		"status text NO", "payload_sha256 text NO", "counts jsonb NO", "error text NO",
	},
	"catalog_models": {
		"id text NO", "lab text NO", "name text NO", "family text NO",
		"release_date date YES", "knowledge_cutoff text NO", "status text NO",
		"open_weights boolean NO",
		"input_modalities ARRAY NO", "output_modalities ARRAY NO",
		"context_window integer NO", "max_input integer NO", "max_output integer NO",
		"facts jsonb NO", "source text NO",
		"first_seen_run bigint NO", "last_seen_run bigint NO", "updated_run bigint NO",
	},
	"catalog_offers": {
		"provider text NO", "provider_model text NO", "model_id text NO",
		"linked_by text NO", "price jsonb NO",
		"context_window integer NO", "max_output integer NO",
		"capabilities jsonb NO", "quantization text NO", "status text NO",
		"deprecated_at date YES", "retires_at date YES", "successor text NO", "source_url text NO",
		"fetched_at timestamp with time zone NO", "first_seen_run bigint NO", "last_seen_run bigint NO",
	},
	"catalog_history": {
		"id bigint NO", "run_id bigint NO", "subject text NO", "field text NO",
		"before jsonb YES", "after jsonb YES",
	},
	"vendor_listings": {
		"project text NO", "vendor text NO", "vendor_model text NO", "base_id text NO",
		"model_id text NO", "matched_by text NO", "facts jsonb NO",
		"first_seen timestamp with time zone NO", "last_seen timestamp with time zone NO", "missed integer NO",
		"gone_since timestamp with time zone YES", "gone_reason text NO",
	},
	"review_items": {
		"id bigint NO", "project text NO", "kind text NO", "subject text NO",
		"details jsonb NO",
		"status text NO",
		"opened_at timestamp with time zone NO", "resolved_at timestamp with time zone YES", "resolved_by text NO",
		"reason text NO",
	},
	"family_moves": {
		"id bigint NO", "project text NO", "family text NO", "change_id bigint NO",
		"from_model text NO", "to_model text NO", "to_catalog text NO",
		"trigger text NO", "template_route jsonb NO",
		"predicted jsonb NO", "measured jsonb YES", "measured_at timestamp with time zone YES", "evals jsonb NO",
		"status text NO", "created_at timestamp with time zone NO",
	},
	"notices": {
		"id bigint NO", "project text NO", "type text NO", "subject text NO",
		"text text NO", "data jsonb NO", "created_at timestamp with time zone NO",
		"delivery text NO",
		"deliveries jsonb NO", "next_attempt_at timestamp with time zone YES",
	},

	// observability: 0900
	"views": {
		"project text NO", "owner text NO", "name text NO", "page text NO", "query jsonb NO",
		"updated_at timestamp with time zone NO", "updated_by text NO",
		"charts jsonb NO", // dashboards: 1200
	},
	"alert_states": {
		"project text NO", "alert text NO", "series text NO", "state text NO",
		"since timestamp with time zone NO", "value double precision NO", "calls bigint NO",
		"last_notified_at timestamp with time zone YES",
	},
	"alert_events": {
		"id bigint NO", "project text NO", "alert text NO", "series text NO", "from_state text NO", "to_state text NO",
		"value double precision NO", "threshold double precision NO", "at timestamp with time zone NO", "channels jsonb NO",
	},
	"ingest_stats": {
		"project text NO", "day date NO", "outcome text NO", "count bigint NO",
	},
	"export_health": {
		"project text NO", "exporter text NO", "instance text NO",
		"last_success_at timestamp with time zone YES", "last_error_at timestamp with time zone YES", "last_error text NO",
		"sent bigint NO", "dropped bigint NO", "failed bigint NO", "updated_at timestamp with time zone NO",
	},
	"calls_hourly": {
		"project text NO", "hour timestamp with time zone NO",
		"operation text NO", "grp text NO", "variant text NO", "model text NO", "vendor text NO",
		"vendor_model text NO", "tier smallint NO", "status text NO", "error_kind text NO",
		"cache_status text NO", "caller text NO", "source text NO", "trusted boolean NO",
		"tagged boolean NO", "payer text NO",
		"attempts bigint NO", "ok_attempts bigint NO",
		"cost_usd numeric NO", "wasted_cost_usd numeric NO",
		"input_tokens bigint NO", "cache_read_tokens bigint NO",
		"cache_write_tokens bigint NO", "cache_write_long_tokens bigint NO",
		"reasoning_tokens bigint NO", "output_tokens bigint NO",
		"units double precision NO",
		"length_stops bigint NO", "unpriced_rows bigint NO", "unpriced_calls bigint NO",
		"drift_cost_usd numeric NO", "drift_vendor_cost_usd numeric NO",
		"first_attempts bigint NO", "last_ok bigint NO", "last_failed bigint NO",
		"fell_back_calls bigint NO",
		"latency_hist ARRAY NO", "ttft_hist ARRAY NO",
	},
	"calls_hourly_dirty": {
		"project text NO", "hour timestamp with time zone NO",
	},
	// adapters: 0800
	"call_verdicts": {
		"call_id uuid NO", "item_id text NO", "question_id text NO", "project text NO", "operation text NO",
		"vendor text NO", "vendor_model text NO", "kind text NO", "value_text text NO",
		"value_num double precision YES", "probability double precision YES", "confidence double precision YES",
		"abstained boolean NO", "probability_source text NO",
		"created_at timestamp with time zone NO", "expires_at timestamp with time zone NO",
	},
	"verdict_daily": {
		"project text NO", "operation text NO", "question_id text NO", "vendor text NO", "vendor_model text NO",
		"day date NO", "choice text NO", "kind text NO", "n bigint NO", "abstained bigint NO",
		"sum_num double precision NO", "sum_num_sq double precision NO",
	},

	// observability: 0901
	"spans": {
		"project text NO", "trace_id text NO", "span_id text NO", "id uuid NO", "parent_span_id text NO",
		"name text NO", "type text NO", "kind text NO",
		"started_at timestamp with time zone NO", "ended_at timestamp with time zone NO",
		"latency_ms bigint NO", "status text NO", "error_type text NO", "level text NO",
		"service text NO", "operation text NO", "tool text NO", "agent text NO", "model text NO",
		"call_id uuid YES", "via_gateway boolean NO", "trace_name text NO", "user_id text NO", "session_id text NO",
		"tenant text NO", "environment text NO", "release text NO", "version text NO", "tags ARRAY NO",
		"trace_metadata jsonb NO", "attributes jsonb NO", "events jsonb NO", "has_text boolean NO",
		"sensitive boolean NO", "caller text NO", "received_at timestamp with time zone NO",
		"dropped_attributes integer NO", // 1102
		"capture_off boolean NO",        // 1103
	},
	"traces": {
		"project text NO", "trace_id text NO", "name text NO", "root_span_id text NO",
		"started_at timestamp with time zone NO", "ended_at timestamp with time zone NO",
		"duration_ms bigint NO", "status text NO", "errors bigint NO", "spans bigint NO", "calls bigint NO",
		"cost_usd numeric NO", "input_tokens bigint NO", "cache_read_tokens bigint NO",
		"cache_write_tokens bigint NO", "reasoning_tokens bigint NO", "output_tokens bigint NO",
		"unpriced_calls bigint NO", "user_id text NO", "session_id text NO", "tenant text NO",
		"environment text NO", "release text NO", "tags ARRAY NO", "metadata jsonb NO",
		"operations ARRAY NO", "models ARRAY NO", "names ARRAY NO", "tools ARRAY NO", "agents ARRAY NO",
		"failed_steps ARRAY NO", "truncated boolean NO", "sensitive boolean NO",
		"updated_at timestamp with time zone NO",
		"root_status text NO", "first_failed_step text NO", // 1210
	},
	"traces_dirty": {
		"project text NO", "trace_id text NO", "marked_at timestamp with time zone NO",
	},
	"capture_off_traces": { // observability: 1105
		"project text NO", "trace_id text NO", "pending boolean NO",
	},
	"capture_off_scan": { // observability: 1105
		"project text NO", "trace_id text NO", "span_id text NO",
	},
	"traces_summary_scan": { // observability: 1220
		"project text NO", "trace_id text NO",
	},
	"trace_comments": {
		"id uuid NO", "project text NO", "trace_id text NO", "span_id text NO", "session_id text NO",
		"author text NO", "body bytea NO", "created_at timestamp with time zone NO", "posted_by text YES",
	},
	"trace_media": {
		"id uuid NO", "project text NO", "trace_id text NO", "span_id text NO", "content_type text NO",
		"size bigint NO", "sha256 text NO", "source text NO", "data bytea YES",
		"created_at timestamp with time zone NO", "uploaded_at timestamp with time zone YES",
		"expires_at timestamp with time zone NO",
	},

	// observability: 0904
	"trace_search_projects": {
		"project text NO", "started_at timestamp with time zone NO", "backfill_before timestamp with time zone YES",
	},
	"trace_text_dirty": {
		"capture_id uuid NO", "project text NO", "marked_at timestamp with time zone NO",
	},
	"trace_text_index": {
		"capture_id uuid NO", "project text NO", "trace_id text NO", "span_id text NO", "call_id uuid YES",
		"operation text NO", "tenant text NO", "expires_at timestamp with time zone NO",
		"input tsvector NO", "output tsvector NO", "indexed_at timestamp with time zone NO",
	},

	// batch: 1000
	"batch_jobs": {
		"id uuid NO", "project text NO", "operation text NO", "state text NO", "source text NO", "spec jsonb NO",
		"open boolean NO", "sensitive boolean NO", "created_by text NO", "created_by_kind text NO", "idempotency_key text NO",
		"deadline_at timestamp with time zone YES", "counts jsonb NO", "totals jsonb NO", "bytes bigint NO",
		"lease_node text NO", "lease_until timestamp with time zone YES", "next_tick_at timestamp with time zone YES",
		"cancel_reason text NO", "created_at timestamp with time zone NO", "started_at timestamp with time zone YES",
		"ended_at timestamp with time zone YES", "results_expire_at timestamp with time zone YES",
	},
	"batch_rows": {
		"job_id uuid NO", "seq bigint NO", "id uuid NO", "custom_id text NO", "state text NO", "lane text NO",
		"attempts integer NO", "attempt_log jsonb NO", "chunk_id uuid YES", "excluded ARRAY NO",
		"tenant text NO", "entity text NO", "unit text NO", "est_input_tokens integer NO", "bytes bigint NO",
		"sensitive boolean NO", "request bytea YES", "result bytea YES", "error_kind text NO", "error_message text NO",
		"cost_usd double precision NO", "updated_at timestamp with time zone NO",
		"privacy text NO", // 1021
	},
	"batch_chunks": {
		"id uuid NO", "job_id uuid NO", "project text NO", "lane text NO", "model text NO", "vendor text NO",
		"vendor_model text NO", "tier integer NO", "state text NO", "vendor_batch_id text NO", "vendor_files ARRAY NO",
		"rows integer NO", "counts jsonb NO", "est_usd double precision NO", "created_at timestamp with time zone NO",
		"submitted_at timestamp with time zone YES", "cancel_requested_at timestamp with time zone YES",
		"ended_at timestamp with time zone YES", "next_poll_at timestamp with time zone YES",
		"poll_lease_until timestamp with time zone YES", "poll_every_s integer NO", "error text NO",
	},
	"batch_events": {
		"id bigint NO", "job_id uuid NO", "at timestamp with time zone NO", "kind text NO", "chunk_id uuid YES",
		"rows integer NO", "detail jsonb YES", "node text NO",
	},
	"batch_files": {
		"id text NO", "project text NO", "created_by text NO", "created_by_kind text NO", "purpose text NO",
		"filename text NO", "bytes bigint NO", "job_id uuid YES", "created_at timestamp with time zone NO",
		"expires_at timestamp with time zone YES",
	},

	// tenancy: 1100
	"tenant_keys": {
		"id text NO", "project text NO", "tenant text NO", "vendor text NO",
		"sealed bytea YES", "hint text NO", "privacy jsonb YES", "verified text NO", "mode text NO",
		"created_at timestamp with time zone NO", "created_by text NO",
		"revoked_at timestamp with time zone YES", "revoked_by text NO",
	},
	"picks": {
		"project text NO", "operation text NO", "group_name text NO", "tenant text NO", "entity text NO",
		"model text NO", "set_at timestamp with time zone NO", "set_by text NO",
	},

	// inbox: 1140
	"inbox_items": {
		"id bigint NO", "project text NO", "key text NO", "kind text NO", "state text NO", "item jsonb NO",
		"change_ids ARRAY NO", "created_at timestamp with time zone NO", "updated_at timestamp with time zone NO",
		"resolved_by text NO",
	},
}

var wantIndexes = []string{
	"calls_call_id", "calls_experiment", "calls_external_id", "calls_job", "calls_project_operation_time",
	"calls_project_run", "calls_project_time", "calls_tenant_key", "calls_trace",
	"captures_expires", "registry_changes_object", "registry_changes_project_id",
	"captures_project_operation", // 0004
	// 0100
	"cache_alerts_project_created", "cache_calibrations_vendor", "cache_plans_history", "cache_plans_one_active",
	"call_prefixes_project_operation_started", "response_cache_base_key", "response_cache_expires",
	"response_cache_project_operation", "response_cache_project_scope",

	// budgets: 0300
	"budget_alerts_project_id", "budget_leases_node", "calls_project_tenant_time", "calls_project_vendor_time",

	// evals: 0500, 0501, 0502
	"eval_calibrations_judge", "eval_cases_live", "eval_label_items_next", "eval_results_reuse", "eval_runs_active", "eval_runs_external", "eval_runs_project",
	"eval_runs_tenant",
	"eval_scores_call", "eval_scores_external", "eval_scores_result", "eval_scores_verdict",

	"ab_outcomes_external", "ab_outcomes_name_time", "ab_outcomes_unit", "ab_replays_phase", // 0600
	"ab_archive_assignments_arm", "ab_archive_experiments_external", "ab_archive_experiments_tenant",
	"ab_archive_readouts_experiment", // 0610

	// catalog: 0700
	"catalog_history_run", "catalog_history_subject", "catalog_models_family", "catalog_models_lab", "catalog_offers_model",
	"catalog_runs_project", "catalog_runs_source", "family_moves_family", "notices_due", "notices_project", "notices_subject",
	"review_items_open", "vendor_listings_model",

	// prompts: 0400
	"registry_changes_version", "calls_prompt",
	"prompt_archive_external", "prompt_archive_names", // 0402

	// adapters: 0800
	"call_verdicts_expires", "call_verdicts_question",

	// observability: 0900
	"alert_events_alert", "calls_hourly_project_hour",

	// observability: 0901
	"spans_id", "spans_project_time", "spans_call", "traces_project_time", "traces_session", "traces_user",
	"traces_tags", "traces_tools", "traces_failed_steps", "traces_operations", "traces_models", "traces_metadata",
	"traces_dirty_marked", "trace_comments_trace", "trace_comments_session", "trace_media_sha256",
	"trace_media_trace", "trace_media_expires", "calls_session",

	// observability: 0903
	"eval_scores_trace", "eval_scores_session",

	// observability: 0904
	"trace_text_index_trace", "trace_text_index_rules", "trace_text_index_input", "trace_text_index_output",
	"traces_ended", "eval_results_trace", "eval_results_session",

	// observability: 0905
	"spans_span",

	// batch: 1000
	"batch_jobs_project", "batch_jobs_due", "batch_jobs_idempotency", "batch_rows_custom_id", "batch_rows_state", "batch_rows_chunk",
	"batch_chunks_job", "batch_chunks_active", "batch_events_job", "batch_files_project",

	// batch: 1020, which put batch_chunks_samples in place of 1000's batch_chunks_ended
	"batch_chunks_samples", "calls_project_lane_time",

	// batch: 1012
	"batch_chunks_vendor_batch",

	// tenancy: 1100
	"tenant_keys_live",

	// observability: 1105
	"capture_off_traces_pkey", "capture_off_traces_pending",

	// change sets: 1120
	"registry_change_sets_project_id", "registry_changes_change_set", "registry_former_names_name",

	// inbox: 1140
	"inbox_items_key", "inbox_items_state",
}

func TestInitSchema(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	conn := freshDatabase(ctx, t)
	files, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range files {
		sql, err := Migrations.ReadFile(m.file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.PgConn().Exec(ctx, string(sql)).ReadAll(); err != nil {
			t.Fatalf("apply %s: %v", m.file, err)
		}
	}

	rows, err := conn.Query(ctx, `
		SELECT table_name, column_name, data_type, is_nullable
		FROM information_schema.columns
		WHERE table_schema = 'public'
		ORDER BY table_name, ordinal_position`)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for rows.Next() {
		var table, column, dataType, nullable string
		if err := rows.Scan(&table, &column, &dataType, &nullable); err != nil {
			t.Fatal(err)
		}
		got[table] = append(got[table], column+" "+dataType+" "+nullable)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for table, want := range wantSchema {
		if !slices.Equal(got[table], want) {
			t.Errorf("table %s columns:\n got  %q\n want %q", table, got[table], want)
		}
	}
	for table := range got {
		if _, ok := wantSchema[table]; !ok {
			t.Errorf("unexpected table %s", table)
		}
	}

	var indexes []string
	rows, err = conn.Query(ctx, `SELECT indexname FROM pg_indexes WHERE schemaname = 'public' ORDER BY indexname`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		indexes = append(indexes, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, name := range wantIndexes {
		if !slices.Contains(indexes, name) {
			t.Errorf("index %s is missing; have %v", name, indexes)
		}
	}
}

// TestCallsTableMatchesCallRow checks that every ledger field has a column:
// "group" is stored as grp and the usage fields are flattened, the vendor's
// own usage object (raw) as usage_raw.
func TestCallsTableMatchesCallRow(t *testing.T) {
	var columns []string
	for _, c := range wantSchema["calls"] {
		columns = append(columns, strings.Fields(c)[0])
	}
	var want []string
	for _, k := range jsonKeys(core.CallRow{}) {
		switch k {
		case "group":
			want = append(want, "grp")
		case "usage":
			for _, u := range jsonKeys(core.Usage{}) {
				if u == "raw" {
					u = "usage_raw"
				}
				want = append(want, u)
			}
		default:
			want = append(want, k)
		}
	}
	slices.Sort(columns)
	slices.Sort(want)
	if !slices.Equal(columns, want) {
		t.Errorf("calls columns:\n got  %v\n want %v", columns, want)
	}
}

// The insert's placeholders come from the column list, so a new column is one entry in callColumns,
// callArgs and scanCall, and no placeholder is renumbered.
func TestInsertCallPlaceholders(t *testing.T) {
	if got := placeholders(3); got != "$1, $2, $3" {
		t.Fatalf("placeholders(3) = %q", got)
	}
	n := strings.Count(callColumns, ",") + 1
	if got := len(callArgs(core.CallRow{})); got != n {
		t.Fatalf("callArgs gives %d arguments for %d columns", got, n)
	}
	if want := fmt.Sprintf(", $%d) ON CONFLICT DO NOTHING", n); !strings.HasSuffix(insertCall, want) {
		t.Fatalf("insertCall = %q, want it to end with %q", insertCall, want)
	}
}

// jsonKeys returns the JSON names of a struct's fields.
func jsonKeys(v any) []string {
	var keys []string
	typ := reflect.TypeOf(v)
	for i := 0; i < typ.NumField(); i++ {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		keys = append(keys, name)
	}
	return keys
}

// freshDatabase creates a throwaway database on the test Postgres and drops it when the test ends.
func freshDatabase(ctx context.Context, t *testing.T) *pgx.Conn {
	t.Helper()
	url := os.Getenv("BOBR_TEST_DATABASE_URL")
	if url == "" {
		url = defaultTestDatabaseURL
	}
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		t.Fatalf("BOBR_TEST_DATABASE_URL: %v", err)
	}
	admin, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("cannot reach the test Postgres at %s:%d (start it with `make test-db`): %v", cfg.Host, cfg.Port, err)
	}
	t.Cleanup(func() { admin.Close(context.Background()) })

	var b [6]byte
	_, _ = rand.Read(b[:])
	name := "bobr_t_" + hex.EncodeToString(b[:])
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Errorf("drop %s: %v", name, err)
		}
	})

	dbCfg := cfg.Copy()
	dbCfg.Database = name
	conn, err := pgx.ConnectConfig(ctx, dbCfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(context.Background()) })
	return conn
}
