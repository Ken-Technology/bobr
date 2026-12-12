// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	commonpb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/common/v1"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// With capture off, an imported evaluation keeps its name, label and value but not its explanation as the score's
// reason: a judge's explanation may quote the user. With capture on, the reason is kept.
func TestCaptureOffKeepsNoEvalExplanation(t *testing.T) {
	const explanation = "The user wrote: my card ending 4242 was charged twice, please refund"
	raw := &tracepb.Span{Events: []*tracepb.Span_Event{{Name: evalEvent, Attributes: []*commonpb.KeyValue{
		kv(evalName, str("helpfulness")), kv(evalLabel, str("poor")), kv(evalExplanation, str(explanation))}}}}
	rec := core.SpanRecord{TraceID: "5b5b5b5b5b5b5b5b5b5b5b5b5b5b5b5b", SpanID: "0000000000000001"}
	off := appendEvalScores(nil, "demo", &spanIn{raw: raw, keep: newKeepSet(nil)}, rec, true)
	if len(off) != 1 || off[0].Choice != "poor" || off[0].Reason != "" {
		t.Errorf("capture off: %+v, want the score with no reason", off)
	}
	on := appendEvalScores(nil, "demo", &spanIn{raw: raw}, rec, true)
	if len(on) != 1 || on[0].Reason != explanation {
		t.Errorf("capture on: %+v, want the score with its reason", on)
	}
}
