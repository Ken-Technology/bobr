// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// countingBody counts the reads of a request body, and holds nothing.
type countingBody struct{ reads int }

func (b *countingBody) Read([]byte) (int, error) {
	b.reads++
	return 0, io.EOF
}

// A request that waits for its turn holds no body: with both turns taken it is answered 503 without a read of
// its body, and the refusal is logged at debug with the project. A body declared over 8 MiB is answered 413
// without taking a turn.
func TestOTLPTurnBeforeBody(t *testing.T) {
	var logged bytes.Buffer
	a := New(Parts{Log: slog.New(slog.NewJSONHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})), Clock: fixedClock{}})
	if err := a.otlp.Acquire(context.Background(), otlpInFlight); err != nil {
		t.Fatal(err)
	}
	defer a.otlp.Release(otlpInFlight)
	post := func(declared int64) (*httptest.ResponseRecorder, *countingBody) {
		body := &countingBody{}
		r := httptest.NewRequest("POST", "/otlp/v1/traces", body)
		r.ContentLength = declared
		r.Header.Set("Content-Type", "application/x-protobuf")
		r = r.WithContext(context.WithValue(r.Context(), principalKey{}, core.Principal{Project: "demo", Name: "app-1"}))
		rec := httptest.NewRecorder()
		a.otlpTraces(rec, r)
		return rec, body
	}

	rec, body := post(100)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "1" || body.reads != 0 {
		t.Fatalf("both turns taken: %d Retry-After %q, %d reads of the body", rec.Code, rec.Header().Get("Retry-After"), body.reads)
	}
	if log := logged.String(); !strings.Contains(log, `"msg":"otlp: refused, the server is ingesting other spans"`) ||
		!strings.Contains(log, `"project":"demo"`) || !strings.Contains(log, `"key":"app-1"`) {
		t.Fatalf("the refusal is not logged: %s", log)
	}

	started := time.Now()
	rec, body = post(otlpMaxBody + 1)
	if rec.Code != http.StatusRequestEntityTooLarge || body.reads != 0 || time.Since(started) > otlpWait/2 {
		t.Fatalf("a body declared over 8 MiB: %d after %v, %d reads of the body", rec.Code, time.Since(started), body.reads)
	}
}

// otlpServer serves the OTLP route of a on its own: no key is checked.
func otlpServer(t *testing.T, a *API) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(a.otlpTraces))
	t.Cleanup(srv.Close)
	return srv
}

// A body must arrive within the read deadline: one that does not is answered 400, and its turn is free again.
func TestOTLPBodyMustArriveInTime(t *testing.T) {
	a, _ := testAPI()
	old := bodyTimeout
	t.Cleanup(func() { bodyTimeout = old }) // a cleanup, so it runs after the server has stopped
	bodyTimeout = 300 * time.Millisecond
	srv := otlpServer(t, a)
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if _, err := fmt.Fprint(conn, "POST /otlp/v1/traces HTTP/1.1\r\nHost: bobr\r\nContent-Type: application/x-protobuf\r\nContent-Length: 100\r\n\r\nx"); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(got), "the body did not arrive within 60 seconds") {
		t.Fatalf("a body that never arrives: %d %q", resp.StatusCode, got)
	}
	for deadline := time.Now().Add(5 * time.Second); !a.otlp.TryAcquire(otlpInFlight); {
		if time.Now().After(deadline) {
			t.Fatal("the slow body kept its turn")
		}
		time.Sleep(5 * time.Millisecond)
	}
	a.otlp.Release(otlpInFlight)
}

// ingestFunc is a core.SpanIngester of one function.
type ingestFunc func(context.Context, core.IngestInput) core.IngestOutput

func (f ingestFunc) Ingest(ctx context.Context, in core.IngestInput) core.IngestOutput {
	return f(ctx, in)
}

// The read deadline ends with the read: an ingest that runs longer than it, after the body arrived, is not
// canceled. A guard, as TestBodyDeadlineEndsWithTheRead is: net/http also clears the deadline when a body ends.
func TestOTLPDeadlineEndsWithTheRead(t *testing.T) {
	old := bodyTimeout
	t.Cleanup(func() { bodyTimeout = old }) // a cleanup, so it runs after the server has stopped
	bodyTimeout = 200 * time.Millisecond
	slow := ingestFunc(func(ctx context.Context, _ core.IngestInput) core.IngestOutput {
		time.Sleep(600 * time.Millisecond)
		if ctx.Err() != nil {
			return core.IngestOutput{Status: http.StatusInternalServerError, Message: "the request was canceled while it ingested"}
		}
		return core.IngestOutput{}
	})
	a := New(Parts{Log: slog.New(slog.DiscardHandler), Clock: fixedClock{}, Ingest: slow})
	srv := otlpServer(t, a)
	resp, err := http.Post(srv.URL+"/otlp/v1/traces", "application/x-protobuf", strings.NewReader("x"))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("an ingest longer than the read deadline: %d %q", resp.StatusCode, got)
	}
}
