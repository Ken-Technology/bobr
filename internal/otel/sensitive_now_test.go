// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import (
	"context"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// staleSnaps is fakeSnaps whose every project is stale: its last reload failed.
type staleSnaps struct{ fakeSnaps }

func (staleSnaps) Stale(string) bool { return true }

// TestPrepareSensitiveNow: a call resolved as not sensitive sends no reference and no status description when
// the snapshot now holds its operation sensitive, or while the snapshot is stale. The rows given are not changed:
// every exporter of the project reads the same CallEnd.
func TestPrepareSensitiveNow(t *testing.T) {
	e, snaps, _ := newTestExporter(t, map[string]core.ExporterSpec{"local": {Endpoint: "http://127.0.0.1:1/v1/traces"}}, nil)
	snap := snaps["demo"]
	end := okEnd()
	end.Rows[0].Status, end.Rows[0].ErrorKind, end.Rows[0].ErrorMessage = "error", core.ErrServer, "the vendor said no"
	attempt := func(name string) (ref any, message string) {
		t.Helper()
		ts, snap, err := e.targets("demo", false)
		if err != nil || len(ts) != 1 {
			t.Fatalf("%s: targets %+v, %v", name, ts, err)
		}
		spans := e.prepare(context.Background(), "demo", ts[0].Spec, end, snap)
		if len(spans) != 2 {
			t.Fatalf("%s: %d spans, want 2", name, len(spans))
		}
		return attrsOf(spans[1])["gen_ai.input.messages_ref"], spans[1].Status.GetMessage()
	}

	// The check can fail: the same call, its operation not sensitive, sends both.
	if ref, message := attempt("not sensitive"); ref == nil || message != "the vendor said no" {
		t.Fatalf("not sensitive: reference %v, status message %q", ref, message)
	}

	snap.Operations = map[string]core.OperationSpec{"support.reply": {Group: "support", Sensitive: true}}
	if ref, message := attempt("sensitive now"); ref != nil || message != "" {
		t.Errorf("operation sensitive now: reference %v, status message %q", ref, message)
	}

	snap.Operations = nil
	e.d.Snapshots = staleSnaps{snaps}
	if ref, message := attempt("stale"); ref != nil || message != "" {
		t.Errorf("stale snapshot: reference %v, status message %q", ref, message)
	}
	if end.Rows[0].Sensitive {
		t.Error("prepare marked the caller's row sensitive")
	}
}
