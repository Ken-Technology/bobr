// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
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
	routes      map[string]http.HandlerFunc
	seen        []SeenRequest
}

// SeenRequest is one request the gateway received.
type SeenRequest struct {
	Route  string // "METHOD /path"
	Header http.Header
	Query  url.Values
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
		routes: map[string]http.HandlerFunc{},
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

// Serve makes the gateway answer route ("METHOD /path") with h instead of proxying it to bobr.
// Requests it answers this way are recorded in Seen like the others.
func (g *Gateway) Serve(route string, h http.HandlerFunc) {
	g.mu.Lock()
	g.routes[route] = h
	g.mu.Unlock()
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
	g.mu.Lock()
	g.seen = append(g.seen, SeenRequest{Route: route, Header: r.Header.Clone(), Query: r.URL.Query()})
	unavailable, h := g.unavailable, g.routes[route]
	g.mu.Unlock()
	switch {
	case unavailable:
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, "gateway unavailable")
	case h != nil:
		h(w, r)
	default:
		g.proxy.ServeHTTP(w, r)
	}
}
