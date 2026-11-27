// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"errors"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// openStore answers a trace's spans with err, and no ledger row.
type openStore struct {
	core.Store
	err error
}

func (s openStore) TraceSpans(context.Context, string, string) ([]core.SpanRecord, error) {
	return nil, s.err
}

func (s openStore) ListCalls(context.Context, string, core.CallFilter) ([]core.CallRow, string, error) {
	return nil, "", nil
}

// A trace item whose transcript is not found is gone; any other error is answered as it is, so the item is not
// expired for a passing failure.
func TestOpenTraceErrors(t *testing.T) {
	item := &core.LabelItem{TraceID: "0af7651916cd43dd8448eb211c80319c"}
	gone := &Service{store: openStore{err: core.Errorf(core.ErrNotFound, "no spans")}}
	if _, err := gone.openTrace(context.Background(), "demo", item); !errors.Is(err, errTextGone) {
		t.Fatalf("not found: %v, want the text gone", err)
	}
	down := errors.New("the database is restarting")
	failing := &Service{store: openStore{err: down}}
	if _, err := failing.openTrace(context.Background(), "demo", item); !errors.Is(err, down) || errors.Is(err, errTextGone) {
		t.Fatalf("a store error: %v, want it answered as it is", err)
	}
}
