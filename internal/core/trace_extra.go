// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"errors"
	"time"
)

// The agent trace store's second part: the drawn agent graph, the transcript an eval reads, the full-text search
// index over span and call text, and the limits of this part. The graph and the index hold no text.

// Graph modes and edge kinds.
const (
	GraphModeAggregated = "aggregated" // one node per (type, name)
	GraphModeExpanded   = "expanded"   // one node per run of a step
	GraphEdgeCalls      = "calls"      // parent step to a step its runs started
	GraphEdgeNext       = "next"       // a step to the step that started next under the same parent run
)

// GraphModes lists the graph modes.
var GraphModes = []string{GraphModeAggregated, GraphModeExpanded}

// GraphEdgeKinds lists the graph's edge kinds.
var GraphEdgeKinds = []string{GraphEdgeCalls, GraphEdgeNext}

// TraceGraph is a trace drawn as steps and edges. It holds no text.
type TraceGraph struct {
	TraceID   string      `json:"trace_id"`
	Mode      string      `json:"mode"`
	Nodes     []GraphNode `json:"nodes"`
	Edges     []GraphEdge `json:"edges"`
	Folded    int         `json:"folded"`          // nodes folded into "other <type>" nodes
	Truncated bool        `json:"truncated"`       // the trace reached max_spans_per_trace, or a graph cap cut it
	Stale     bool        `json:"stale,omitempty"` // the trace summary was built on the spot
}

// GraphNode is one step (aggregated) or one run of a step (expanded).
type GraphNode struct {
	ID             string    `json:"id"` // "type:name" aggregated; the span id or call node id expanded
	Type           string    `json:"type"`
	Name           string    `json:"name"`
	Count          int       `json:"count"`  // runs
	Errors         int       `json:"errors"` // runs that failed
	TotalMS        int64     `json:"total_ms"`
	P95MS          int64     `json:"p95_ms"`
	CostUSD        float64   `json:"cost_usd"` // the ledger rows placed on its runs
	InputTokens    int64     `json:"input_tokens"`
	OutputTokens   int64     `json:"output_tokens"`
	SubtreeCostUSD float64   `json:"subtree_cost_usd"` // the rows under its runs; a step nested in itself counts once
	FirstStartedAt time.Time `json:"first_started_at"`
	MaxInParent    int       `json:"max_in_parent"`    // most runs under one run of its parent
	MaxInARow      int       `json:"max_in_a_row"`     // most runs in a row among its siblings
	Loop           bool      `json:"loop"`             // MaxInParent > LoopMaxInParent or MaxInARow > LoopMaxInARow
	SpanIDs        []string  `json:"span_ids"`         // the first GraphSpanIDs runs in tree order
	Folded         int       `json:"folded,omitempty"` // on an "other <type>" node: how many nodes it holds
}

// GraphEdge joins two nodes.
type GraphEdge struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Kind    string `json:"kind"` // GraphEdgeCalls or GraphEdgeNext
	Count   int    `json:"count"`
	Back    bool   `json:"back"`    // a next edge that closes a loop
	Failing bool   `json:"failing"` // a calls edge whose child runs hold a failed step
}

// TraceTranscript is a trace or a session as an eval reads it: input, final output and steps.
type TraceTranscript struct {
	TraceID      string           `json:"trace_id,omitempty"`
	SessionID    string           `json:"session_id,omitempty"`
	Name         string           `json:"name,omitempty"`
	Input        string           `json:"input"`
	Output       string           `json:"output"`
	DurationMS   int64            `json:"duration_ms"` // the trace's, or a session's first start to last end
	CostUSD      float64          `json:"cost_usd"`    // the trace's ledger cost, or the sum of a session's traces
	Steps        []TranscriptStep `json:"steps"`
	Turns        []TranscriptTurn `json:"turns,omitempty"` // a session's traces; none for a trace
	StepsDropped int              `json:"steps_dropped,omitempty"`
	Truncated    bool             `json:"truncated,omitempty"`
	Tenant       string           `json:"-"` // the trace's tenant, or a session's first trace's; a case keeps it in Meta
}

// TranscriptStep is one step below the root: a span, a call node, or a span and its one call node "through bobr".
type TranscriptStep struct {
	SpanID       string  `json:"span_id"` // the span id, or a call node's node id
	ParentSpanID string  `json:"parent_span_id,omitempty"`
	Depth        int     `json:"depth"` // the root's children are 1
	Type         string  `json:"type"`
	Name         string  `json:"name"`
	Tool         string  `json:"tool,omitempty"`
	Agent        string  `json:"agent,omitempty"`
	Model        string  `json:"model,omitempty"`
	Status       string  `json:"status"` // ok, error or unset
	ErrorType    string  `json:"error_type,omitempty"`
	LatencyMS    int64   `json:"latency_ms"`
	CostUSD      float64 `json:"cost_usd"`
	Input        string  `json:"input,omitempty"`
	Output       string  `json:"output,omitempty"`
}

// TranscriptTurn is one trace of a session.
type TranscriptTurn struct {
	TraceID   string    `json:"trace_id"`
	Input     string    `json:"input,omitempty"`
	Output    string    `json:"output,omitempty"`
	Status    string    `json:"status"`
	StartedAt time.Time `json:"started_at"`
}

// The trace list's text keys, and the sides a match names.
const (
	TextKeyText    = "text"   // either side
	TextKeyInput   = "input"  // the input side
	TextKeyOutput  = "output" // the output side
	TextSideInput  = "input"
	TextSideOutput = "output"
)

// TraceTextKeys lists the trace list's text keys.
var TraceTextKeys = []string{TextKeyText, TextKeyInput, TextKeyOutput}

