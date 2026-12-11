// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// The gateway keeps passing a request's body on after the answer has begun. The caller sends the second part of its
// body only once it has the answer's headers, and the backend reads it after its first event. Without full duplex,
// net/http takes the body from the proxy when the answer starts: it reads the rest itself and closes the body, so
// this caller never gets its headers, and a read the proxy's transport makes after the close fails and ends the
// connection to the backend in the middle of the answer.
func TestGatewayPassesTheBodyWhileTheAnswerStreams(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		_ = rc.EnableFullDuplex()
		first := make([]byte, len("hello"))
		if _, err := io.ReadFull(r.Body, first); err != nil || string(first) != "hello" {
			t.Errorf("backend: the body's first part %q, %v", first, err)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: a\n\n")
		_ = rc.Flush()
		rest, err := io.ReadAll(r.Body)
		if err != nil || string(rest) != " world" {
			t.Errorf("backend: the body's rest %q, %v", rest, err)
			return
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer backend.Close()
	gw := StartGateway(t, backend.URL)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	body, send := io.Pipe()
	answered := make(chan struct{})
	go func() {
		_, _ = io.WriteString(send, "hello")
		select {
		case <-answered:
			_, _ = io.WriteString(send, " world")
			_ = send.Close()
		case <-ctx.Done(): // no headers: end the body, so the request can fail
			_ = send.CloseWithError(ctx.Err())
		}
	}()
	req, err := http.NewRequestWithContext(ctx, "POST", gw.URL()+"/v1/chat/completions", body)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	close(answered)
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	if err != nil || string(got) != "data: a\n\ndata: [DONE]\n\n" {
		t.Fatalf("answer %q, %v", got, err)
	}
}
