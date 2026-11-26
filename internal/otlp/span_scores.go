// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Scores from spans' evaluation events. Observability task 50 fills it.

// importScores turns the evaluation events of newly stored spans into scores. written and recs are
// every span keepSpans gave PutSpans, in the same order (all with this request's ReceivedAt), and
// inserted is how many of them PutSpans stored. It adds score_imported to counts.
//
// This stub imports nothing.
func (in *Ingester) importScores(ctx context.Context, project string, written []*spanIn, recs []core.SpanRecord, inserted int, counts map[string]int64) {
}
