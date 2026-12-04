// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// streamBlocks reads a stream to its end and returns its blocks as sent, each without the blank line that ends
// it: "data: ..." for an event, ": ..." for a comment.
func streamBlocks(t *testing.T, resp *http.Response) []string {
	t.Helper()
	b, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("status %d, content type %q, err %v: %s", resp.StatusCode, resp.Header.Get("Content-Type"), err, b)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n\n"), "\n\n")
}

// streamAttempts decodes the attempts comment block, as attemptsOf decodes the header.
func streamAttempts(t *testing.T, block string) []map[string]any {
	t.Helper()
	v, ok := strings.CutPrefix(block, ": bobr-attempts ")
	if !ok {
		t.Fatalf("block %q is not the attempts comment", block)
	}
	return attemptsOf(t, &http.Response{Header: http.Header{core.HeaderAttempts: {v}}})
}

// A first vendor that fails before the stream begins, and a second that streams the answer: the comment after the
// usage chunk and before [DONE] lists both attempts. The stream's headers have no X-Bobr-Attempts.
func TestStreamAttemptsAfterAFallback(t *testing.T) {
	srv, fakeA, _ := streamTwoVendors(t)
	fakeA.Script(fakevendor.Reply{Status: 500})
	resp := streamPostWith(t, srv, streamSayHiUsage, core.HeaderAttempts, "1")
	blocks := streamBlocks(t, resp)
	n := len(blocks)
	if resp.Header.Values(core.HeaderAttempts) != nil || resp.Header.Get(core.HeaderFellBack) != "true" || n < 3 ||
		blocks[n-1] != "data: [DONE]" || !strings.Contains(blocks[n-3], `"usage":{`) {
		t.Fatalf("headers %v, blocks %q", resp.Header, blocks)
	}
	got := streamAttempts(t, blocks[n-2])
	if len(got) != 2 || got[1]["fell_back"] != true {
		t.Fatalf("attempts = %v", got)
	}
	wantAttempt(t, got[0], 1, "fake-a", "error", string(core.ErrServer), 500)
	wantAttempt(t, got[1], 2, "fake-b", "ok", "", 0)
}

// A stream that breaks after its first chunk: the comment comes before the error event, which stays the last.
func TestStreamAttemptsAfterAnInStreamError(t *testing.T) {
	srv, fakeA := streamOneVendor(t)
	fakeA.Script(fakevendor.Reply{Text: "one two", Stream: &fakevendor.StreamReply{BreakAfter: 1}})
	resp := streamPostWith(t, srv, streamSayHi, core.HeaderAttempts, "1")
	blocks := streamBlocks(t, resp)
	if len(blocks) != 3 || !strings.HasPrefix(blocks[0], "data: {") {
		t.Fatalf("blocks %q", blocks)
	}
	got := streamAttempts(t, blocks[1])
	if len(got) != 1 {
		t.Fatalf("attempts = %v", got)
	}
	wantAttempt(t, got[0], 1, "fake-a", "error", string(core.ErrServer), 0)
	data, _ := strings.CutPrefix(blocks[2], "data: ")
	streamErrorEvent(t, data, "server_error")
}

// Without the request header, neither a stream that ends well nor one that breaks has the comment.
func TestStreamNoAttemptsUnasked(t *testing.T) {
	srv, fakeA := streamOneVendor(t)
	fakeA.Script(fakevendor.Reply{Text: "one two", Stream: &fakevendor.StreamReply{BreakAfter: 1}})
	for _, last := range []string{`data: {"error":`, "data: [DONE]"} {
		blocks := streamBlocks(t, streamPost(t, srv, streamSayHi))
		if !strings.HasPrefix(blocks[len(blocks)-1], last) {
			t.Fatalf("blocks %q, want the last to start with %q", blocks, last)
		}
		for _, b := range blocks {
			if strings.HasPrefix(b, ":") {
				t.Fatalf("a comment in %q", blocks)
			}
		}
	}
}
