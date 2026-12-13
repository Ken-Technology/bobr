// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Spans: storing and reading the spans apps send. Observability task 41 fills them.

const (
	putSpansChunk  = 1000    // spans per INSERT statement of PutSpans
	maxTraceSpans  = 100_000 // spans TraceSpans answers at most
	spanColumnList = `project, trace_id, span_id, id, parent_span_id, name, type, kind, started_at, ended_at,
  latency_ms, status, error_type, level, service, operation, tool, agent, model, call_id, via_gateway,
  trace_name, user_id, session_id, tenant, environment, release, version, tags, trace_metadata,
  attributes, events, dropped_attributes, capture_off, has_text, sensitive, caller, received_at`
)

const insertSpans = `INSERT INTO spans (` + spanColumnList + `)
SELECT r.project, r.trace_id, r.span_id, r.id, r.parent_span_id, r.name, r.type, r.kind, r.started_at, r.ended_at,
  r.latency_ms, r.status, r.error_type, r.level, r.service, r.operation, r.tool, r.agent, r.model, r.call_id, r.via_gateway,
  r.trace_name, r.user_id, r.session_id, r.tenant, r.environment, r.release, r.version,
  ARRAY(SELECT jsonb_array_elements_text(r.tags)), r.trace_metadata, r.attributes, r.events, r.dropped_attributes,
  r.capture_off, r.has_text, r.sensitive, r.caller, r.received_at
FROM jsonb_to_recordset($1::jsonb) AS r(project text, trace_id text, span_id text, id uuid, parent_span_id text,
  name text, type text, kind text, started_at timestamptz, ended_at timestamptz, latency_ms bigint, status text,
  error_type text, level text, service text, operation text, tool text, agent text, model text, call_id uuid,
  via_gateway boolean, trace_name text, user_id text, session_id text, tenant text, environment text,
  release text, version text, tags jsonb, trace_metadata jsonb, attributes jsonb, events jsonb,
  dropped_attributes integer, capture_off boolean, has_text boolean, sensitive boolean, caller text,
  received_at timestamptz)
ON CONFLICT DO NOTHING`

// spanRow is one span as insertSpans reads it: core.SpanRecord field for field (so a field added there fails
// to compile here), with every key written: nil lists and maps become [] and {}, so no NOT NULL column gets a
// null, and an empty call id is left out, which reads as null. Times are RFC 3339 with nanoseconds.
type spanRow struct {
	ID            string            `json:"id"`
	Project       string            `json:"project"`
	TraceID       string            `json:"trace_id"`
	SpanID        string            `json:"span_id"`
	ParentSpanID  string            `json:"parent_span_id"`
	Name          string            `json:"name"`
	Type          string            `json:"type"`
	Kind          string            `json:"kind"`
	StartedAt     time.Time         `json:"started_at"`
	EndedAt       time.Time         `json:"ended_at"`
	LatencyMS     int64             `json:"latency_ms"`
	Status        string            `json:"status"`
	ErrorType     string            `json:"error_type"`
	Level         string            `json:"level"`
	Service       string            `json:"service"`
	Operation     string            `json:"operation"`
	Tool          string            `json:"tool"`
	Agent         string            `json:"agent"`
	Model         string            `json:"model"`
	CallID        string            `json:"call_id,omitempty"`
	ViaGateway    bool              `json:"via_gateway"`
	TraceName     string            `json:"trace_name"`
	UserID        string            `json:"user_id"`
	SessionID     string            `json:"session_id"`
	Tenant        string            `json:"tenant"`
	Environment   string            `json:"environment"`
	Release       string            `json:"release"`
	Version       string            `json:"version"`
	Tags          []string          `json:"tags"`
	TraceMetadata map[string]string `json:"trace_metadata"`
	Attributes    map[string]string `json:"attributes"`
	Events        []core.SpanEvent  `json:"events"`
	// A count of what capture off dropped, never a name or a value.
	DroppedAttributes int `json:"dropped_attributes"`
	// Capture was off for the span's trace: its later spans are stored with capture off too.
	CaptureOff bool      `json:"capture_off"`
	HasText    bool      `json:"has_text"`
	Sensitive  bool      `json:"sensitive"`
	Caller     string    `json:"caller"`
	ReceivedAt time.Time `json:"received_at"`
}

