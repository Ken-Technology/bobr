// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package fakevendor is an AI vendor that runs in-process, for tests: it
// answers each vendor format's paths with replies a test scripts, and records
// every request it gets. Its control routes under /_fake/ do the same over
// HTTP, for a test in another process; docs/fake-vendor.md describes them.
package fakevendor

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Reply is what the fake vendor answers to one request.
type Reply struct {
	Status       int               // 0 means 200
	RetryAfter   string            // the Retry-After header value; "" sends none
	Delay        time.Duration     // wait this long before answering; a request cancelled meanwhile gets no answer
	Headers      map[string]string // extra response headers, on any answer
	Body         string            // sent as is, with Status and Content-Type: application/json, instead of a built answer
	Text         string            // the assistant text of a built answer; "" means "Hello from the fake vendor."
	FinishReason string            // "" means "stop"
	Usage        *Usage            // nil means what Vendor.UsageFor returns, else 12 prompt and 5 completion tokens
	Stream       *StreamReply      // shapes a streamed answer, for a request whose body has "stream": true; nil means StreamReply{}
	Path         string            // a queued reply with a Path is taken only by a request on exactly that path; the default ignores it
	Contains     string            // a queued reply with Contains is taken only by a request whose body holds it, as a rule's Contains reads it; the default ignores it
	// Speed is the speed a built chat answer says it was served at. "" answers at the speed the request asked
	// for (servedSpeed), as a vendor with a fast mode does; "standard" answers at the standard speed whatever was
	// asked, as for a model with no fast tier. Anthropic's answer says it in usage.speed; an OpenAI-format answer
	// sets provider_metadata.gateway.routing.speed, inside the choice, only when it is fast (gatewayMetadata). An
	// answer that says standard is GatewayChat's, scripted as a Body or a Stream's Raw.
	Speed string
}

// servedSpeed is the speed a built chat answer to body says it ran at: r.Speed when set, else the speed body asks
// for, Anthropic's top-level speed or a gateway's providerOptions.gateway.speed; "" when it asks for none.
func servedSpeed(body []byte, r Reply) string {
	if r.Speed != "" {
		return r.Speed
	}
	var in struct {
		Speed           string `json:"speed"`
		ProviderOptions struct {
			Gateway struct {
				Speed string `json:"speed"`
			} `json:"gateway"`
		} `json:"providerOptions"`
	}
	_ = json.Unmarshal(body, &in)
	if in.Speed != "" {
		return in.Speed
	}
	return in.ProviderOptions.Gateway.Speed
}

// gatewayMetadata is the provider_metadata an AI-SDK gateway answers for a call served at speed: the routing speed
// when it is fast, else nil (none), as a host may answer. The gateway puts it inside the choice: in
// choices[].message of an answer, and in choices[].delta of a stream's last chunk.
func gatewayMetadata(speed string) any {
	if speed != "fast" {
		return nil
	}
	return map[string]any{"gateway": map[string]any{"routing": map[string]any{"speed": "fast"}}}
}

// Usage is what a built answer reports, in OpenAI's terms: Prompt includes Cached, CacheWrite and CacheWriteLong,
// and Completion includes Reasoning. The JSON names are those of an entry's usage object.
type Usage struct {
	Prompt     int `json:"prompt,omitempty"`
	Completion int `json:"completion,omitempty"`
	Cached     int `json:"cached,omitempty"` // prompt tokens read from the vendor's prompt cache
	Reasoning  int `json:"reasoning,omitempty"`
	// CacheWrite and CacheWriteLong are prompt tokens written to the vendor's prompt cache, at the short and at
	// the long lifetime (Anthropic's 5 minutes and 1 hour). Like Cached, they are counted in Prompt.
	CacheWrite     int `json:"cache_write,omitempty"`
	CacheWriteLong int `json:"cache_write_long,omitempty"`
	// Cost, when set, adds a "cost" field to an OpenAI usage object, the way OpenRouter reports one.
	Cost *float64 `json:"cost,omitempty"`
	// CompletionSpan above 0 adds h mod CompletionSpan to Completion, where h is the first 4 bytes of the SHA-256
	// of the last user message's text as a big-endian number, so answers to different prompts cost different amounts.
	CompletionSpan int `json:"completion_span,omitempty"`
}

