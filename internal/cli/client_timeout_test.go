// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/catalog"
)

// A request with a Timeout waits that long for its answer, past the client's default; one without gives up at
// the default. The Langfuse import, which reads a whole Langfuse project before it answers, waits 30 minutes.
func TestSendRequestTimeout(t *testing.T) {
	saved := client
	client = &http.Client{Timeout: 50 * time.Millisecond} // the default, shortened for the test
	t.Cleanup(func() { client = saved })
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(hs.Close)
	c := conn{url: hs.URL}

	if _, _, err := send(context.Background(), c, catalog.Request{Method: "GET", Path: "/"}); err == nil {
		t.Fatal("a slow answer with the default timeout did not time out")
	}
	if status, _, err := send(context.Background(), c, catalog.Request{Method: "GET", Path: "/", Timeout: 5 * time.Second}); err != nil || status != http.StatusOK {
		t.Fatalf("a slow answer with a 5-second timeout: %d %v", status, err)
	}

	cmd, _, ok := catalog.Find([]string{"eval", "import", "langfuse"})
	if !ok {
		t.Fatal("no command eval import langfuse")
	}
	req, err := cmd.Prepare(catalog.Values{"url": "https://langfuse.example.com", "public-key-secret": "lf-public",
		"secret-key-secret": "lf-secret", "op": "support.reply"})
	if err != nil || req.Timeout != 30*time.Minute {
		t.Fatalf("eval import langfuse: %v, timeout %v, want 30m", err, req.Timeout)
	}
}
