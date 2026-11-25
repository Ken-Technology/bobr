// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import (
	"context"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otel/semconv"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// applyContent puts the text attributes of the exporter's content mode on the attempt spans (spans[i+1]
// is end.Rows[i]'s). refBase is BOBR_PUBLIC_URL ("" for a path alone).
// Not built yet (task 06): every mode writes references, on the rows contentAllowed allows.
func applyContent(ctx context.Context, mode string, end core.CallEnd, spans []*tracepb.Span, refBase string, captures CaptureReader) {
	ref := strings.TrimRight(refBase, "/") + "/admin/v1/calls/" + end.CallID + "/capture"
	for i, r := range end.Rows {
		if i+1 >= len(spans) || !contentAllowed(end, r) {
			continue
		}
		a := attrs(spans[i+1].Attributes)
		a.str(semconv.GenAIInputMessagesRef, ref)
		a.str(semconv.GenAIOutputMessagesRef, ref)
		spans[i+1].Attributes = a
	}
}

// contentAllowed reports whether a row's span may carry text or a reference: the row and the call are not
// sensitive, the call's capture is on (Resolved nil counts as on), and the row has a capture.
func contentAllowed(end core.CallEnd, r core.CallRow) bool {
	return !r.Sensitive && r.HasCapture && (end.Resolved == nil || end.Resolved.CaptureOn())
}