// Request is one request the fake vendor received.
type Request struct {
	Method     string
	Path       string
	Query      string // the raw query string, "" for none
	Pattern    string // the route pattern the request matched, "" for an unknown path
	Header     http.Header
	Body       []byte
	ReceivedAt time.Time
	AnsweredAt time.Time // zero while the answer is still being written; on a socket path, when the socket closed
	Messages   []Message // on a socket path: each whole data message the caller sent, in order

	in  *http.Request // only on the copy a format answers: in.PathValue reads the pattern's wildcards
	v   *Vendor       // only on the copy a format answers: the vendor, for state a feature keeps per vendor
	log *Request      // only on the copy a format answers: the logged request, which a socket appends Messages to
}

// Vendor is a running fake vendor.
type Vendor struct {
	URL string // root URL, "http://127.0.0.1:<port>". An OpenAI-compatible vendor's base URL is URL + "/v1"
	// Key, when set, is the key every request must carry, as a real vendor demands: in Authorization
	// ("Bearer <Key>") or in any header as the bare key, unless the path's format checks keys its own way. A
	// request without it is answered 401 in the format's error shape and takes no reply from the queue. Set it
	// before the first request.
	Key string
	// Keys are more keys a request may carry instead of Key. With Key and Keys both empty, no key is checked.
	// Set them before the first request; PUT /_fake/keys replaces the set until POST /_fake/reset.
	Keys []string
	// Seed seeds the draw that picks which answers of a rule with a Flip use its text, and the cache's replica
	// draw; 0 means 1. Set it before the first request; POST /_fake/reset starts the draws again.
	Seed int64
	// MaxInFlight above 0 caps the requests a format path answers at once: a request that would make more
	// answers 429 in the format's error shape with Retry-After: 1, is recorded and takes no reply. Set it before
	// the first request.
	MaxInFlight int
	// RateLimit above 0 adds OpenAI's x-ratelimit-{limit,remaining,reset}-{requests,tokens} headers to every
	// answer on an OpenAI-format path, counting the requests and the tokens answered in the current UTC minute.
	// Set it before the first request.
	RateLimit struct{ Requests, Tokens int }
	// UsageFor, when set, gives the usage of a built answer whose reply has none; nil from it means 12 and 5.
	UsageFor func(Request) *Usage
	// OnReset funcs run after Reset (and POST /_fake/reset) clears the built-in state. A feature appends one for
	// the state it keeps per vendor: before the first request, or while it holds the vendor's lock.
	OnReset []func()

	prefix string // StartIsolated's path prefix, "" for none; set before Serve and never changed

	mu       sync.Mutex
	queue    []Reply
	def      Reply
	reqs     []*Request
	strays   []*Request // requests outside prefix
	models   []Model
	missing  []string
	inFlight int
	rate     rateWindow
	ln       net.Listener
	srv      *http.Server
	keys     *keyState  // what PUT /_fake/keys set; nil until the first one
	rules    *ruleState // the rules; nil until the first are set
}

// format is how the fake answers on one route pattern. Each vendor format's file adds its patterns with
// addFormat in init().
type format struct {
	answer     func(w http.ResponseWriter, req Request, r Reply) // a built 200 answer
	fail       func(w http.ResponseWriter, status int)           // an error answer when the Reply has no Body
	missing    func(w http.ResponseWriter, model string)         // the 404 for a model PUT /_fake/missing names; nil checks none
	openAI     bool                                              // with Vendor.RateLimit set, answers carry the x-ratelimit headers
	promptOnly bool                                              // a built answer reports prompt tokens only, as embeddings do
	// carries reports whether r carries key, for a vendor that sends its key its own way, such as tokenAuth or
	// queryKey. nil means carriesKey: the bare key or "Bearer <key>" in any header.
	carries func(r *http.Request, key string) bool
}

// formats holds every format by its net/http pattern, such as "/v1/chat/completions" or "GET /v1/batches/{id}".
var formats = map[string]format{}

// addFormat serves pattern with f on every vendor New starts. Call it in init().
func addFormat(pattern string, f format) {
	if _, dup := formats[pattern]; dup {
		panic("fakevendor: format " + pattern + " added twice")
	}
	formats[pattern] = f
}

// rateWindow counts what RateLimit limits in one UTC minute.
type rateWindow struct {
	minute           time.Time
	requests, tokens int
}

