// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/simple"
)

// The observability parts as the handlers read them, so api.New needs no line for them.

// spans is the span export part: simple.Spans while Parts.Spans is nil.
func (a *API) spans() core.SpanExporter {
	if a.p.Spans == nil {
		return simple.Spans{}
	}
	return a.p.Spans
}

// ingester is the OTLP ingest part: simple.Ingest while Parts.Ingest is nil.
func (a *API) ingester() core.SpanIngester {
	if a.p.Ingest == nil {
		return simple.Ingest{}
	}
	return a.p.Ingest
}
