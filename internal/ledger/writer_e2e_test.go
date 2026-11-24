// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package ledger_test

import (
	"context"
	"crypto/rand"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/ledger"
	"github.com/Ken-Technology/bobr/internal/server"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// stalledStore holds every InsertCalls until release is closed.
type stalledStore struct {
	core.Store
	release chan struct{}
	entered chan struct{} // one value each time InsertCalls starts, when there is room
}

func (s *stalledStore) InsertCalls(ctx context.Context, rows []core.CallRow) (int64, error) {
	select {
	case s.entered <- struct{}{}:
	default:
	}
	select {
	case <-s.release:
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	return s.Store.InsertCalls(ctx, rows)
}

// TestSlowDatabaseDoesNotDelayCall is project rule 5: writing a row never delays the call.
// With simple.NewLedger in place of ledger.New, the call waits on the stalled insert and this test fails.
func TestSlowDatabaseDoesNotDelayCall(t *testing.T) {
	stalled := &stalledStore{release: make(chan struct{}), entered: make(chan struct{}, 16)}
	srv := servertest.Start(t, func(p *api.Parts) {
		stalled.Store = p.Store
		_ = p.Ledger.Close(context.Background()) // the writer Wire built; this test uses its own
		p.Ledger = ledger.New(stalled, p.Log, ledger.Options{SpillPath: t.TempDir() + "/spill.ndjson"})
	})
	// Runs before the server's own cleanup, so its Ledger.Close does not wait on the stall.
	t.Cleanup(func() {
		select {
		case <-stalled.release:
		default:
			close(stalled.release)
		}
	})
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)

	req, err := http.NewRequest("POST", srv.URL+"/v1/chat/completions",
		strings.NewReader(`{"model":"small-1","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+srv.AdminKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(core.HeaderOperation, "support.reply")
	start := time.Now()
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("the call did not answer while the database was stalled: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if took := time.Since(start); resp.StatusCode != http.StatusOK || took > 2*time.Second {
		t.Fatalf("status %d after %v; want 200 in under 2s", resp.StatusCode, took)
	}

	// The row is waiting, not lost: the writer is inside InsertCalls.
	select {
	case <-stalled.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the writer never tried to insert the row")
	}
	close(stalled.release)
	srv.Settle(t)
	rows, _, err := srv.Store.ListCalls(context.Background(), srv.Project,
		core.CallFilter{CallID: resp.Header.Get(core.HeaderCallID)})
	if err != nil || len(rows) != 1 || rows[0].Status != "ok" {
		t.Fatalf("rows = %+v, err = %v", rows, err)
	}
}

// TestServerStopFlushesLedger: the stop server.Background returns closes the ledger, and Close writes every queued row.
func TestServerStopFlushesLedger(t *testing.T) {
	st := testdb.Store(t)
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	cfg := config.Config{MasterKey: key, Listen: "127.0.0.1:0", LogLevel: "info", LedgerSpill: t.TempDir() + "/spill.ndjson"}
	s, err := server.Build(cfg, st, log, "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Parts.Ledger.(*ledger.Writer); !ok {
		t.Fatalf("wire.go builds a %T, want *ledger.Writer", s.Parts.Ledger)
	}
	stop := s.Background(context.Background())
	for i := 0; i < 1000; i++ {
		id := core.NewID()
		s.Parts.Ledger.Record(core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "ledger-stop", StartedAt: time.Now(),
			Operation: "support.reply", Group: "support", Variant: "default", Type: core.TypeChat, Model: "small-1",
			Vendor: "fake-a", VendorModel: "small-1", Status: "ok", CostSource: core.CostNone, CacheStatus: "off",
			Trusted: true, Source: "gateway"})
	}
	stop()
	var n int
	if err := st.Pool().QueryRow(context.Background(), `SELECT count(*) FROM calls WHERE project = 'ledger-stop'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1000 {
		t.Fatalf("%d rows after stop, want 1000", n)
	}
}