// New starts a fake vendor listening on addr ("127.0.0.1:0" picks a free port): Listen, then Serve.
func New(addr string) (*Vendor, error) {
	v, err := Listen(addr)
	if err != nil {
		return nil, err
	}
	v.Serve()
	return v, nil
}

// Listen makes a fake vendor bound to addr that answers nothing until Serve: a request that comes in before
// waits. A program sets the Vendor's fields in between, so no request is answered before they are set.
func Listen(addr string) (*Vendor, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	v := &Vendor{URL: "http://" + ln.Addr().String(), ln: ln}
	v.srv = &http.Server{Handler: v.handler(), ReadHeaderTimeout: 10 * time.Second}
	return v, nil
}

// Serve starts answering requests, in its own goroutine. Call it once.
func (v *Vendor) Serve() { go func() { _ = v.srv.Serve(v.ln) }() }

// handler is v's mux, except that a path not in clean form, such as //v1/chat/completions or one with a "." or
// ".." element, goes to serveUnknown: the mux would redirect it to the clean path without logging it. With a
// prefix (StartIsolated), the mux sees the path without it, and a path outside it goes to serveStray.
func (v *Vendor) handler() http.Handler {
	m := v.mux()
	h := http.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p := r.URL.EscapedPath(); p != cleanPath(p) {
			v.serveUnknown(w, r)
			return
		}
		m.ServeHTTP(w, r)
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if v.prefix == "" {
			h.ServeHTTP(w, r)
			return
		}
		if p := r.URL.Path; p != v.prefix && !strings.HasPrefix(p, v.prefix+"/") {
			v.serveStray(w, r)
			return
		}
		http.StripPrefix(v.prefix, h).ServeHTTP(w, r)
	})
}

// cleanPath is p as net/http's ServeMux cleans it before routing: rooted, with no empty, "." or ".." element,
// and a trailing slash kept.
func cleanPath(p string) string {
	if p == "" || p[0] != '/' {
		p = "/" + p
	}
	c := path.Clean(p)
	if strings.HasSuffix(p, "/") && c != "/" {
		c += "/"
	}
	return c
}

// mux routes v's requests: the formats, the controls, the webhook receiver and, for any other path, serveUnknown.
func (v *Vendor) mux() *http.ServeMux {
	m := http.NewServeMux()
	for pattern, f := range formats {
		m.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) { v.serveFormat(f, w, r) })
	}
	for name, h := range controls {
		serve := func(w http.ResponseWriter, r *http.Request) { h(v, w, r) }
		m.HandleFunc("/_fake/"+name, serve)
		m.HandleFunc("/_fake/"+name+"/", serve)
	}
	m.HandleFunc("/_fake/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no control route " + r.URL.Path})
	})
	m.HandleFunc("GET /v1/models", v.serveModels)
	m.HandleFunc("/hook", v.serveHook)
	m.HandleFunc("/hook/", v.serveHook)
	m.HandleFunc("/", v.serveUnknown)
	return m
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

// StartIsolated is Start with a path prefix of the vendor's own, such as "/c-3f9a01b2d4e6f708": URL ends with it,
// and the vendor answers only requests under it, as Start's vendor answers them without it (Requests shows their
// paths without it). Only a client given URL knows the prefix, so a request outside it comes from another program:
// one whose server had this port until the system gave it to this vendor, and whose clients still call it, as
// happens on a machine where several test jobs run at once. Such a request is answered 421, takes no reply and is
// kept in Strays, never in Requests, so a test that counts Requests counts only its own.
func StartIsolated(t testing.TB) *Vendor {
	t.Helper()
	v, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatalf("fakevendor: %v", err)
	}
	var b [8]byte
	_, _ = rand.Read(b[:])
	v.prefix = "/c-" + hex.EncodeToString(b[:])
	v.URL += v.prefix
	v.Serve()
	t.Cleanup(v.Close)
	return v
}

// onClose holds what a feature file drops when a vendor closes, such as the vendor's entry in a package map.
// A feature appends one in init().
var onClose []func(v *Vendor)

// Close stops the server and drops its connections, then runs each onClose func.
func (v *Vendor) Close() {
	_ = v.srv.Close()
	_ = v.ln.Close() // Serve may not have run
	for _, f := range onClose {
		f(v)
	}
}

