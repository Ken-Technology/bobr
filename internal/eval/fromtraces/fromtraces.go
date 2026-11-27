// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package fromtraces turns stored traces, or the sessions they belong to, into eval cases that hold their
// transcripts, with a deterministic sample like fromcalls'. It never logs or answers case text in an error.
package fromtraces

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

const keyPrefix = "bobr:from-traces:v1" // the salt of Key

// Input picks the traces or sessions a from-traces write turns into cases.
type Input struct {
	Subject      string        // core.SubjectTrace or core.SubjectSession
	TraceIDs     []string      // or Where
	Where        []core.Filter // with Since and Until
	Since, Until time.Time
	Sample       int  // 1 to core.FromTracesMaxSample
	Expected     bool // copy the output into Expected
}

// Key is the sampling key of a trace or session id: sha256("bobr:from-traces:v1" + id).
func Key(id string) [32]byte { return sha256.Sum256([]byte(keyPrefix + id)) }

// Collect answers the cases, and the traces or sessions it skipped by reason (never nil). It takes the Sample
// candidates with the smallest Key; a refused one counts its reason and the next by key takes its place.
func Collect(ctx context.Context, st core.Store, rd core.CaptureReader, project string, in Input) ([]core.Case, map[string]int, error) {
	skipped := map[string]int{}
	var sums []core.TraceSummary // the traces Where read, or nil
	ids := slices.Clone(in.TraceIDs)
	if len(ids) == 0 {
		f := core.TraceFilter{Where: in.Where, Since: in.Since, Until: in.Until, Limit: 200}
		for {
			page, next, err := st.ListTraces(ctx, project, f)
			if err != nil {
				return nil, nil, err
			}
			if sums = append(sums, page...); len(sums) >= core.FromTracesMaxRead || next == "" {
				break
			}
			f.Cursor = next
		}
		sums = sums[:min(len(sums), core.FromTracesMaxRead)]
		for _, s := range sums {
			ids = append(ids, s.TraceID)
		}
	}
	if in.Subject == core.SubjectSession {
		sessions := make([]string, 0, len(ids))
		for i, id := range ids {
			session := ""
			if sums != nil {
				session = sums[i].SessionID
			} else if s, err := st.GetTrace(ctx, project, id); err == nil {
				session = s.SessionID
			} else if !errors.Is(err, core.ErrNotFound) {
				return nil, nil, err
			}
			if session == "" {
				skipped[core.SkipNotFound]++
				continue
			}
			sessions = append(sessions, session)
		}
		ids = sessions
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	slices.SortFunc(ids, func(a, b string) int {
		ka, kb := Key(a), Key(b)
		return bytes.Compare(ka[:], kb[:])
	})

	cases := []core.Case{}
	for _, id := range ids {
		if len(cases) == in.Sample {
			break
		}
		build, caseID := traces.Transcript, "t-"+id
		if in.Subject == core.SubjectSession {
			build, caseID = traces.SessionTranscript, SessionCaseID(id)
		}
		tr, err := build(ctx, st, rd, project, id)
		if reason, ok := traces.RefusalReason(err); ok {
			skipped[reason]++
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		c := core.Case{ID: caseID, Trace: tr,
			Input:    core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: tr.Input}}}}},
			Recorded: &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: tr.Output}}}}
		first := tr.TraceID
		if in.Subject == core.SubjectSession {
			c.Meta.SessionID, first = id, tr.Turns[0].TraceID
		} else {
			c.Meta.TraceID = id
		}
		if s, err := st.GetTrace(ctx, project, first); err == nil {
			c.Meta.Tenant = s.Tenant
		}
		if in.Expected {
			c.Expected, _ = json.Marshal(c.Recorded) // a Response always marshals
		}
		cases = append(cases, c)
	}
	return cases, skipped, nil
}

// SessionCaseID is a session case's id: s-<session id> when that is a valid case id, else s- and the first 32 hex
// characters of the session id's SHA-256.
func SessionCaseID(session string) string {
	if id := "s-" + session; core.ValidName(id) {
		return id
	}
	sum := sha256.Sum256([]byte(session))
	return "s-" + hex.EncodeToString(sum[:])[:32]
}
