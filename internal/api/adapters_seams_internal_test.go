// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/simple"
)

// readCallBodyLimit refuses a body over its own limit and names the limit, reads one under it, and still takes
// its share of the shared body budget.
func TestAdaptersBodyLimit(t *testing.T) {
	a, ledger := testAPI()
	read := func(a *API, body string, length bool, limit int64) (*httptest.ResponseRecorder, []byte, bool) {
		req := httptest.NewRequest("POST", "/v1/audio/transcriptions", strings.NewReader(body))
		if !length {
			req.ContentLength = -1
		}
		rec := httptest.NewRecorder()
		b, ok := a.readCallBodyLimit(rec, req, FormatOpenAI, core.TypeChat, limit)
		return rec, b, ok
	}

	for _, length := range []bool{true, false} {
		rec, _, ok := read(a, strings.Repeat(" ", 3<<20), length, 2<<20)
		if ok || rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), `"the body is larger than 2 MiB"`) {
			t.Fatalf("3 MiB over 2 MiB (declared length %v): %d %s", length, rec.Code, rec.Body)
		}
	}
	if last := ledger.rows[len(ledger.rows)-1]; last.Status != "refused" || last.Type != core.TypeChat {
		t.Fatalf("the refused body's row = %+v", last)
	}
	if rec, _, ok := read(a, strings.Repeat(" ", 2000), true, 1500); ok || !strings.Contains(rec.Body.String(), `"the body is larger than 1500 bytes"`) {
		t.Fatalf("a limit that is not whole MiB: %d %s", rec.Code, rec.Body)
	}
	body := strings.Repeat("x", 3<<19) // 1.5 MiB
	if _, b, ok := read(a, body, false, 2<<20); !ok || string(b) != body {
		t.Fatalf("1.5 MiB under 2 MiB: %v, %d bytes", ok, len(b))
	}

	// The shared budget: with a 2 MiB budget held by another body, there is no room.
	defer func(d time.Duration) { bodyWait = d }(bodyWait)
	bodyWait = 50 * time.Millisecond
	small := New(Parts{Log: slog.New(slog.DiscardHandler), Clock: fixedClock{}, Ledger: &rows{}, BodyBudget: 2 << 20})
	if !small.bodies.TryAcquire(2 << 20) {
		t.Fatal("the 2 MiB budget is not free")
	}
	rec, _, ok := read(small, `{"model":"m"}`, true, 2<<20)
	if ok || rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code":"limited"`) {
		t.Fatalf("no room: %d %s", rec.Code, rec.Body)
	}
}

// New fills the adapters' parts: the media limits' defaults, the no-op verdict sink, and a media client that
// refuses private ranges.
func TestAdaptersPartsDefaults(t *testing.T) {
	a := New(Parts{})
	if got := a.mediaMaxBytes(); got != 100<<20 {
		t.Errorf("mediaMaxBytes() = %d, want 100 MiB", got)
	}
	if got := New(Parts{BodyBudget: 64 << 20}).mediaMaxBytes(); got != 64<<20 {
		t.Errorf("mediaMaxBytes() under a 64 MiB budget = %d, want 64 MiB", got)
	}
	if got := New(Parts{MediaMaxBytes: 5 << 20, SpeechMaxBytes: 3 << 20}); got.mediaMaxBytes() != 5<<20 || got.speechMaxBytes() != 3<<20 {
		t.Errorf("set: media %d, speech %d", got.mediaMaxBytes(), got.speechMaxBytes())
	}
	if got := a.speechMaxBytes(); got != 25<<20 {
		t.Errorf("speechMaxBytes() = %d, want 25 MiB", got)
	}
	p := a.Parts()
	if p.Verdicts != (simple.Verdicts{}) {
		t.Errorf("Verdicts = %T, want simple.Verdicts", p.Verdicts)
	}
	if p.MediaClient == nil {
		t.Fatal("MediaClient is nil")
	}
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("media")) }))
	defer local.Close()
	resp, err := p.MediaClient.Get(local.URL)
	if err == nil {
		resp.Body.Close()
		t.Fatalf("the media client fetched %s", local.URL)
	}
	if !strings.Contains(err.Error(), "is not an address bobr may call") {
		t.Fatalf("the media client's error is %v, want the outbound client's refusal", err)
	}
}