func toSpanRow(r core.SpanRecord) spanRow {
	row := spanRow(r)
	// Postgres rounds a time to the microsecond; cut it, as pgx does for calls, so a span starts when its row does.
	us := func(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }
	row.StartedAt, row.EndedAt, row.ReceivedAt = us(r.StartedAt), us(r.EndedAt), us(r.ReceivedAt)
	if row.Tags == nil {
		row.Tags = []string{}
	}
	if row.TraceMetadata == nil {
		row.TraceMetadata = map[string]string{}
	}
	if row.Attributes == nil {
		row.Attributes = map[string]string{}
	}
	if row.Events == nil {
		row.Events = []core.SpanEvent{}
	}
	return row
}

// PutSpans stores spans, skipping one already stored, and answers how many it stored. It writes them in one
// transaction, in statements of at most 1,000 spans, in key order, so two posts of the same spans never wait
// on each other in a cycle. It decides capture off first, under each trace's lock (decideCaptureOff): a span of a
// trace that is capture off goes through filter (nil keeps no free text) and is stored with capture off and no text.
// Once the spans are stored, it cleans what each trace it turned capture off, or whose record is pending, stored
// before (finishCaptureOff), for at most a second (captureOffRequestBudget) and while ctx lasts: a cleanup that runs
// out of time stays pending for the job observability.capture_off, and the spans stay stored either way.
func (s *PG) PutSpans(ctx context.Context, spans []core.SpanRecord, filter func(*core.SpanRecord)) (int, error) {
	if len(spans) == 0 {
		return 0, nil
	}
	if filter == nil {
		filter = keepNoFreeText
	}
	sorted := slices.Clone(spans)
	slices.SortStableFunc(sorted, func(a, b core.SpanRecord) int {
		return cmp.Or(strings.Compare(a.Project, b.Project), strings.Compare(a.TraceID, b.TraceID), strings.Compare(a.SpanID, b.SpanID))
	})
	inserted := 0
	var clean map[string][]string // by project, the traces whose cleanup runs once the spans are stored
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		var err error
		if clean, err = decideCaptureOff(ctx, tx, sorted, filter); err != nil {
			return err
		}
		for chunk := range slices.Chunk(sorted, putSpansChunk) {
			rows := make([]spanRow, len(chunk))
			for i, r := range chunk {
				rows[i] = toSpanRow(r)
			}
			body, err := json.Marshal(rows)
			if err != nil {
				return err
			}
			tag, err := tx.Exec(ctx, insertSpans, string(body))
			if err != nil {
				return err
			}
			inserted += int(tag.RowsAffected())
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	cleanCtx, cancel := context.WithTimeout(ctx, captureOffRequestBudget)
	defer cancel()
	for _, p := range slices.Sorted(maps.Keys(clean)) {
		for _, t := range clean[p] {
			if _, _, err := s.finishCaptureOff(cleanCtx, p, t, filter); err != nil {
				return inserted, nil // the budget or ctx ended, or a batch failed: the trace stays pending for the job
			}
		}
	}
	return inserted, nil
}

// captureOffRequestBudget is the most time PutSpans spends cleaning once its spans are stored, whatever time its
// request has left: the job observability.capture_off finishes the rest within seconds. A request of a big trace
// whose cleanup is pending would otherwise spend the rest of its insert timeout cleaning before it answers, as long
// as an OpenTelemetry SDK's export timeout, and the SDK would send the stored spans again.
const captureOffRequestBudget = time.Second

// TraceSpans answers the stored spans of one trace by start time, at most 100,000.
func (s *PG) TraceSpans(ctx context.Context, project, traceID string) ([]core.SpanRecord, error) {
	return traceSpans(ctx, s.pool, project, traceID)
}

// traceSpans is TraceSpans on q: the pool, or the transaction of a write.
func traceSpans(ctx context.Context, q querier, project, traceID string) ([]core.SpanRecord, error) {
	return querySpans(ctx, q, `WHERE project = $1 AND trace_id = $2 ORDER BY started_at, span_id LIMIT `+strconv.Itoa(maxTraceSpans),
		project, traceID)
}

// querySpans reads the spans rest selects (the query's WHERE clause and what follows it) on q.
func querySpans(ctx context.Context, q querier, rest string, args ...any) ([]core.SpanRecord, error) {
	rows, err := q.Query(ctx, `SELECT `+strings.Replace(spanColumnList, "call_id", "coalesce(call_id::text, '')", 1)+`
		FROM spans `+rest, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []core.SpanRecord{}
	for rows.Next() {
		var r core.SpanRecord
		var meta, attrs, events []byte
		if err := rows.Scan(&r.Project, &r.TraceID, &r.SpanID, &r.ID, &r.ParentSpanID, &r.Name, &r.Type, &r.Kind,
			&r.StartedAt, &r.EndedAt, &r.LatencyMS, &r.Status, &r.ErrorType, &r.Level, &r.Service, &r.Operation,
			&r.Tool, &r.Agent, &r.Model, &r.CallID, &r.ViaGateway, &r.TraceName, &r.UserID, &r.SessionID, &r.Tenant,
			&r.Environment, &r.Release, &r.Version, &r.Tags, &meta, &attrs, &events, &r.DroppedAttributes, &r.CaptureOff, &r.HasText, &r.Sensitive,
			&r.Caller, &r.ReceivedAt); err != nil {
			return nil, err
		}
		for _, j := range []struct {
			raw []byte
			to  any
		}{{meta, &r.TraceMetadata}, {attrs, &r.Attributes}, {events, &r.Events}} {
			if err := json.Unmarshal(j.raw, j.to); err != nil {
				return nil, err
			}
		}
		r.StartedAt, r.EndedAt, r.ReceivedAt = r.StartedAt.UTC(), r.EndedAt.UTC(), r.ReceivedAt.UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

// SpanRefs answers the record id, has_text and sensitive of each stored span by (trace id, span id), reading
// only those three columns of those spans; a key whose span is not stored is absent.
func (s *PG) SpanRefs(ctx context.Context, project string, keys [][2]string) (map[[2]string]core.SpanRef, error) {
	out := map[[2]string]core.SpanRef{}
	if len(keys) == 0 {
		return out, nil
	}
	traces, spans := make([]string, len(keys)), make([]string, len(keys))
	for i, k := range keys {
		traces[i], spans[i] = k[0], k[1]
	}
	rows, err := s.pool.Query(ctx, `SELECT s.trace_id, s.span_id, s.id::text, s.has_text, s.sensitive FROM spans s
		JOIN unnest($2::text[], $3::text[]) AS k(trace_id, span_id) ON s.trace_id = k.trace_id AND s.span_id = k.span_id
		WHERE s.project = $1`, project, traces, spans)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k [2]string
		var r core.SpanRef
		if err := rows.Scan(&k[0], &k[1], &r.ID, &r.HasText, &r.Sensitive); err != nil {
			return nil, err
		}
		out[k] = r
	}
	return out, rows.Err()
}

// SummarizedTraces answers which of traceIDs have a summary in traces: true for each; every other id is absent.
func (s *PG) SummarizedTraces(ctx context.Context, project string, traceIDs []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(traceIDs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT trace_id FROM traces WHERE project = $1 AND trace_id = ANY($2::text[])`,
		project, traceIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}
