// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	commonpb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/common/v1"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// Scores from spans' evaluation events (observability task 50): each gen_ai.evaluation.result event of a
// span stored for the first time becomes a score on that span, and on its call when the span is a model
// call, with source imported. A repeat post stores no span again, so it adds no score.

// The OpenTelemetry evaluation event and its attributes.
const (
	evalEvent       = "gen_ai.evaluation.result"
	evalName        = "gen_ai.evaluation.name"
	evalValue       = "gen_ai.evaluation.score.value"
	evalLabel       = "gen_ai.evaluation.score.label"
	evalExplanation = "gen_ai.evaluation.explanation"
)

// The bounds of the import.
const (
	maxImportedScores = 1000 // scores per ingest request
	maxScoredEvents   = 128  // events read per span
	maxImportedReason = 1000 // runes of an explanation
)

// evalKeysByIngester holds each *Ingester's eval keys, as opsByIngester holds its counts: ingest.go is not
// this task's file.
var evalKeysByIngester sync.Map

// SetEvalKeys sets the keys that seal imported scores' reasons (wire.go calls it). Without them, scores are
// imported with no reason.
func (in *Ingester) SetEvalKeys(k core.EvalKeys) { evalKeysByIngester.Store(in, k) }

func (in *Ingester) evalKeys() core.EvalKeys {
	if k, ok := evalKeysByIngester.Load(in); ok {
		return k.(core.EvalKeys)
	}
	return core.EvalKeys{}
}

// importScores turns the evaluation events of newly stored spans into scores. written and recs are
// every span keepSpans gave PutSpans, in the same order (all with this request's ReceivedAt), and
// inserted is how many of them PutSpans stored. It adds score_imported to counts.
func (in *Ingester) importScores(ctx context.Context, project string, written []*spanIn, recs []core.SpanRecord, inserted int, counts map[string]int64) {
	if inserted == 0 {
		return
	}
	var cands []int // the spans with an evaluation event
	for i, s := range written {
		if hasEvalEvent(s.raw) {
			cands = append(cands, i)
		}
	}
	if len(cands) == 0 {
		return
	}
	// The spans are written, so an app that hangs up still gets their scores.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), in.o.InsertTimeout)
	defer cancel()
	if inserted < len(recs) {
		var err error
		if cands, err = in.newSpans(ctx, project, recs, cands); err != nil {
			in.log.Warn("otel ingest: scores not stored", "project", project, "scores", 0, "err", err)
			return
		}
	}
	keys := in.evalKeys()
	var scores []core.Score
	for _, i := range cands {
		scores = appendEvalScores(scores, project, written[i], recs[i], keys.Ready())
		if len(scores) >= maxImportedScores {
			scores = scores[:maxImportedScores]
			break
		}
	}
	if len(scores) == 0 {
		return
	}
	n, err := in.st.UpsertCallScores(ctx, keys, scores)
	if err != nil {
		in.log.Warn("otel ingest: scores not stored", "project", project, "scores", len(scores), "err", err)
		return
	}
	counts[core.OutcomeScoreImported] += int64(n)
}

// newSpans keeps the candidates this request stored: those whose stored received time is this request's.
func (in *Ingester) newSpans(ctx context.Context, project string, recs []core.SpanRecord, cands []int) ([]int, error) {
	stored := map[[2]string]time.Time{}
	read := map[string]bool{}
	for _, i := range cands {
		if t := recs[i].TraceID; !read[t] {
			read[t] = true
			spans, err := in.st.TraceSpans(ctx, project, t)
			if err != nil {
				return nil, err
			}
			for _, s := range spans {
				stored[[2]string{s.TraceID, s.SpanID}] = s.ReceivedAt
			}
		}
	}
	var keep []int
	for _, i := range cands {
		at, ok := stored[[2]string{recs[i].TraceID, recs[i].SpanID}]
		if ok && at.Truncate(time.Microsecond).Equal(recs[i].ReceivedAt.Truncate(time.Microsecond)) {
			keep = append(keep, i)
		}
	}
	return keep, nil
}

func hasEvalEvent(raw *tracepb.Span) bool {
	events := raw.GetEvents()
	for _, ev := range events[:min(len(events), maxScoredEvents)] {
		if ev.GetName() == evalEvent {
			return true
		}
	}
	return false
}

// appendEvalScores appends a score for each usable evaluation event among the span's first 128 events. An
// event needs a valid name and a finite value or a valid label. reasons is false when the reason cannot be
// sealed; a sensitive span keeps no reason either, nor does a span with capture off: a judge's explanation may
// quote the user.
func appendEvalScores(scores []core.Score, project string, s *spanIn, rec core.SpanRecord, reasons bool) []core.Score {
	events := s.raw.GetEvents()
	for i, ev := range events[:min(len(events), maxScoredEvents)] {
		if ev.GetName() != evalEvent {
			continue
		}
		sc := core.Score{Project: project, TraceID: rec.TraceID, SpanID: rec.SpanID, Source: core.ScoreSourceImported,
			State: core.StateScored, ExternalID: fmt.Sprintf("otel:%s:%s:%d", rec.TraceID, rec.SpanID, i)}
		if s.row != nil {
			sc.CallID = s.row.CallID
		}
		for _, kv := range ev.GetAttributes() {
			v := kv.GetValue()
			switch kv.GetKey() {
			case evalName:
				sc.Name = strings.TrimSpace(v.GetStringValue())
			case evalLabel:
				if c := strings.TrimSpace(v.GetStringValue()); core.ValidName(c) {
					sc.Choice = c
				}
			case evalValue:
				sc.Value = evalNumber(v)
			case evalExplanation:
				if reasons && !rec.Sensitive && s.keep == nil {
					sc.Reason = firstRunes(v.GetStringValue(), maxImportedReason)
				}
			}
		}
		if core.ValidName(sc.Name) && (sc.Value != nil || sc.Choice != "") {
			scores = append(scores, sc)
		}
	}
	return scores
}

// evalNumber reads a double, an int, or a string that parses as a number; nil when it is none or not finite.
func evalNumber(v *commonpb.AnyValue) *float64 {
	var f float64
	switch x := v.GetValue().(type) {
	case *commonpb.AnyValue_DoubleValue:
		f = x.DoubleValue
	case *commonpb.AnyValue_IntValue:
		f = float64(x.IntValue)
	case *commonpb.AnyValue_StringValue:
		var err error
		if f, err = strconv.ParseFloat(strings.TrimSpace(x.StringValue), 64); err != nil {
			return nil
		}
	default:
		return nil
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return nil
	}
	return &f
}

// firstRunes is s cut to its first n runes.
func firstRunes(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}
