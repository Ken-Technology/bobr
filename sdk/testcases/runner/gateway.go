// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"bytes"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"sync"
	"testing"
	"time"
)

// Gateway is a reverse proxy in front of bobr whose listener the runner stops and starts.
type Gateway struct {
	t     testing.TB
	addr  string // "127.0.0.1:<port>", the same across Stop and Start
	proxy *httputil.ReverseProxy

	mu          sync.Mutex
	srv         *http.Server // nil while stopped
	unavailable bool
	seen        []SeenRequest
	otlp        []OTLPBody // the bodies of POST /otlp/v1/traces, for expect_otlp
}

// OTLPBody is the body of one OTLP trace export the gateway received, as sent.
type OTLPBody struct {
	ContentType     string
	ContentEncoding string
	Body            []byte
}

// otlpRoute is the route whose bodies the gateway keeps, and maxOTLPBody the most bytes it keeps of one: a larger
// body is passed on and recorded as any request, but not kept.
const (
	otlpRoute   = "POST /otlp/v1/traces"
	maxOTLPBody = 8 << 20 // 8 MiB
)

// SeenRequest is one request the gateway received.
type SeenRequest struct {
	Route  string // "METHOD /path"
	Header http.Header
	Query  url.Values
	Status int // the status the gateway answered; 0 while it has not answered yet
}

// StartGateway proxies to target (bobr's URL) on 127.0.0.1 and a free port. It is stopped when the test ends.
func StartGateway(t testing.TB, target string) *Gateway {
	t.Helper()
	to, err := url.Parse(target)
	if err != nil {
		t.Fatalf("gateway: target %q: %v", target, err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("gateway: listen: %v", err)
	}
	g := &Gateway{
		t:    t,
		addr: ln.Addr().String(),
		proxy: &httputil.ReverseProxy{
			Rewrite:       func(r *httputil.ProxyRequest) { r.SetURL(to) },
			FlushInterval: -1,                         // a stream's chunks pass at once
			ErrorLog:      log.New(io.Discard, "", 0), // a request dropped by Stop is expected, not news
		},
	}
	g.serve(ln)
	t.Cleanup(g.Stop)
	return g
}

// URL is the gateway's root URL, "http://127.0.0.1:<port>".
func (g *Gateway) URL() string { return "http://" + g.addr }

// Stop closes the listener and every open connection, as when the process dies: connections are refused.
func (g *Gateway) Stop() {
	g.mu.Lock()
	srv := g.srv
	g.srv = nil
	g.mu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
}

// Start listens again on the same address and proxies to bobr. It also ends the Unavailable mode.
// It retries for up to 2 seconds while the port is not free yet.
func (g *Gateway) Start() {
	g.mu.Lock()
	g.unavailable = false
	running := g.srv != nil
	g.mu.Unlock()
	if running {
		return
	}
	var err error
	for deadline := time.Now().Add(2 * time.Second); ; {
		var ln net.Listener
		if ln, err = net.Listen("tcp", g.addr); err == nil {
			g.serve(ln)
			return
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	g.t.Errorf("gateway: listen again on %s: %v", g.addr, err)
}

// Unavailable keeps listening but answers every request 503 gateway unavailable (text/plain) with no
// X-Bobr-* header, as a proxy in front of a stopped bobr would. Start ends it.
func (g *Gateway) Unavailable() {
	g.mu.Lock()
	g.unavailable = true
	g.mu.Unlock()
}

// OTLPBodies returns the OTLP trace exports the gateway received while it was listening, in order.
func (g *Gateway) OTLPBodies() []OTLPBody {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.otlp)
}

// Seen returns the requests the gateway received while it was listening, in order.
func (g *Gateway) Seen() []SeenRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.seen)
}

func (g *Gateway) serve(ln net.Listener) {
	srv := &http.Server{Handler: http.HandlerFunc(g.handle), ReadHeaderTimeout: 10 * time.Second}
	g.mu.Lock()
	g.srv = srv
	g.mu.Unlock()
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			g.t.Logf("gateway: serve: %v", err)
		}
	}()
}

func (g *Gateway) handle(w http.ResponseWriter, r *http.Request) {
	route := r.Method + " " + r.URL.Path
	var kept *OTLPBody
	if route == otlpRoute { // read it, and pass bobr a fresh reader over the same bytes
		b, err := io.ReadAll(io.LimitReader(r.Body, maxOTLPBody+1))
		if err == nil && len(b) <= maxOTLPBody {
			kept = &OTLPBody{ContentType: r.Header.Get("Content-Type"), ContentEncoding: r.Header.Get("Content-Encoding"), Body: b}
		}
		r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(b), r.Body))
	}
	g.mu.Lock()
	if kept != nil {
		g.otlp = append(g.otlp, *kept)
	}
	g.seen = append(g.seen, SeenRequest{Route: route, Header: r.Header.Clone(), Query: r.URL.Query()})
	w = &statusWriter{ResponseWriter: w, g: g, i: len(g.seen) - 1}
	unavailable := g.unavailable
	g.mu.Unlock()
	if unavailable {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, "gateway unavailable")
		return
	}
	// The proxy's transport reads the request's body on a goroutine of its own, to its end, while the answer is
	// written. Without full duplex, net/http closes the body when the answer starts: a read the transport makes after
	// that fails, and the transport then closes its connection to bobr in the middle of the answer, so the SDK's
	// connection breaks before data: [DONE].
	_ = http.NewResponseController(w).EnableFullDuplex()
	g.proxy.ServeHTTP(w, r)
}

// statusWriter records the status of the answer on entry i of g.seen when it is written, before any of it
// reaches the client: so the runner, which checks after the SDK has the answer, always sees it.
type statusWriter struct {
	http.ResponseWriter
	g     *Gateway
	i     int
	wrote bool
}

func (s *statusWriter) WriteHeader(code int) {
	if !s.wrote && code >= 200 { // a 1xx is not the answer
		s.wrote = true
		s.g.mu.Lock()
		s.g.seen[s.i].Status = code
		s.g.mu.Unlock()
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(b []byte) (int, error) {
	if !s.wrote {
		s.WriteHeader(http.StatusOK)
	}
	return s.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the connection's writer, so a stream's chunks are flushed at once.
func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func (s *statusWriter) Flush() {
	if !s.wrote {
		s.WriteHeader(http.StatusOK)
	}
	_ = http.NewResponseController(s.ResponseWriter).Flush()
}
