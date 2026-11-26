// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package fromcalls turns captured production calls into eval cases, with a deterministic sample.
// It is pure: it imports internal/core and the standard library only.
//
// The sampling idea, a hash of a fixed salt and the item's id ranked in byte order, is from Langfuse's
// deterministicSampling.ts (MIT), which NOTICE credits.
package fromcalls

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

const (
	keyPrefix = "bobr:from-calls:v1" // the salt of Key
	pageSize  = 500                  // the rows one ListCalls answers
)

// scanLimit is the most rows Collect reads. A variable, so a test can lower it.
var scanLimit = 100_000

// CaptureReader reads a call's captured request and response: core.ErrNotFound when none is kept.
type CaptureReader interface {
	Read(ctx context.Context, project, callID string) (request, response []byte, truncated bool, err error)
}

// Input picks the calls. Operation, Status, Tenant, Experiment, Since, Until and TraceIDs filter the
// ledger read; Variant filters the rows read.
type Input struct {
	Project, Operation, Variant, Tenant, Status, Experiment string
	Since, Until                                            time.Time
	TraceIDs                                                []string // when set, only the calls of these traces; Since and Until still bound the rows when set
	Sample                                                  int      // 0 means every call
	ExpectedRecorded                                        bool     // the recorded response is the expected answer too
}

// Funnel is how the calls read became cases.
type Funnel struct {
	Calls                int  `json:"calls"`                  // distinct calls read
	SkippedNoCapture     int  `json:"skipped_no_capture"`     // no usable capture: none kept, sensitive, expired, truncated or undecodable
	SkippedZeroRetention int  `json:"skipped_zero_retention"` // privacy zdr
	Sampled              int  `json:"sampled"`                // cases made
	Capped               bool `json:"capped"`                 // the read stopped at the scan limit

	SkippedSensitiveTraces int `json:"skipped_sensitive_traces"` // traces a trace filter matched that hold something sensitive
}

// Key is the sampling key of a call: sha256("bobr:from-calls:v1" + callID).
func Key(callID string) [32]byte {
	return sha256.Sum256([]byte(keyPrefix + callID))
}

// candidate is a call that kept a capture, with the fields of its row a case needs.
type candidate struct {
	row core.CallRow
	key [32]byte
}

// Collect reads the calls, samples them and builds the cases. With in.Sample N, it takes the N calls
// with the smallest Key; a taken call whose capture cannot be read is skipped and the next by key
// takes its place. It never logs or returns case text in an error.
func Collect(ctx context.Context, st core.Store, caps CaptureReader, in Input) ([]core.Case, Funnel, error) {
	var f Funnel
	type call struct {
		row          core.CallRow
		usable, zero bool
	}
	calls := map[string]*call{}
	read := 0
	tagged := false
	filter := core.CallFilter{Operation: in.Operation, Status: in.Status, Tenant: in.Tenant, Experiment: in.Experiment,
		Since: in.Since, Until: in.Until, Source: core.SourceGateway, Tagged: &tagged, Limit: pageSize}
	traceIDs := in.TraceIDs
	if len(traceIDs) == 0 {
		traceIDs = []string{""} // every trace
	}
	// One listing per trace, all inside the same scan limit.
	for _, traceID := range traceIDs {
		if read == scanLimit {
			f.Capped = true
			break
		}
		filter.TraceID, filter.Cursor = traceID, ""
		for {
			page, next, err := st.ListCalls(ctx, in.Project, filter)
			if err != nil {
				return nil, Funnel{}, err
			}
			if room := scanLimit - read; len(page) >= room {
				f.Capped = len(page) > room || next != ""
				page, next = page[:room], ""
			}
			read += len(page)
			for _, r := range page {
				// The filter leaves out other sources, tagged rows and other traces; this keeps a store that ignores it honest.
				if r.Source != core.SourceGateway || r.Run != "" || (in.Variant != "" && r.Variant != in.Variant) ||
					(traceID != "" && r.TraceID != traceID) {
					continue
				}
				c := calls[r.CallID]
				if c == nil {
					c = &call{row: keep(r)}
					calls[r.CallID] = c
				}
				c.zero = c.zero || zeroRetention(r.Privacy)
				if !c.usable && r.HasCapture && !r.Sensitive {
					c.row, c.usable = keep(r), true
				}
			}
			if next == "" {
				break
			}
			filter.Cursor = next
		}
	}

	f.Calls = len(calls)
	cands := make([]candidate, 0, len(calls))
	for id, c := range calls {
		switch {
		case c.zero:
			f.SkippedZeroRetention++
		case !c.usable:
			f.SkippedNoCapture++
		default:
			cands = append(cands, candidate{row: c.row, key: Key(id)})
		}
	}
	slices.SortFunc(cands, func(a, b candidate) int { return bytes.Compare(a.key[:], b.key[:]) })

	cases := []core.Case{}
	for _, c := range cands {
		if in.Sample > 0 && len(cases) == in.Sample {
			break
		}
		req, resp, truncated, err := caps.Read(ctx, in.Project, c.row.CallID)
		if err != nil && !errors.Is(err, core.ErrNotFound) {
			return nil, Funnel{}, fmt.Errorf("read the capture of call %s: %w", c.row.CallID, err)
		}
		if err != nil || truncated {
			f.SkippedNoCapture++
			continue
		}
		cs, err := CaseFrom(c.row, req, resp)
		if err != nil {
			f.SkippedNoCapture++
			continue
		}
		if in.ExpectedRecorded {
			// A Response always marshals; CaseFrom just decoded this one.
			cs.Expected, _ = json.Marshal(cs.Recorded)
		}
		cases = append(cases, cs)
	}
	f.Sampled = len(cases)
	return cases, f, nil
}

// zeroRetention reports whether a row's privacy requirement, such as "zdr, region=eu", asks for zero retention.
func zeroRetention(privacy string) bool {
	need, _ := core.ParsePrivacy(privacy)
	return need != nil && need.ZDR
}

// keep is the part of a row a case needs, so a scan of many rows holds little.
func keep(r core.CallRow) core.CallRow {
	return core.CallRow{CallID: r.CallID, Tenant: r.Tenant, Entity: r.Entity, UnitKey: r.UnitKey}
}

// CaseFrom builds the case of one captured call with no expected answer: its id and meta.call_id
// the call id, its input the captured request with the transport and cache fields cleared, its
// recorded output the captured response, and the row's tenant, entity and unit key. Its errors name
// the call id only.
func CaseFrom(row core.CallRow, request, response []byte) (core.Case, error) {
	var req core.Request
	if err := json.Unmarshal(request, &req); err != nil {
		return core.Case{}, fmt.Errorf("call %s: the captured request is not a request", row.CallID)
	}
	if len(req.Messages) == 0 {
		return core.Case{}, fmt.Errorf("call %s: the captured request has no messages", row.CallID)
	}
	var resp core.Response
	if err := json.Unmarshal(response, &resp); err != nil {
		return core.Case{}, fmt.Errorf("call %s: the captured response is not a response", row.CallID)
	}
	// The rest stays as sent: registry settings win over the request's own when a candidate sets them.
	req.Stream, req.PromptCacheKey, req.SessionID, req.Format, req.Extra = false, "", "", "", nil
	return core.Case{
		ID:       row.CallID,
		Input:    req,
		Recorded: &resp,
		Meta:     core.CaseMeta{Tenant: row.Tenant, Entity: row.Entity, Unit: row.UnitKey, CallID: row.CallID},
	}, nil
}
