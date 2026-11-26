// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otlp"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// The trace and spans the evaluation event tests post.
const (
	evalTrace = "5bf92f3577b34da6a3ce929d0e0e4736"
	evalS1    = "1000000000000001"
	evalS2    = "1000000000000002"
)

func strAttr(k, v string) string { return fmt.Sprintf(`{"key":%q,"value":{"stringValue":%q}}`, k, v) }

func numAttr(k string, v float64) string {
	return fmt.Sprintf(`{"key":%q,"value":{"doubleValue":%v}}`, k, v)
}

// evalEvent is one OTLP event named name with the given attributes.
func evalEvent(name string, attrs ...string) string {
	return `{"timeUnixNano":"1767225600500000000","name":"` + name + `","attributes":[` + strings.Join(attrs, ",") + `]}`
}

// helpful is the evaluation event of the success criteria: helpfulness 0.9, good, with an explanation.
func helpful() string {
	return evalEvent("gen_ai.evaluation.result", strAttr("gen_ai.evaluation.name", "helpfulness"),
		numAttr("gen_ai.evaluation.score.value", 0.9), strAttr("gen_ai.evaluation.score.label", "good"),
		strAttr("gen_ai.evaluation.explanation", "clear answer"))
}

// evalSpan is an internal span of evalTrace with the given attributes and events, at the fixture's time.
func evalSpan(span string, attrs []string, events ...string) string {
	return fmt.Sprintf(`{"traceId":%q,"spanId":%q,"name":"step","kind":1,"startTimeUnixNano":"1767225600000000000",`+
		`"endTimeUnixNano":"1767225601000000000","attributes":[%s],"events":[%s],"status":{}}`,
		evalTrace, span, strings.Join(attrs, ","), strings.Join(events, ","))
}

func evalExport(spans ...string) []byte {
	return []byte(`{"resourceSpans":[{"resource":{"attributes":[` + strAttr("service.name", "shop-agent") + `]},` +
		`"scopeSpans":[{"scope":{"name":"test"},"spans":[` + strings.Join(spans, ",") + `]}]}]}`)
}

// evalIngester is an ingester on the server's store with its eval keys, as wire.go builds it.
func evalIngester(srv *servertest.Server, st core.Store) (*otlp.Ingester, *fixedClock) {
	in, clk := newIngester(srv, st, otlp.Options{})
	in.SetEvalKeys(srv.Parts.EvalKeys)
	return in, clk
}

func postOK(t *testing.T, in *otlp.Ingester, srv *servertest.Server, body []byte) {
	t.Helper()
	if out := ingest(in, srv, body, true); out.Status != http.StatusOK || out.RejectedSpans != 0 {
		t.Fatalf("post: %+v", out)
	}
}

func evalScores(t *testing.T, srv *servertest.Server) []core.Score {
	t.Helper()
	scores, err := srv.Store.ListTargetScores(context.Background(), srv.Parts.EvalKeys, srv.Project, core.ScoreTarget{TraceID: evalTrace})
	if err != nil {
		t.Fatal(err)
	}
	return scores
}

func TestEvaluationEventBecomesScore(t *testing.T) {
	srv := slice(t)
	in, clk := evalIngester(srv, srv.Store)
	postOK(t, in, srv, evalExport(evalSpan(evalS1, nil, helpful())))
	got := evalScores(t, srv)
	if len(got) != 1 {
		t.Fatalf("%d scores, want 1: %+v", len(got), got)
	}
	if sc := got[0]; sc.TraceID != evalTrace || sc.SpanID != evalS1 || sc.CallID != "" || sc.Name != "helpfulness" ||
		sc.Value == nil || *sc.Value != 0.9 || sc.Choice != "good" || sc.Reason != "clear answer" ||
		sc.Source != core.ScoreSourceImported || sc.State != core.StateScored || sc.ExternalID != "otel:"+evalTrace+":"+evalS1+":0" {
		t.Fatalf("score: %+v", sc)
	}
	if got := stats(t, srv, clk.Now())["score_imported"]; got != 1 {
		t.Fatalf("score_imported %d, want 1", got)
	}
}

