// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package fakevendor is an AI vendor that runs in-process, for tests: it
// answers each vendor format's paths with replies a test scripts, and records
// every request it gets.
package fakevendor

import (
	"io"
	"net"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"
)

// Reply is what the fake vendor answers to one request.
type Reply struct {
	Status       int           // 0 means 200
	RetryAfter   string        // the Retry-After header value; "" sends none
	Delay        time.Duration // wait this long before answering; a request cancelled meanwhile gets no answer
	Body         string        // sent as is, with Status and Content-Type: application/json, instead of a built answer
	Text         string        // the assistant text of a built answer; "" means "Hello from the fake vendor."
	FinishReason string        // "" means "stop"
	Usage        *Usage        // nil means 12 prompt and 5 completion tokens
	Stream       *StreamReply  // shapes a streamed answer, for a request whose body has "stream": true; nil means StreamReply{}
}

// Usage is what a built answer reports, in OpenAI's terms: Prompt includes Cached, and Completion includes Reasoning.
type Usage struct {
	Prompt, Completion, Cached, Reasoning int
}

// Request is one request the fake vendor received.
type Request struct {
	Method string
	Path   string
	Header http.Header
	Body   []byte
}

// Vendor is a running fake vendor.
type Vendor struct {
	URL string // root URL, "http://127.0.0.1:<port>". An OpenAI-compatible vendor's base URL is URL + "/v1"
	// Key, when set, is the key every request must carry, as a real vendor demands: in Authorization
	// ("Bearer <Key>") or in any header as the bare key. A request without it is answered 401 in the
	// format's error shape and takes no reply from the queue. Set it before the first request.
	Key string

	mu    sync.Mutex
	queue []Reply
	def   Reply
	reqs  []Request
	srv   *http.Server
}

// format is how the fake answers on one path. Each vendor format's file adds its paths in init().
type format struct {
	answer func(w http.ResponseWriter, req Request, r Reply) // a built 200 answer
	fail   func(w http.ResponseWriter, status int)           // an error answer when the Reply has no Body
}

var formats = map[string]format{}

// New starts a fake vendor listening on addr ("127.0.0.1:0" picks a free port).
func New(addr string) (*Vendor, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	v := &Vendor{URL: "http://" + ln.Addr().String()}
	v.srv = &http.Server{Handler: http.HandlerFunc(v.serve), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = v.srv.Serve(ln) }()
	return v, nil
}

// Start is New("127.0.0.1:0"), closed when the test ends.
func Start(t testing.TB) *Vendor {
	t.Helper()
	v, err := New("127.0.0.1:0")
	if err != nil {
		t.Fatalf("fakevendor: %v", err)
	}
	t.Cleanup(v.Close)
	return v
}

// Close stops the server and drops its connections.
func (v *Vendor) Close() { _ = v.srv.Close() }

// Script queues replies. Each request takes the next one; when the queue is empty the default reply answers.
func (v *Vendor) Script(replies ...Reply) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.queue = append(v.queue, replies...)
}

// SetDefault replaces the default reply, which starts as Reply{}: a 200 answer.
func (v *Vendor) SetDefault(r Reply) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.def = r
}

// Requests returns a copy of every request received so far, in order.
func (v *Vendor) Requests() []Request {
	v.mu.Lock()
	defer v.mu.Unlock()
	return slices.Clone(v.reqs)
}

func (v *Vendor) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	req := Request{Method: r.Method, Path: r.URL.Path, Header: r.Header.Clone(), Body: body}
	f, ok := formats[r.URL.Path]
	v.mu.Lock()
	v.reqs = append(v.reqs, req)
	if ok && v.Key != "" && !carriesKey(r.Header, v.Key) {
		v.mu.Unlock()
		f.fail(w, http.StatusUnauthorized)
		return
	}
	reply := v.def
	if len(v.queue) > 0 {
		reply, v.queue = v.queue[0], v.queue[1:]
	}
	v.mu.Unlock()

	if reply.Delay > 0 {
		t := time.NewTimer(reply.Delay)
		select {
		case <-t.C:
		case <-r.Context().Done():
			t.Stop()
			return
		}
	}
	if reply.RetryAfter != "" {
		w.Header().Set("Retry-After", reply.RetryAfter)
	}
	if reply.Body != "" {
		status := reply.Status
		if status == 0 {
			status = http.StatusOK
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, reply.Body)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	if reply.Status != 0 && reply.Status != http.StatusOK {
		f.fail(w, reply.Status)
		return
	}
	f.answer(w, req, reply)
}

// carriesKey reports whether a header holds the key, bare or as a Bearer token.
func carriesKey(h http.Header, key string) bool {
	for _, values := range h {
		if slices.Contains(values, key) || slices.Contains(values, "Bearer "+key) {
			return true
		}
	}
	return false
}
