// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package fakelangfuse is a fake of Langfuse's public prompt API, for tests and for trying
// `bobr prompt import langfuse` with no network. It serves a fixture of prompts and their versions
// behind Basic auth, and never resolves dependency tags.
package fakelangfuse

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/langfuse"
)

//go:embed fixture.json
var fixtureJSON []byte

// Fixture is the prompts the fake serves: per prompt, every version in order.
type Fixture struct {
	Prompts []FixturePrompt `json:"prompts"`
}

// FixturePrompt is one prompt of a fixture.
type FixturePrompt struct {
	Name     string            `json:"name"`
	Versions []langfuse.Prompt `json:"versions"` // Name and Version filled from the entry and the position (1-based)
}

// lastUpdatedAt is the time every listed prompt says it was last updated.
var lastUpdatedAt = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// DefaultFixture returns a fresh copy of the embedded fixture.json (acceptance step 15).
func DefaultFixture() Fixture {
	f, err := ParseFixture(fixtureJSON)
	if err != nil {
		panic("fakelangfuse: the embedded fixture.json: " + err.Error())
	}
	return f
}

// ParseFixture reads a fixture in the Fixture shape, and fills each version's name and number.
func ParseFixture(raw []byte) (Fixture, error) {
	var f Fixture
	if err := json.Unmarshal(raw, &f); err != nil {
		return Fixture{}, err
	}
	return fill(f), nil
}

// fill returns a deep copy of f with each version's Name and Version set, and the empty fields Langfuse
// never leaves out ({} config, [] labels and tags) filled in.
func fill(f Fixture) Fixture {
	raw, _ := json.Marshal(f)
	var out Fixture
	_ = json.Unmarshal(raw, &out)
	for i := range out.Prompts {
		fp := &out.Prompts[i]
		for j := range fp.Versions {
			v := &fp.Versions[j]
			v.Name, v.Version = fp.Name, int64(j+1)
			if len(v.Config) == 0 || string(v.Config) == "null" {
				v.Config = json.RawMessage(`{}`)
			}
			if v.Labels == nil {
				v.Labels = []string{}
			}
			if v.Tags == nil {
				v.Tags = []string{}
			}
		}
	}
	return out
}