// A model-call span's score is on its call too, so the call's own list shows it.
func TestEvaluationEventOnModelCall(t *testing.T) {
	srv := slice(t)
	in, _ := evalIngester(srv, srv.Store)
	chat := fmt.Sprintf(`{"traceId":%q,"spanId":%q,"name":"chat","kind":3,"startTimeUnixNano":"1767225600000000000",`+
		`"endTimeUnixNano":"1767225600800000000","attributes":[%s],"events":[%s],"status":{}}`, evalTrace, evalS2,
		strings.Join([]string{strAttr("gen_ai.operation.name", "chat"), strAttr("gen_ai.provider.name", "openai"),
			strAttr("gen_ai.request.model", "small-1"), strAttr("gen_ai.response.model", "small-1"),
			`{"key":"gen_ai.usage.input_tokens","value":{"intValue":"40"}}`,
			`{"key":"gen_ai.usage.output_tokens","value":{"intValue":"12"}}`}, ","), helpful())
	postOK(t, in, srv, evalExport(chat))
	rows := otelRows(t, srv)
	if len(rows) != 1 {
		t.Fatalf("%d rows, want 1", len(rows))
	}
	got := evalScores(t, srv)
	if len(got) != 1 || got[0].CallID != rows[0].CallID || got[0].SpanID != evalS2 {
		t.Fatalf("scores %+v, want one on call %s", got, rows[0].CallID)
	}
	onCall, err := srv.Store.ListCallScores(context.Background(), srv.Parts.EvalKeys, srv.Project, rows[0].CallID)
	if err != nil || len(onCall) != 1 || onCall[0].ID != got[0].ID {
		t.Fatalf("the call's scores: %v, %+v", err, onCall)
	}
}

func TestRepeatPostAddsNoScore(t *testing.T) {
	srv := slice(t)
	in, clk := evalIngester(srv, srv.Store)
	body := evalExport(evalSpan(evalS1, nil, helpful()))
	postOK(t, in, srv, body)
	clk.set(clk.Now().Add(time.Second))
	postOK(t, in, srv, body)
	if got := evalScores(t, srv); len(got) != 1 {
		t.Fatalf("%d scores, want 1", len(got))
	}
	if got := stats(t, srv, clk.Now()); got["score_imported"] != 1 || got["span_duplicate"] != 1 {
		t.Fatalf("counts %v, want score_imported 1 and span_duplicate 1", got)
	}
}

// A post that holds a stored span and a new one imports only the new span's events.
func TestLateSpanAddsItsScore(t *testing.T) {
	srv := slice(t)
	in, clk := evalIngester(srv, srv.Store)
	postOK(t, in, srv, evalExport(evalSpan(evalS1, nil, helpful())))
	first := evalScores(t, srv)
	clk.set(clk.Now().Add(time.Second))
	late := evalEvent("gen_ai.evaluation.result", strAttr("gen_ai.evaluation.name", "correct"), numAttr("gen_ai.evaluation.score.value", 1))
	postOK(t, in, srv, evalExport(evalSpan(evalS1, nil, helpful()), evalSpan(evalS2, nil, late)))
	got := evalScores(t, srv)
	if len(got) != 2 || got[0].ID != first[0].ID || !got[0].CreatedAt.Equal(first[0].CreatedAt) || got[1].SpanID != evalS2 ||
		got[1].Name != "correct" {
		t.Fatalf("scores: %+v", got)
	}
	if got := stats(t, srv, clk.Now())["score_imported"]; got != 2 {
		t.Fatalf("score_imported %d, want 2", got)
	}
}

func TestSensitiveSpanDropsReason(t *testing.T) {
	srv := slice(t)
	in, _ := evalIngester(srv, srv.Store)
	postOK(t, in, srv, evalExport(evalSpan(evalS1, []string{`{"key":"bobr.sensitive","value":{"boolValue":true}}`}, helpful())))
	got := evalScores(t, srv)
	if len(got) != 1 || got[0].Reason != "" || got[0].Name != "helpfulness" || got[0].Value == nil {
		t.Fatalf("scores: %+v", got)
	}
	if spans := traceSpans(t, srv, evalTrace); len(spans) != 1 || !spans[0].Sensitive {
		t.Fatalf("spans: %+v", spans)
	}
}

