// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestStoredLevelMismatchLoadsAndSaves pins that a level its model lacks, already stored (here planted, as an old
// release could have saved it), still loads into the snapshot, and that a write to that object that leaves its
// model and level alone still saves, dry run or not.
func TestStoredLevelMismatchLoadsAndSaves(t *testing.T) {
	ctx := context.Background()
	st := refsStore(t) // project demo: vendor fake-a, model small-1 (no thinking levels), group support, operation support.reply on small-1
	if _, err := st.Pool().Exec(ctx, `UPDATE registry_objects SET spec = '{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"max"}}'
		WHERE project = 'demo' AND kind = 'operation' AND name = 'support.reply'`); err != nil {
		t.Fatal(err)
	}
	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if got := snap.Operations["support.reply"].Settings.Thinking; got != core.ThinkingMax {
		t.Fatalf("loaded thinking %q, want max", got)
	}
	for _, dry := range []bool{true, false} {
		in := core.PutObject{Project: "demo", Kind: core.KindOperation, Name: "support.reply",
			Spec:  json.RawMessage(`{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"max","max_tokens":300}}`),
			Actor: "admin", ActorKind: "key", DryRun: dry}
		if _, _, err := st.Put(ctx, in); err != nil {
			t.Fatalf("dry run %v: an unrelated write beside a stored mismatch: %v", dry, err)
		}
	}
}
