// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package registry

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// A former name of a renamed operation is never registered again as a new operation, whichever way a call reaches
// the resolver with it.
func TestResolveNeverRegistersAFormerName(t *testing.T) {
	r := NewResolver(&noWriteStore{t: t}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	snap := &core.Snapshot{Project: "demo",
		Operations:  map[string]core.OperationSpec{"support.answer": {Group: "support", Type: core.TypeChat}},
		Groups:      map[string]core.GroupSpec{"support": {}},
		Models:      map[string]core.ModelSpec{},
		FormerNames: core.FormerNames{core.KindOperation: {"support.reply": "support.answer"}}}
	r.register(context.Background(), snap, "support.reply", core.TypeChat)
}

// noWriteStore is a Store that fails the test on any write.
type noWriteStore struct {
	core.Store
	t *testing.T
}

func (s *noWriteStore) Put(context.Context, core.PutObject) (*core.Object, *core.Change, error) {
	s.t.Fatal("register wrote a former operation name")
	return nil, nil, nil
}
