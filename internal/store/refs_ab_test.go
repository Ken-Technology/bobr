// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// The operation the A/B tests run on, with variants default and concise.
const (
	abOperation = `{"group":"support","type":"chat","settings":{"model":"small-1"},"variants":[` +
		`{"name":"default","weight":50},{"name":"concise","weight":50,"settings":{"max_tokens":200}}]}`
	abRunning = `{"operation":"support.draft","primary":{"metric":"cost_per_call"},"state":"running",` +
		`"started_at":"2026-11-02T09:00:00Z"}`
	abConcluded = `{"operation":"support.draft","primary":{"metric":"cost_per_call"},"state":"concluded",` +
		`"started_at":"2026-11-02T09:00:00Z","ended_at":"2026-11-09T09:00:00Z","end_reason":"concluded","shipped":"concise"}`
)

// abStore is refsStore with operation support.draft, which has variants default and concise.
func abStore(t *testing.T) *store.PG {
	t.Helper()
	st := refsStore(t)
	abPut(t, st, core.KindOperation, "support.draft", abOperation)
	return st
}

func abWrite(kind core.Kind, name, spec string) core.PutObject {
	return core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec), Delete: spec == "",
		Reason: "test", Actor: "admin", ActorKind: "key"}
}

func abPut(t *testing.T, st *store.PG, kind core.Kind, name, spec string) {
	t.Helper()
	if _, _, err := st.Put(context.Background(), abWrite(kind, name, spec)); err != nil {
		t.Fatalf("put %s %s: %v", kind, name, err)
	}
}

func TestExperimentRefsRefuseMissingNames(t *testing.T) {
	ctx := context.Background()
	st := abStore(t)
	before, err := st.LastChangeID(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ spec, name string }{
		{`{"operation":"nope","primary":{"metric":"cost_per_call"}}`, "nope"},
		{`{"operation":"support.draft","control":"gone","primary":{"metric":"cost_per_call"}}`, "gone"},
	} {
		_, _, err := st.Put(ctx, abWrite(core.KindExperiment, "draft-concise", c.spec))
		if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), c.name) ||
			!strings.Contains(err.Error(), "experiment draft-concise") {
			t.Errorf("a draft naming %s: %v, want invalid naming it", c.name, err)
		}
	}
	if after, err := st.LastChangeID(ctx, "demo"); err != nil || after != before {
		t.Errorf("the refused writes wrote change rows: last change %d, was %d (%v)", after, before, err)
	}
	// The default control on an operation with no variants: only default exists, and it is there.
	abPut(t, st, core.KindExperiment, "reply-test", `{"operation":"support.reply","primary":{"metric":"error_rate"}}`)
}

func TestExperimentRefsBlockDeletes(t *testing.T) {
	ctx := context.Background()
	st := abStore(t)
	// Straight to the store: the state guard wraps the store only in wire.go.
	abPut(t, st, core.KindExperiment, "draft-concise", abRunning)

	_, _, err := st.Put(ctx, abWrite(core.KindOperation, "support.draft", ""))
	if !errors.Is(err, core.ErrConflict) || !strings.Contains(err.Error(), "experiment draft-concise") {
		t.Errorf("deleting the operation: %v, want a conflict naming experiment draft-concise", err)
	}
	// Removing the control variant: the operation still exists, so the rule refuses it as invalid, not as a conflict.
	_, _, err = st.Put(ctx, abWrite(core.KindOperation, "support.draft",
		`{"group":"support","type":"chat","settings":{"model":"small-1"},"variants":[{"name":"concise","weight":100}]}`))
	if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "experiment draft-concise names control default") {
		t.Errorf("removing the control variant: %v, want invalid naming experiment draft-concise", err)
	}
	// A draft blocks the same way.
	abPut(t, st, core.KindExperiment, "draft-concise", `{"operation":"support.draft","primary":{"metric":"cost_per_call"}}`)
	if _, _, err := st.Put(ctx, abWrite(core.KindOperation, "support.draft", "")); !errors.Is(err, core.ErrConflict) {
		t.Errorf("deleting the operation under a draft: %v, want a conflict", err)
	}
}

func TestExperimentRefsIgnoreHistory(t *testing.T) {
	ctx := context.Background()
	st := abStore(t)
	abPut(t, st, core.KindExperiment, "draft-concise", abConcluded)
	// Its control variant may go: the operation keeps only concise.
	abPut(t, st, core.KindOperation, "support.draft",
		`{"group":"support","type":"chat","settings":{"model":"small-1"},"variants":[{"name":"concise","weight":100}]}`)
	if _, _, err := st.Put(ctx, abWrite(core.KindOperation, "support.draft", "")); err != nil {
		t.Errorf("deleting the operation under a concluded experiment: %v", err)
	}
	// A stopped experiment may name an operation that no longer exists.
	abPut(t, st, core.KindExperiment, "old-test", `{"operation":"support.gone","primary":{"metric":"cost_per_call"},"state":"stopped",`+
		`"started_at":"2026-11-02T09:00:00Z","ended_at":"2026-11-03T09:00:00Z","end_reason":"stopped by admin"}`)
}