// Handler serves the fixture with Basic auth: user publicKey, password secretKey.
func Handler(f Fixture, publicKey, secretKey string) http.Handler {
	f = fill(f)
	prompts := slices.Clone(f.Prompts)
	slices.SortFunc(prompts, func(a, b FixturePrompt) int { return strings.Compare(a.Name, b.Name) })
	byName := map[string]FixturePrompt{}
	for _, p := range prompts {
		byName[p.Name] = p
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/public/v2/prompts", func(w http.ResponseWriter, r *http.Request) {
		page, ok1 := queryInt(r, "page", 1)
		limit, ok2 := queryInt(r, "limit", 50)
		if !ok1 || !ok2 {
			writeError(w, http.StatusBadRequest, "Invalid request data", "InvalidRequestError")
			return
		}
		limit = min(limit, 100)
		list := langfuse.PromptList{Data: []langfuse.PromptMeta{}, Meta: langfuse.PageMeta{
			Page: page, Limit: limit, TotalItems: len(prompts), TotalPages: max(1, (len(prompts)+limit-1)/limit),
		}}
		// A page past the end is empty; page-1 is compared before it is multiplied, so a huge page cannot overflow.
		if page-1 < list.Meta.TotalPages {
			for i := (page - 1) * limit; i < len(prompts) && i < page*limit; i++ {
				list.Data = append(list.Data, meta(prompts[i]))
			}
		}
		writeJSON(w, http.StatusOK, list)
	})
	mux.HandleFunc("GET /api/public/v2/prompts/{name}", func(w http.ResponseWriter, r *http.Request) {
		p, ok := byName[r.PathValue("name")]
		q := r.URL.Query()
		if q.Has("version") && q.Has("label") {
			writeError(w, http.StatusBadRequest, "Cannot specify both version and label", "InvalidRequestError")
			return
		}
		var found *langfuse.Prompt
		switch {
		case !ok:
		case q.Has("version"):
			n, err := strconv.Atoi(q.Get("version"))
			if err != nil {
				writeError(w, http.StatusBadRequest, "Invalid request data", "InvalidRequestError")
				return
			}
			if n >= 1 && n <= len(p.Versions) {
				found = &p.Versions[n-1]
			}
		default:
			label := q.Get("label")
			if label == "" {
				label = "production"
			}
			for i := len(p.Versions) - 1; i >= 0 && found == nil; i-- {
				if slices.Contains(p.Versions[i].Labels, label) {
					found = &p.Versions[i]
				}
			}
			if found == nil && label == "latest" && len(p.Versions) > 0 {
				found = &p.Versions[len(p.Versions)-1]
			}
		}
		if found == nil {
			writeError(w, http.StatusNotFound, "Prompt not found", "LangfuseNotFoundError")
			return
		}
		writeJSON(w, http.StatusOK, found)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "Not found", "NotFoundError")
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != publicKey || pass != secretKey {
			writeError(w, http.StatusUnauthorized, "Invalid credentials", "UnauthorizedError")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// meta is a prompt's entry in the list: every version number, the union of the versions' labels, and the
// newest version's type, tags and config.
func meta(p FixturePrompt) langfuse.PromptMeta {
	m := langfuse.PromptMeta{Name: p.Name, Versions: []int64{}, Labels: []string{}, Tags: []string{},
		LastUpdatedAt: lastUpdatedAt, LastConfig: json.RawMessage(`{}`)}
	for _, v := range p.Versions {
		m.Versions = append(m.Versions, v.Version)
		for _, l := range v.Labels {
			if !slices.Contains(m.Labels, l) {
				m.Labels = append(m.Labels, l)
			}
		}
	}
	slices.Sort(m.Labels)
	if n := len(p.Versions); n > 0 {
		newest := p.Versions[n-1]
		m.Type, m.Tags, m.LastConfig = newest.Type, newest.Tags, newest.Config
	}
	return m
}

// queryInt reads a whole number of 1 or more from the query, def when it is absent.
func queryInt(r *http.Request, key string, def int) (int, bool) {
	s := r.URL.Query().Get(key)
	if s == "" {
		return def, true
	}
	n, err := strconv.Atoi(s)
	return n, err == nil && n >= 1
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeError answers in Langfuse's error shape.
func writeError(w http.ResponseWriter, status int, message, kind string) {
	writeJSON(w, status, langfuse.Error{Message: message, Error: kind})
}

// Request is one request a Server got.
type Request struct {
	Method    string
	RawPath   string // the path as sent, escaped
	Query     url.Values
	BasicUser string
	HasAuth   bool
}

// Server is a fake on an httptest server; Start stops it at the end of the test.
type Server struct {
	URL       string // "http://127.0.0.1:<port>", no trailing slash
	PublicKey string
	SecretKey string
	hs        *httptest.Server
	mu        sync.Mutex
	requests  []Request
}

type config struct {
	fixture        Fixture
	public, secret string
	failWith       int
}

// Option changes what Start serves.
type Option func(*config)

// WithFixture serves f instead of DefaultFixture().
func WithFixture(f Fixture) Option { return func(c *config) { c.fixture = f } }

// WithKeys sets the keys the fake accepts.
func WithKeys(public, secret string) Option {
	return func(c *config) { c.public, c.secret = public, secret }
}

// FailWith answers every request with status and {"message":"fake failure","error":"InternalServerError"}.
func FailWith(status int) Option { return func(c *config) { c.failWith = status } }

// Start runs a fake on a local port until the test ends. The defaults are DefaultFixture(), pk-test and sk-test.
func Start(t testing.TB, opts ...Option) *Server {
	t.Helper()
	c := config{fixture: DefaultFixture(), public: "pk-test", secret: "sk-test"}
	for _, o := range opts {
		o(&c)
	}
	s := &Server{PublicKey: c.public, SecretKey: c.secret}
	h := Handler(c.fixture, c.public, c.secret)
	s.hs = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, _, ok := r.BasicAuth()
		s.mu.Lock()
		s.requests = append(s.requests, Request{Method: r.Method, RawPath: r.URL.EscapedPath(), Query: r.URL.Query(), BasicUser: user, HasAuth: ok})
		s.mu.Unlock()
		if c.failWith != 0 {
			writeError(w, c.failWith, "fake failure", "InternalServerError")
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(s.hs.Close)
	s.URL = s.hs.URL
	return s
}

// Close stops the server before the test ends, so its URL answers nothing.
func (s *Server) Close() { s.hs.Close() }

// Requests returns every request it got, oldest first.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}
