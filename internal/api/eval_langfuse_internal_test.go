// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// langfuseCallStore answers the registry snapshot, or snapErr, and for any call read one plain row of call,
// whose external id is tr-1.
type langfuseCallStore struct {
	core.Store
	call    string
	snapErr error
}

func (s *langfuseCallStore) LoadSnapshot(_ context.Context, project string) (*core.Snapshot, error) {
	if s.snapErr != nil {
		return nil, s.snapErr
	}
	return &core.Snapshot{Project: project}, nil
}

func (s *langfuseCallStore) ListCalls(context.Context, string, core.CallFilter) ([]core.CallRow, string, error) {
	return []core.CallRow{{ID: s.call, CallID: s.call, ExternalID: "tr-1", Operation: "support.reply", Status: "ok"}}, "", nil
}

// A Langfuse score's call keeps no text when the registry snapshot cannot be read: an empty snapshot would mark
// no operation sensitive, and a sensitive operation's reason would be stored.
func TestLangfuseCallSnapshotFails(t *testing.T) {
	for name, c := range map[string]struct {
		snapErr error
		noText  bool
	}{
		"the snapshot loads":       {},
		"the snapshot cannot load": {snapErr: errors.New("connection refused"), noText: true},
	} {
		t.Run(name, func(t *testing.T) {
			st := &langfuseCallStore{call: core.NewID(), snapErr: c.snapErr}
			a := New(Parts{Log: slog.New(slog.DiscardHandler), Clock: fixedClock{}, Ledger: &rows{}, Store: st,
				Registry: registry.New(st, time.Hour, slog.New(slog.DiscardHandler))})
			call, err := a.langfuseCall(context.Background(), "demo", "tr-1")
			if err != nil || call == nil || call.id != st.call || call.noText != c.noText {
				t.Fatalf("langfuseCall: %+v %v, want call %s with noText %t", call, err, st.call, c.noText)
			}
		})
	}
}