// Script queues replies. Each request takes the next one its path and body match; when none does, the first rule it
// matches answers, else the default reply.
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
	out := make([]Request, len(v.reqs))
	for i, r := range v.reqs {
		out[i] = *r
	}
	return out
}

// Strays returns a copy of every request that came outside the vendor's prefix (StartIsolated), in order.
func (v *Vendor) Strays() []Request {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := make([]Request, len(v.strays))
	for i, r := range v.strays {
		out[i] = *r
	}
	return out
}

// serveFormat answers a request on a format's pattern.
func (v *Vendor) serveFormat(f format, w http.ResponseWriter, r *http.Request) {
	req := receive(r)
	var model string
	if f.missing != nil {
		model = bodyModel(req.Body)
	}
	v.mu.Lock()
	v.reqs = append(v.reqs, req)
	refuse := 0
	switch {
	case !v.keyOK(r, f.carries):
		refuse = http.StatusUnauthorized
	case model != "" && slices.Contains(v.missing, model):
		refuse = http.StatusNotFound
	case v.MaxInFlight > 0 && v.inFlight >= v.MaxInFlight:
		refuse = http.StatusTooManyRequests
	}
	var reply Reply
	if refuse == 0 {
		reply = v.take(req)
		v.inFlight++
	}
	v.mu.Unlock()
	defer v.answered(req)

	switch refuse {
	case 0:
	case http.StatusUnauthorized: // a request without a key counts against no rate limit, as on a real vendor
		f.fail(w, refuse)
		return
	case http.StatusNotFound:
		v.rateHeaders(w, f, 0)
		f.missing(w, model)
		return
	default:
		w.Header().Set("Retry-After", "1")
		v.rateHeaders(w, f, 0)
		f.fail(w, refuse)
		return
	}
	defer func() {
		v.mu.Lock()
		v.inFlight--
		v.mu.Unlock()
	}()

	if !wait(r.Context(), reply.Delay) {
		return
	}
	if reply.Body != "" || reply.Status != 0 && reply.Status != http.StatusOK {
		v.rateHeaders(w, f, 0)
		setHeaders(w, reply)
		if reply.Body != "" {
			writeBody(w, reply)
		} else {
			f.fail(w, reply.Status)
		}
		return
	}
	in := *req
	in.in, in.v, in.log = r, v, req
	reply.Usage = v.usage(in, reply.Usage)
	if u := reply.Usage; u != nil && u.check() != nil {
		// A usage set in Go that the routes would refuse, such as more cache tokens than prompt tokens, would
		// report a negative count: a 500 makes the test that set it fail instead.
		v.rateHeaders(w, f, 0)
		f.fail(w, http.StatusInternalServerError)
		return
	}
	v.rateHeaders(w, f, f.tokens(reply.Usage))
	setHeaders(w, reply)
	f.answer(w, in, reply)
}

// serveUnknown answers a path no route serves: a queued reply with a Body answers it, otherwise 404.
func (v *Vendor) serveUnknown(w http.ResponseWriter, r *http.Request) {
	req := receive(r)
	req.Pattern = ""
	v.mu.Lock()
	v.reqs = append(v.reqs, req)
	reply := v.take(req)
	v.mu.Unlock()
	defer v.answered(req)
	if !wait(r.Context(), reply.Delay) {
		return
	}
	setHeaders(w, reply)
	if reply.Body != "" {
		writeBody(w, reply)
		return
	}
	http.NotFound(w, r)
}

// serveStray answers a request outside the prefix 421 Misdirected Request: it keeps it in strays and takes no reply.
func (v *Vendor) serveStray(w http.ResponseWriter, r *http.Request) {
	req := receive(r)
	v.mu.Lock()
	v.strays = append(v.strays, req)
	v.mu.Unlock()
	defer v.answered(req)
	http.Error(w, "this fake vendor answers only under its own path", http.StatusMisdirectedRequest)
}

// serveHook is the webhook receiver: it records the request and answers 200 {}, with no key and no reply.
func (v *Vendor) serveHook(w http.ResponseWriter, r *http.Request) {
	req := receive(r)
	v.mu.Lock()
	v.reqs = append(v.reqs, req)
	v.mu.Unlock()
	defer v.answered(req)
	writeJSON(w, http.StatusOK, struct{}{})
}

