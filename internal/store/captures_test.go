// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

func TestCaptureStore(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	now := time.Now()
	a, b := core.NewID(), core.NewID()

	// A capture stores the sealed texts it is given, never c.Request or c.Response.
	ca := core.Capture{CallID: a, Project: "capture-p1", CreatedAt: now, ExpiresAt: now.Add(time.Hour),
		Request: []byte("plain-a"), Response: []byte("plain-resp-a")}
	if err := st.PutCapture(ctx, ca, []byte("req-a"), []byte("resp-a")); err != nil {
		t.Fatal(err)
	}
	req, resp, err := st.GetCapture(ctx, "capture-p1", a)
	if err != nil || string(req) != "req-a" || string(resp) != "resp-a" {
		t.Fatalf("GetCapture: %q %q %v", req, resp, err)
	}
	var stored, storedResp []byte
	if err := st.Pool().QueryRow(ctx, `SELECT request, response FROM captures WHERE call_id = $1`, a).Scan(&stored, &storedResp); err != nil {
		t.Fatal(err)
	}
	if string(stored) != "req-a" || bytes.Contains(stored, []byte("plain-a")) || bytes.Contains(storedResp, []byte("plain-resp-a")) {
		t.Fatalf("stored %q %q", stored, storedResp)
	}

	// Another project does not see it.
	if _, _, err := st.GetCapture(ctx, "capture-p2", a); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("GetCapture of another project: %v", err)
	}

	// A second capture of the same call keeps the first.
	if err := st.PutCapture(ctx, ca, []byte("req-other"), []byte("resp-other")); err != nil {
		t.Fatalf("second PutCapture: %v", err)
	}
	if req, resp, err := st.GetCapture(ctx, "capture-p1", a); err != nil || string(req) != "req-a" || string(resp) != "resp-a" {
		t.Fatalf("GetCapture after a second put: %q %q %v", req, resp, err)
	}

	// A call id that is not a UUID.
	if _, _, err := st.GetCapture(ctx, "capture-p1", "not-a-uuid"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("GetCapture not-a-uuid: %v", err)
	}
	bad := ca
	bad.CallID = "not-a-uuid"
	if err := st.PutCapture(ctx, bad, []byte("x"), []byte("y")); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("PutCapture not-a-uuid: %v", err)
	}

	// An expired capture is not readable.
	cb := core.Capture{CallID: b, Project: "capture-p1", CreatedAt: now.Add(-2 * time.Hour), ExpiresAt: now.Add(-time.Hour)}
	if err := st.PutCapture(ctx, cb, []byte("req-b"), []byte("resp-b")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.GetCapture(ctx, "capture-p1", b); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("GetCapture of an expired capture: %v", err)
	}

	// Removal deletes what expired, and only that.
	if n, err := st.DeleteExpiredCaptures(ctx, time.Now()); err != nil || n != 1 {
		t.Fatalf("DeleteExpiredCaptures: %d %v, want 1", n, err)
	}
	if n, err := st.DeleteExpiredCaptures(ctx, time.Now()); err != nil || n != 0 {
		t.Fatalf("second DeleteExpiredCaptures: %d %v, want 0", n, err)
	}
	if _, _, err := st.GetCapture(ctx, "capture-p1", a); err != nil {
		t.Fatalf("GetCapture after removal: %v", err)
	}
	if n, err := st.DeleteExpiredCaptures(ctx, time.Now().Add(2*time.Hour)); err != nil || n != 1 {
		t.Fatalf("DeleteExpiredCaptures in two hours: %d %v, want 1", n, err)
	}
	if _, _, err := st.GetCapture(ctx, "capture-p1", a); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("GetCapture after its removal: %v", err)
	}
}

func TestCaptureDeleteInBatches(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	// More than one batch of 5,000, inserted in one statement.
	if _, err := st.Pool().Exec(ctx, `
		INSERT INTO captures (call_id, project, created_at, expires_at, request, response)
		SELECT gen_random_uuid(), 'capture-batch', now() - interval '2 days', now() - interval '1 day', '\x00', '\x00'
		FROM generate_series(1, 5003)`); err != nil {
		t.Fatal(err)
	}
	if n, err := st.DeleteExpiredCaptures(ctx, time.Now()); err != nil || n != 5003 {
		t.Fatalf("DeleteExpiredCaptures: %d %v, want 5003", n, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := st.DeleteExpiredCaptures(cancelled, time.Now()); !errors.Is(err, context.Canceled) {
		t.Fatalf("DeleteExpiredCaptures with an ended context: %v", err)
	}
}
