// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package simple

import (
	"context"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// errSpansNotBuilt is what Spans answers until observability task 02 lands.
var errSpansNotBuilt = core.Errorf(core.ErrNotFound, "span export is not built yet")

// Spans is the span export part while none is built: it hears every call and does nothing.
type Spans struct{}

var _ core.SpanExporter = Spans{}

// CallEnded does nothing.
func (Spans) CallEnded(core.CallEnd) {}

// Test answers an error wrapping core.ErrNotFound.
func (Spans) Test(context.Context, string, string) (core.ExportTest, error) {
	return core.ExportTest{}, errSpansNotBuilt
}

// Replay answers an error wrapping core.ErrNotFound.
func (Spans) Replay(context.Context, string, core.ReplayInput) (core.ReplayResult, error) {
	return core.ReplayResult{}, errSpansNotBuilt
}

// Ingest is the OTLP ingest part while none is built: it answers 404.
type Ingest struct{}

var _ core.SpanIngester = Ingest{}

// Ingest answers 404 and takes in nothing.
func (Ingest) Ingest(context.Context, core.IngestInput) core.IngestOutput {
	return core.IngestOutput{Status: http.StatusNotFound, Message: "OTLP ingest is not built yet"}
}