// receive reads r's body into a new Request, received now.
func receive(r *http.Request) *Request {
	at := time.Now().UTC()
	body, _ := io.ReadAll(r.Body)
	return &Request{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Pattern: r.Pattern,
		Header: r.Header.Clone(), Body: body, ReceivedAt: at}
}

// answered stamps a logged request as answered.
func (v *Vendor) answered(req *Request) {
	v.mu.Lock()
	defer v.mu.Unlock()
	req.AnsweredAt = time.Now().UTC()
}

// take removes and returns the first queued reply req matches (its Path and Contains); else it returns the answer
// of the first rule req matches, else the default. It parses req's body at most once, and only when a queued
// reply or a rule reads it. The caller holds mu.
func (v *Vendor) take(req *Request) Reply {
	b := body{raw: req.Body}
	for i, r := range v.queue {
		if r.Path != "" && r.Path != req.Path {
			continue
		}
		if r.Contains != "" && !b.contains(r.Contains) {
			continue
		}
		v.queue = slices.Delete(v.queue, i, i+1)
		return r
	}
	if r, ok := v.rule(req.Path, &b); ok {
		return r
	}
	return v.def
}

// usage is the usage a built answer to req reports: u, else what UsageFor returns, with CompletionSpan applied.
func (v *Vendor) usage(req Request, u *Usage) *Usage {
	if u == nil && v.UsageFor != nil {
		u = v.UsageFor(req)
	}
	if u == nil || u.CompletionSpan <= 0 {
		return u
	}
	c := *u
	sum := sha256.Sum256([]byte(lastUserText(req.Body)))
	c.Completion += int(uint64(binary.BigEndian.Uint32(sum[:4])) % uint64(c.CompletionSpan))
	c.CompletionSpan = 0
	return &c
}

// tokens is the prompt plus completion tokens a built answer with usage u reports, for RateLimit.Tokens.
func (f format) tokens(u *Usage) int {
	prompt, completion := 12, 5
	if u != nil {
		prompt, completion = u.Prompt, u.Completion
	}
	if f.promptOnly {
		return prompt
	}
	return prompt + completion
}

// rateHeaders counts one answer with tokens on f's path and sets the x-ratelimit headers, when f is an OpenAI
// format and RateLimit is set.
func (v *Vendor) rateHeaders(w http.ResponseWriter, f format, tokens int) {
	limit := v.RateLimit
	if !f.openAI || limit.Requests <= 0 && limit.Tokens <= 0 {
		return
	}
	now := time.Now().UTC()
	v.mu.Lock()
	if minute := now.Truncate(time.Minute); !v.rate.minute.Equal(minute) {
		v.rate = rateWindow{minute: minute}
	}
	v.rate.requests++
	v.rate.tokens += tokens
	used := v.rate
	v.mu.Unlock()
	reset := strconv.Itoa(60-now.Second()) + "s"
	set := func(kind string, limit, used int) {
		if limit <= 0 {
			return
		}
		w.Header().Set("x-ratelimit-limit-"+kind, strconv.Itoa(limit))
		w.Header().Set("x-ratelimit-remaining-"+kind, strconv.Itoa(max(0, limit-used)))
		w.Header().Set("x-ratelimit-reset-"+kind, reset)
	}
	set("requests", limit.Requests, used.requests)
	set("tokens", limit.Tokens, used.tokens)
}

// wait sleeps for d, or until ctx ends: false means the caller is gone.
func wait(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return true
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// setHeaders sets a reply's Retry-After and extra headers.
func setHeaders(w http.ResponseWriter, r Reply) {
	if r.RetryAfter != "" {
		w.Header().Set("Retry-After", r.RetryAfter)
	}
	for name, value := range r.Headers {
		w.Header().Set(name, value)
	}
}

// writeBody sends a reply's Body as is, with its Status.
func writeBody(w http.ResponseWriter, r Reply) {
	status := r.Status
	if status == 0 {
		status = http.StatusOK
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, r.Body)
}

// bodyModel is the "model" field of a JSON body, or "".
func bodyModel(body []byte) string {
	var in struct {
		Model string `json:"model"`
	}
	_ = json.Unmarshal(body, &in)
	return in.Model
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