// TextSides lists the sides a match names.
var TextSides = []string{TextSideInput, TextSideOutput}

// TraceTextMatch is one indexed text a positive text term matched. It never holds the text.
type TraceTextMatch struct {
	SpanID string `json:"span_id,omitempty"` // "" for a gateway call
	CallID string `json:"call_id,omitempty"` // the call id whose capture holds the text; "" for a span with no row
	Name   string `json:"name,omitempty"`    // the step's name: the span's name, or the call's operation
	Side   string `json:"side"`              // TextSideInput or TextSideOutput
}

// TextTerm is one value of one text filter. The values of one filter are alternatives (OR); filters
// are all required (AND).
type TextTerm struct {
	Side   string   `json:"side"`             // TextKeyText, TextKeyInput or TextKeyOutput
	Words  []string `json:"words"`            // the value split into words, lowercased
	Phrase bool     `json:"phrase,omitempty"` // more than one word: they must stand next to each other, in order
	Prefix bool     `json:"prefix,omitempty"` // the last word is a prefix
	Negate bool     `json:"negate,omitempty"` // the trace must have no indexed text that matches
}

// TextOwner is a capture marked for the search index, with what owns its text.
type TextOwner struct {
	CaptureID string    // the capture's key: a span's id, or a gateway call's call id
	Project   string    // the capture's project
	MarkedAt  time.Time // the first mark's time; RequeueTextDirty keeps it
	Found     bool      // a stored span, or a ledger row, owns the capture
	TraceID   string    // the owner's trace; "" for a call outside a trace, which is never indexed
	SpanID    string    // the owning span's id; "" for a gateway call
	CallID    string    // the call id whose rows hold the text; "" for a span with no row
	Operation string    // the call's operation, or the span's
	Tenant    string    // the call's tenant, or the span's
	Sensitive bool      // the span is sensitive, or a row of the call is sensitive or has privacy zdr
}

// TraceTextRow is one row of the search index: one capture's text by side, as words joined by spaces.
type TraceTextRow struct {
	CaptureID, Project, TraceID, SpanID, CallID, Operation, Tenant string
	Input, Output                                                  string
}

// Why a trace or session gives no dataset case or eval item.
const (
	SkipTraceSensitive = "trace_sensitive" // a span or row of it is sensitive
	SkipNoText         = "no_text"         // no capture of its text is kept
	SkipNotFound       = "not_found"       // no such trace or session
)

// CaptureReader reads a capture's two sides, unsealed and masked: the foundation's capture writer.
// An error wrapping ErrNotFound means none is kept (never stored, or expired).
type CaptureReader interface {
	Read(ctx context.Context, project, callID string) (request, response []byte, truncated bool, err error)
}

// ErrTextSearchSlow is a trace list with a text term that ran past TextSearchTimeout. The API answers 503.
var ErrTextSearchSlow = errors.New("search took too long: narrow the time range")

// The limits of the graph, the search index, the transcript, datasets from traces and the Langfuse reads.
const (
	GraphMaxNodes = 200  // aggregated: past it the rest fold into "other <type>" nodes
	GraphMaxRuns  = 200  // expanded: runs kept, in tree order
	GraphMaxEdges = 2000 // past it the smallest counts are dropped
	GraphSpanIDs  = 20   // span_ids per node

	LoopMaxInParent = 9 // a node above it is a loop; trace_loops' default
	LoopMaxInARow   = 4 // a node above it is a loop; trace_loops' default

	TextMaxSide       = 256 << 10        // bytes of text indexed per side of a capture
	TextIndexBatch    = 500              // captures indexed per round
	TextBackfillBatch = 1000             // backfill marks per round
	TextDeleteBatch   = 10000            // index rows deleted per round
	TextRound         = 30 * time.Second // how often the indexer runs
	TextOrphanKeep    = 10 * time.Minute // a mark whose owner is not stored yet is kept this long
	TextMaxTerms      = 5                // text filters per filter
	TextMaxValue      = 200              // characters a value
	TextMinPrefix     = 3                // characters of the last word before a *
	TextSearchTimeout = 10 * time.Second // a list with a text term past it answers ErrTextSearchSlow
	TextMaxMatches    = 20               // matches per trace in the list answer

	TranscriptMaxIO      = 32 << 10 // bytes of the input and of the output
	TranscriptMaxSide    = 4 << 10  // bytes of each step side
	TranscriptMaxSteps   = 200      // steps kept; past it the first and last are kept
	TranscriptKeepFirst  = 150      // steps kept from the start past TranscriptMaxSteps
	TranscriptKeepLast   = 50       // steps kept from the end past TranscriptMaxSteps
	TranscriptMaxText    = 64 << 10 // bytes of step text in all
	TranscriptMaxTurns   = 50       // a session's last turns
	TranscriptStepTraces = 5        // a session's last traces whose steps are kept

	FromTracesMaxIDs    = 100  // trace_ids in one from-traces call
	FromTracesMaxSample = 500  // cases one from-traces call makes
	FromTracesMaxRead   = 1000 // traces one from-traces call reads with where

	LangfuseDefaultLimit  = 50                 // a page's rows when limit is absent
	LangfuseMaxLimit      = 100                // v1 and v3 limit
	LangfuseMaxRows       = 100000             // page times limit, v1
	LangfuseV2PageMax     = 200                // v2 observations per page
	LangfuseV2MaxLimit    = 1000               // v2 limit
	LangfuseMaxIOBytes    = 1 << 20            // each side answered
	LangfuseDefaultWindow = 7 * 24 * time.Hour // a list's time range when none is given
)
