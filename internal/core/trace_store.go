// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"time"
)

// TraceStore is the agent-trace part of core.Store. *store.PG implements it in
// internal/store/observability_trace*.go; each method answers store.ErrNotBuilt until its task lands.
// Every method pins project in its predicate.
type TraceStore interface {
	// PutSpans stores spans, skipping one whose (project, trace id, span id) is stored (ON CONFLICT DO NOTHING),
	// and answers how many it stored. Task 41. It decides capture off again under each trace's lock, so two requests
	// of one trace never miss each other's capture off: a trace is capture off when it is recorded so or one of spans
	// has capture off. A span of such a trace that came with capture on goes through filter (nil keeps none of the
	// fields an app can write free text into) and is stored with capture off and no text, and its text is deleted. A
	// trace it turns capture off is recorded, pending, with the spans; then what that trace stored before goes through
	// capture off as ApplyCaptureOff gives it, in small transactions for at most a second and while ctx lasts. A
	// cleanup that runs out of time stays pending for PendingCaptureOff, and PutSpans still answers the spans stored.
	PutSpans(ctx context.Context, spans []SpanRecord, filter func(*SpanRecord)) (inserted int, err error)
	// TraceSpans answers the stored spans of one trace. Task 41.
	TraceSpans(ctx context.Context, project, traceID string) ([]SpanRecord, error)
	// SpanCounts answers the spans stored per trace id. Task 43.
	SpanCounts(ctx context.Context, project string, traceIDs []string) (map[string]int, error)
	// SensitiveSpans answers which stored spans, by (trace id, span id), are sensitive. Task 43.
	SensitiveSpans(ctx context.Context, project string, keys [][2]string) (map[[2]string]bool, error)
	// CaptureOffTraces answers which of these trace ids are recorded capture off: a span of the trace was stored with
	// capture off.
	CaptureOffTraces(ctx context.Context, project string, traceIDs []string) (map[string]bool, error)
	// ApplyCaptureOff gives what is stored of these traces, each one capture off, what a span of the trace gets when it
	// comes after capture turned off: each span stored without capture_off goes through filter, which may change its
	// name, tool, agent, trace name, tags, trace metadata, attributes, events and dropped count, and is stored back
	// with capture_off and no text. The text of those spans and of every call of the trace goes, with its search index
	// entries, and so do the trace's media, the reasons and comments of scores on it, on a session of it or on a call
	// of it, and the outputs of results on them. When a span changed, its summary loses its names, tags and metadata
	// until it is rebuilt. It runs in transactions of at most 1,000 spans and 1,000 captures, each under the trace's
	// lock, so what one did stays when a later one fails or ctx ends; the last makes the trace's record no longer
	// pending, unless a span without capture_off was stored meanwhile. A trace with nothing to change and nothing
	// pending is not written. It answers the spans it changed and
	// the captures it deleted. OTLP ingest calls it when traces are disabled, and the job observability.capture_off for
	// the pending traces: PutSpans does it otherwise.
	ApplyCaptureOff(ctx context.Context, project string, traceIDs []string, filter func(*SpanRecord)) (spans int, captures int64, err error)
	// PendingCaptureOff answers, by project, up to limit traces recorded capture off whose cleanup is pending.
	PendingCaptureOff(ctx context.Context, limit int) (map[string][]string, error)
	// ScanCaptureOff records the traces of the next limit spans stored before the record of capture-off traces
	// existed, in key order, that have capture off, and answers done when none is left to read.
	ScanCaptureOff(ctx context.Context, limit int) (done bool, err error)
	// SpanRefs answers what reading a stored span's text needs, by (trace id, span id), in one indexed read; a key
	// whose span is not stored is absent. Task 48.
	SpanRefs(ctx context.Context, project string, keys [][2]string) (map[[2]string]SpanRef, error)
	// SummarizedTraces answers which of these trace ids have a summary in traces. Task 48.
	SummarizedTraces(ctx context.Context, project string, traceIDs []string) (map[string]bool, error)
	// PutMedia stores a media item's row and sealed bytes, or answers the id of the project's copy with the same
	// SHA-256 and existed true. Task 44. A media item of a trace that is capture off is ErrInvalid: nothing is stored.
	PutMedia(ctx context.Context, m TraceMedia, sealed []byte) (id string, existed bool, err error)
	// GetMedia answers a media item of trace_media, by its UUID or its Langfuse media id, and its sealed bytes. Task 44.
	GetMedia(ctx context.Context, project, id string) (TraceMedia, []byte, error)
	// MarkMediaUploaded stores an uploaded media item's sealed bytes and its upload time. Task 44. The bytes of a media
	// item whose trace is capture off are ErrInvalid: they are not stored.
	MarkMediaUploaded(ctx context.Context, project, id string, sealed []byte, at time.Time) error
	// RefreshTraces recomputes up to limit summaries of traces_dirty, oldest marks first, and answers how many marks
	// it took. Task 45. When some of their traces could not be rebuilt its error is a *TraceRefreshError, which says
	// how many: it rebuilt the others. Any other error means it rebuilt nothing.
	RefreshTraces(ctx context.Context, limit int) (n int, err error)
	// ScanTraceSummaries reads the next limit summaries stored before root_status existed, in key order, marks
	// dirty each that has none, so RefreshTraces rebuilds it, and answers done when none is left to read. The
	// rebuild of a summary it marked keeps the summary whatever the project's sample rate or tracing setting is now.
	// One that cannot be rebuilt is not marked again: it keeps its empty root_status until its trace is written again
	// or the next server start, when the summaries are read once more from the first key.
	ScanTraceSummaries(ctx context.Context, limit int) (done bool, err error)
	// GetTrace answers a trace's summary from traces, or built on the spot (Stale) when it is not there yet. Task 45.
	GetTrace(ctx context.Context, project, traceID string) (*TraceSummary, error)
	// DeleteTracesBefore deletes up to batch traces that started before before, with their spans, comments and
	// media, and answers the rows deleted. Task 45.
	DeleteTracesBefore(ctx context.Context, project string, before time.Time, batch int) (int64, error)
	// DeleteCaptures deletes the captures of these ids (spans' text) and answers how many. Task 45.
	DeleteCaptures(ctx context.Context, project string, ids []string) (int64, error)
	// DeleteExpiredMedia deletes the trace_media rows that expired by now, in every project, and answers how many. Task 45.
	DeleteExpiredMedia(ctx context.Context, now time.Time) (int64, error)
	// ListTraces answers one page of trace summaries and the next page's cursor ("" on the last). Task 46.
	ListTraces(ctx context.Context, project string, f TraceFilter) ([]TraceSummary, string, error)
	// ListSessions answers one page of sessions and the next page's cursor. Task 48.
	ListSessions(ctx context.Context, project string, f ListFilter) ([]SessionSummary, string, error)
	// GetSession answers a session and its traces. Task 48.
	GetSession(ctx context.Context, project, sessionID string) (*SessionSummary, []TraceSummary, error)
	// ListUsers answers one page of users and the next page's cursor. Task 48.
	ListUsers(ctx context.Context, project string, f ListFilter) ([]UserSummary, string, error)
	// GetUser answers one user. Task 48.
	GetUser(ctx context.Context, project, userID string) (*UserSummary, error)
	// PutComment stores a comment of trace_comments with its sealed text. Task 51.
	PutComment(ctx context.Context, c TraceComment, sealed []byte) error
	// ListComments answers the comments on a trace, a span of it, or a session, each with Sealed and PostedBy set.
	// Task 51.
	ListComments(ctx context.Context, project, traceID, spanID, sessionID string) ([]TraceComment, error)
	// DeleteComment deletes the comment the key named postedBy posted, or any comment with any. Task 51.
	DeleteComment(ctx context.Context, project, id, postedBy string, any bool) error
	// DeleteTrace deletes one trace and everything of it, and writes one trace_deletion change. Task 52.
	DeleteTrace(ctx context.Context, project, traceID string, dryRun bool, a Audit) (TraceDeletion, error)
	// DeleteTraces deletes the traces f selects and everything of them, and writes one trace_deletion change. Task 52.
	DeleteTraces(ctx context.Context, project string, f TraceFilter, dryRun bool, a Audit) (TraceDeletion, error)
}

// SpanRef is what reading one stored span's text needs: its record id, which is its text's capture id, whether it
// kept text, and whether it is sensitive.
type SpanRef struct {
	ID        string
	HasText   bool
	Sensitive bool
}

// TraceRefreshError is the error of a RefreshTraces call that took its marks and could not rebuild Failed of their
// traces, while it rebuilt the others. Err is the first failure, and the error's text.
type TraceRefreshError struct {
	Failed int
	Err    error
}

func (e *TraceRefreshError) Error() string { return e.Err.Error() }
func (e *TraceRefreshError) Unwrap() error { return e.Err }