func TestEvaluationEventsSkipped(t *testing.T) {
	srv := slice(t)
	in, clk := evalIngester(srv, srv.Store)
	result := "gen_ai.evaluation.result"
	postOK(t, in, srv, evalExport(evalSpan(evalS1, nil,
		evalEvent(result, strAttr("gen_ai.evaluation.name", "Bad Name"), numAttr("gen_ai.evaluation.score.value", 1)),
		evalEvent(result, strAttr("gen_ai.evaluation.name", "helpfulness")),
		evalEvent(result, strAttr("gen_ai.evaluation.name", "helpfulness"), strAttr("gen_ai.evaluation.score.label", "Not Good")),
		evalEvent(result, strAttr("gen_ai.evaluation.name", "helpfulness"), strAttr("gen_ai.evaluation.score.value", "NaN")),
		evalEvent("gen_ai.evaluation.other", strAttr("gen_ai.evaluation.name", "helpfulness"), numAttr("gen_ai.evaluation.score.value", 1)),
	)))
	if got := evalScores(t, srv); len(got) != 0 {
		t.Fatalf("scores: %+v", got)
	}
	if got := stats(t, srv, clk.Now()); got["score_imported"] != 0 || got["span_stored"] != 1 {
		t.Fatalf("counts %v", got)
	}
	// A value sent as a number in a string is read.
	in2, _ := evalIngester(srv, srv.Store)
	postOK(t, in2, srv, evalExport(evalSpan(evalS2, nil,
		evalEvent(result, strAttr("gen_ai.evaluation.name", "helpfulness"), strAttr("gen_ai.evaluation.score.value", " 0.5 ")))))
	if got := evalScores(t, srv); len(got) != 1 || got[0].Value == nil || *got[0].Value != 0.5 || got[0].ExternalID != "otel:"+evalTrace+":"+evalS2+":0" {
		t.Fatalf("scores: %+v", got)
	}
}

// One request imports at most 1,000 scores.
func TestImportedScoresCap(t *testing.T) {
	srv := slice(t)
	in, clk := evalIngester(srv, srv.Store)
	var spans []string
	for s := range 11 {
		events := make([]string, 91) // 11 x 91 = 1,001
		for i := range events {
			events[i] = evalEvent("gen_ai.evaluation.result", strAttr("gen_ai.evaluation.name", fmt.Sprintf("check-%d", i)),
				numAttr("gen_ai.evaluation.score.value", 1))
		}
		spans = append(spans, evalSpan(fmt.Sprintf("10000000000000%02x", s+1), nil, events...))
	}
	postOK(t, in, srv, evalExport(spans...))
	if got := evalScores(t, srv); len(got) != 1000 {
		t.Fatalf("%d scores, want 1000", len(got))
	}
	if got := stats(t, srv, clk.Now())["score_imported"]; got != 1000 {
		t.Fatalf("score_imported %d, want 1000", got)
	}
}

// Only a span's first 128 events are read.
func TestImportedEventsPerSpan(t *testing.T) {
	srv := slice(t)
	in, _ := evalIngester(srv, srv.Store)
	events := make([]string, 130)
	for i := range events {
		events[i] = evalEvent("gen_ai.evaluation.result", strAttr("gen_ai.evaluation.name", "check"), numAttr("gen_ai.evaluation.score.value", 1))
	}
	postOK(t, in, srv, evalExport(evalSpan(evalS1, nil, events...)))
	if got := evalScores(t, srv); len(got) != 128 || got[127].ExternalID != "otel:"+evalTrace+":"+evalS1+":127" {
		t.Fatalf("%d scores, want 128", len(got))
	}
}

// failScores is the server's store whose score writes fail.
type failScores struct{ core.Store }

func (failScores) UpsertCallScores(context.Context, core.EvalKeys, []core.Score) (int, error) {
	return 0, errors.New("scores are down")
}

// A score write that fails keeps the spans and the answer, and counts no score.
func TestScoreWriteFailureKeepsIngest(t *testing.T) {
	srv := slice(t)
	in, clk := evalIngester(srv, failScores{srv.Store})
	postOK(t, in, srv, evalExport(evalSpan(evalS1, nil, helpful())))
	if spans := traceSpans(t, srv, evalTrace); len(spans) != 1 {
		t.Fatalf("%d spans, want 1", len(spans))
	}
	if got := stats(t, srv, clk.Now()); got["score_imported"] != 0 || got["span_stored"] != 1 {
		t.Fatalf("counts %v", got)
	}
	if got := evalScores(t, srv); len(got) != 0 {
		t.Fatalf("scores: %+v", got)
	}
}
