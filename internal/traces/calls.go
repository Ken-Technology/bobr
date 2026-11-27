// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// CallSpanID and AttemptSpanID are task 02's span ids, internal/otel's functions of the same names, copied: otel's
// tests import the store, which imports this package. TestSpanIDs holds the copies equal to otel's.
func CallSpanID(callID string, firstAttempt int) []byte {
	return spanID("call:" + callID + ":" + strconv.Itoa(firstAttempt))
}

func AttemptSpanID(rowID string) []byte { return spanID("attempt:" + rowID) }

func spanID(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:8]
}

// CallAttempt is one row of a call node.
type CallAttempt struct {
	SpanID      string  `json:"span_id"` // hex of AttemptSpanID(row id)
	RowID       string  `json:"row_id"`
	Tier        int     `json:"tier"`
	Vendor      string  `json:"vendor"`
	VendorModel string  `json:"vendor_model"`
	Status      string  `json:"status"`
	ErrorKind   string  `json:"error_kind"`
	LatencyMS   int64   `json:"latency_ms"`
	CostUSD     float64 `json:"cost_usd"`
}

// CallNode is one gateway call of a trace that no span names. Its fields come from the last attempt; cost and
// tokens are sums over every attempt.
type CallNode struct {
	NodeID           string        `json:"node_id"` // hex of CallSpanID(call id, first attempt)
	ParentSpanID     string        `json:"parent_span_id"`
	CallID           string        `json:"call_id"`
	Operation        string        `json:"operation"`
	Group            string        `json:"group"`
	Variant          string        `json:"variant"`
	Model            string        `json:"model"`
	Status           string        `json:"status"`
	FellBack         bool          `json:"fell_back"`
	CacheStatus      string        `json:"cache_status"`
	Prompt           string        `json:"prompt"` // name@version, "" when none
	Experiment       string        `json:"experiment"`
	Payer            string        `json:"payer"`
	Privacy          string        `json:"privacy"`
	BudgetAction     string        `json:"budget_action"`
	BudgetName       string        `json:"budget_name"`
	CostUSD          float64       `json:"cost_usd"`
	InputTokens      int64         `json:"input_tokens"`
	CacheReadTokens  int64         `json:"cache_read_tokens"`
	CacheWriteTokens int64         `json:"cache_write_tokens"` // both write lifetimes
	ReasoningTokens  int64         `json:"reasoning_tokens"`
	OutputTokens     int64         `json:"output_tokens"`
	LatencyMS        int64         `json:"latency_ms"` // the earliest start to the latest end
	TTFTMS           int64         `json:"ttft_ms"`
	StartedAt        time.Time     `json:"started_at"` // the first attempt's
	Attempts         []CallAttempt `json:"attempts"`
	Input            *string       `json:"input,omitempty"` // set by the route with text=true
	Output           *string       `json:"output,omitempty"`
	ErrorMessage     string        `json:"-"` // the last row's
	Sensitive        bool          `json:"-"` // a row of the call is sensitive
	costNanos        int64
}

// CallNodes splits a trace's rows: rows a stored span names by call_id go to that span (spanRows, keyed
// by span id); every other row joins a call node, grouped by call id and lane, a batch lane row alone.
// A node sits under the span its rows' parent_span_id names when that span is in spans, else under
// rootSpanID ("" when the trace has no span). Nodes come in order of their first start, then node id.
func CallNodes(spans []core.SpanRecord, rows []core.CallRow, rootSpanID string) (nodes []CallNode, spanRows map[string][]core.CallRow) {
	named := make(map[string]string, len(spans)) // a span's call_id, in lower case -> its span id
	stored := make(map[string]bool, len(spans))
	for _, s := range spans {
		stored[s.SpanID] = true
		if s.CallID != "" {
			named[strings.ToLower(s.CallID)] = s.SpanID
		}
	}
	type key struct{ callID, lane, batchRow string }
	groups := map[key][]core.CallRow{}
	var keys []key
	spanRows = map[string][]core.CallRow{}
	for _, r := range rows {
		if id, ok := named[strings.ToLower(r.ID)]; ok {
			spanRows[id] = append(spanRows[id], r)
			continue
		}
		k := key{callID: r.CallID, lane: cmp.Or(r.Lane, core.LaneSync)}
		if k.lane == core.LaneBatch {
			k.batchRow = r.ID
		}
		if _, seen := groups[k]; !seen {
			keys = append(keys, k)
		}
		groups[k] = append(groups[k], r)
	}
	nodes = make([]CallNode, 0, len(keys))
	for _, k := range keys {
		n := callNode(groups[k])
		if n.ParentSpanID == "" || !stored[n.ParentSpanID] {
			n.ParentSpanID = rootSpanID
		}
		nodes = append(nodes, n)
	}
	slices.SortFunc(nodes, func(a, b CallNode) int {
		return cmp.Or(a.StartedAt.Compare(b.StartedAt), strings.Compare(a.NodeID, b.NodeID))
	})
	return nodes, spanRows
}

// callNode builds one node from the rows of one call and lane; ParentSpanID is the rows' own.
func callNode(rows []core.CallRow) CallNode {
	slices.SortStableFunc(rows, func(a, b core.CallRow) int {
		return cmp.Or(cmp.Compare(a.Attempt, b.Attempt), a.StartedAt.Compare(b.StartedAt))
	})
	first, last := rows[0], rows[len(rows)-1]
	n := CallNode{NodeID: hex.EncodeToString(CallSpanID(first.CallID, first.Attempt)), CallID: first.CallID,
		Operation: last.Operation, Group: last.Group, Variant: last.Variant, Model: last.Model, Status: last.Status,
		CacheStatus: string(last.CacheStatus), Experiment: last.Experiment, Payer: last.Payer, Privacy: last.Privacy,
		BudgetAction: last.BudgetAction, BudgetName: last.BudgetName, TTFTMS: last.TTFTMS, ErrorMessage: last.ErrorMessage,
		StartedAt: first.StartedAt, Attempts: make([]CallAttempt, 0, len(rows)), costNanos: CostNanos(rows)}
	if last.PromptName != "" {
		n.Prompt = last.PromptName + "@" + strconv.FormatInt(last.PromptVersion, 10)
	}
	start, end := first.StartedAt, first.StartedAt
	for _, r := range rows {
		n.ParentSpanID = cmp.Or(n.ParentSpanID, r.ParentSpanID)
		n.FellBack, n.Sensitive = n.FellBack || r.FellBack, n.Sensitive || r.Sensitive
		u := r.Usage
		n.InputTokens += u.InputTokens
		n.CacheReadTokens += u.CacheReadTokens
		n.CacheWriteTokens += u.CacheWriteTokens + u.CacheWriteLongTokens
		n.ReasoningTokens += u.ReasoningTokens
		n.OutputTokens += u.OutputTokens
		if r.StartedAt.Before(start) {
			start = r.StartedAt
		}
		if e := r.StartedAt.Add(time.Duration(r.LatencyMS) * time.Millisecond); e.After(end) {
			end = e
		}
		n.Attempts = append(n.Attempts, CallAttempt{SpanID: hex.EncodeToString(AttemptSpanID(r.ID)), RowID: r.ID,
			Tier: r.Tier, Vendor: r.Vendor, VendorModel: r.VendorModel, Status: r.Status, ErrorKind: string(r.ErrorKind),
			LatencyMS: r.LatencyMS, CostUSD: r.CostUSD})
	}
	n.LatencyMS = end.Sub(start).Milliseconds()
	n.CostUSD = float64(n.costNanos) / 1e9
	return n
}
