// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The text and media of spans that have no ledger row. Observability task 44 fills it.

// keepSpanText stores the text of a span that has no ledger row as a capture under rec.ID, and its
// data URIs as media. It answers whether text was stored, and whether text was dropped because the
// span is sensitive.
//
// This stub stores no text.
func (in *Ingester) keepSpanText(ctx context.Context, snap *core.Snapshot, s *spanIn, rec *core.SpanRecord) (hasText, dropped bool) {
	return false, false
}
