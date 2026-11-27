// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traffic

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// got is one request the test gateway received.
type got struct {
	header     http.Header
	body       map[string]json.RawMessage
	system     string // "" when the body has no system message
	user       string
	receivedAt time.Time
	answeredAt time.Time
}

// gateway is an httptest server that records each request and answers {} with the status answer gives (nil
// means 200), after hold, with a Location header when location is not "".
type gateway struct {
	*httptest.Server
	hold     time.Duration
	answer   func(n int) int // n counts requests from 1
	location string

	mu             sync.Mutex
	reqs           []*got
	open, mostOpen int
	t              testing.TB
	wantPath       string
}

func newGateway(t *testing.T) *gateway {
	g := &gateway{t: t, wantPath: "/v1/chat/completions"}
	g.Server = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.Close)
	return g
}

func (g *gateway) serve(w http.ResponseWriter, r *http.Request) {
	in := &got{header: r.Header.Clone(), receivedAt: time.Now()}
	raw, _ := io.ReadAll(r.Body)
	if err := json.Unmarshal(raw, &in.body); err != nil {
		g.t.Errorf("body is not a JSON object: %v: %s", err, raw)
	}
	var msgs []message
	_ = json.Unmarshal(in.body["messages"], &msgs)
	for _, m := range msgs {
		switch m.Role {
		case "system":
			in.system = m.Content
		case "user":
			in.user = m.Content
		}
	}
	if r.Method != http.MethodPost || r.URL.Path != g.wantPath {
		g.t.Errorf("request %s %s, want POST %s", r.Method, r.URL.Path, g.wantPath)
	}
	g.mu.Lock()
	g.reqs = append(g.reqs, in)
	n := len(g.reqs)
	g.open++
	g.mostOpen = max(g.mostOpen, g.open)
	g.mu.Unlock()

	time.Sleep(g.hold)
	status := http.StatusOK
	if g.answer != nil {
		status = g.answer(n)
	}
	g.mu.Lock()
	g.open--
	in.answeredAt = time.Now()
	g.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if g.location != "" {
		w.Header().Set("Location", g.location)
	}
	w.WriteHeader(status)
	_, _ = io.WriteString(w, "{}")
}

func (g *gateway) requests() []*got {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]*got(nil), g.reqs...)
}

// config is a valid run against g with the fields the tests do not care about.
func (g *gateway) config(calls int) Config {
	return Config{Gateway: g.URL, Key: "sk-test-traffic", Op: "support.reply", Tenant: "t1", Calls: calls,
		StaticTokens: 50, DynamicTokens: 10}
}

func mustRun(t *testing.T, cfg Config) Summary {
	t.Helper()
	sum, err := Run(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return sum
}

func TestRunSendsInterleavedSignatures(t *testing.T) {
	g := newGateway(t)
	cfg := g.config(40)
	cfg.Signatures, cfg.Parallel, cfg.StaticTokens, cfg.DynamicTokens = 4, 1, 500, 20
	sum := mustRun(t, cfg)
	if sum.Calls != 40 || sum.Statuses[200] != 40 || sum.Errors != 0 || !sum.OK() {
		t.Fatalf("summary %+v, want 40 calls answered 200", sum)
	}
	reqs := g.requests()
	if len(reqs) != 40 {
		t.Fatalf("%d requests, want 40", len(reqs))
	}
	bySig := map[int]string{}
	users := map[string]bool{}
	for i, r := range reqs {
		sig := i % 4
		if want, seen := bySig[sig]; seen && r.system != want {
			t.Errorf("call %d: signature %d's system text changed", i, sig)
		}
		bySig[sig] = r.system
		if want := StaticText("", sig, 500); r.system != want {
			t.Errorf("call %d: system text is not StaticText(\"\", %d, 500)", i, sig)
		}
		if want := DynamicText("", i, 20); r.user != want {
			t.Errorf("call %d: user text %q, want DynamicText(\"\", %d, 20) %q", i, r.user, i, want)
		}
		if len(r.system) != 2000 || len(r.user) != 80 {
			t.Errorf("call %d: system %d bytes and user %d, want 2000 and 80", i, len(r.system), len(r.user))
		}
		if users[r.user] {
			t.Errorf("call %d: user text repeats an earlier call's", i)
		}
		users[r.user] = true
		for _, field := range []string{"model", "prompt_cache_key", "stream"} {
			if _, ok := r.body[field]; ok {
				t.Errorf("call %d: body has %q", i, field)
			}
		}
		if len(r.body) != 1 {
			t.Errorf("call %d: body has %d fields, want messages only", i, len(r.body))
		}
		h := r.header
		if h.Get("Authorization") != "Bearer sk-test-traffic" || h.Get("X-Bobr-Operation") != "support.reply" ||
			h.Get("X-Bobr-Tenant") != "t1" || h.Get("Content-Type") != "application/json" {
			t.Errorf("call %d: headers %v", i, h)
		}
	}
	distinct := map[string]bool{}
	for _, s := range bySig {
		distinct[s] = true
	}
	if len(distinct) != 4 {
		t.Errorf("%d distinct system texts, want 4", len(distinct))
	}
}

func TestRunNoTenantHeader(t *testing.T) {
	g := newGateway(t)
	cfg := g.config(3)
	cfg.Tenant = ""
	mustRun(t, cfg)
	for i, r := range g.requests() {
		if _, ok := r.header["X-Bobr-Tenant"]; ok {
			t.Errorf("call %d carries X-Bobr-Tenant %q", i, r.header.Get("X-Bobr-Tenant"))
		}
	}
}

func TestRunNoSystemMessageWithoutStaticTokens(t *testing.T) {
	g := newGateway(t)
	cfg := g.config(2)
	cfg.StaticTokens = 0
	mustRun(t, cfg)
	for i, r := range g.requests() {
		var msgs []message
		_ = json.Unmarshal(r.body["messages"], &msgs)
		if len(msgs) != 1 || msgs[0].Role != "user" {
			t.Errorf("call %d: messages %+v, want the user message alone", i, msgs)
		}
	}
}

func TestRunParallel(t *testing.T) {
	g := newGateway(t)
	g.hold = 50 * time.Millisecond
	cfg := g.config(20)
	cfg.Parallel = 5
	sum := mustRun(t, cfg)
	if sum.Calls != 20 || sum.Statuses[200] != 20 || !sum.OK() {
		t.Fatalf("summary %+v, want 20 calls answered 200", sum)
	}
	g.mu.Lock()
	most := g.mostOpen
	g.mu.Unlock()
	if most != 5 {
		t.Errorf("at most %d requests open at once, want 5", most)
	}
}

func TestRunGap(t *testing.T) {
	g := newGateway(t)
	cfg := g.config(3)
	cfg.Parallel, cfg.Gap = 1, 100*time.Millisecond
	sum := mustRun(t, cfg)
	if sum.Calls != 3 || !sum.OK() {
		t.Fatalf("summary %+v, want 3 calls answered 200", sum)
	}
	reqs := g.requests()
	for i := 1; i < len(reqs); i++ {
		if d := reqs[i].receivedAt.Sub(reqs[i-1].answeredAt); d < 100*time.Millisecond {
			t.Errorf("call %d arrived %v after call %d was answered, want at least 100ms", i, d, i-1)
		}
	}

	// No wait after the last answer: one call with a gap of a second ends well before the second.
	cfg = g.config(1)
	cfg.Gap = time.Second
	if sum := mustRun(t, cfg); sum.Elapsed >= time.Second {
		t.Errorf("one call with a 1s gap took %v, want no wait after the last answer", sum.Elapsed)
	}
}

func TestRunFresh(t *testing.T) {
	systems := func(fresh bool) []string {
		g := newGateway(t)
		cfg := g.config(4)
		cfg.Signatures, cfg.Fresh = 2, fresh
		mustRun(t, cfg)
		var out []string
		for _, r := range g.requests() {
			out = append(out, r.system)
		}
		return out
	}
	a, b := systems(true), systems(true)
	for i := range a {
		if a[i] == b[i] {
			t.Errorf("fresh runs: call %d sent the same static text twice", i)
		}
		if a[i] == StaticText("", i%2, 50) {
			t.Errorf("fresh run: call %d sent the unsalted static text", i)
		}
	}
	if a[0] != a[2] || a[1] != a[3] || a[0] == a[1] {
		t.Errorf("fresh run: each signature's text must repeat across its calls and differ from the other's")
	}
	c, d := systems(false), systems(false)
	if strings.Join(c, "|") != strings.Join(d, "|") {
		t.Errorf("runs without Fresh sent different static texts")
	}
}

func TestRunCountsStatuses(t *testing.T) {
	g := newGateway(t)
	g.answer = func(n int) int {
		if n%3 == 0 {
			return http.StatusInternalServerError
		}
		return http.StatusOK
	}
	sum := mustRun(t, g.config(9))
	if sum.Calls != 9 || sum.Statuses[200] != 6 || sum.Statuses[500] != 3 || len(sum.Statuses) != 2 || sum.Errors != 0 {
		t.Fatalf("summary %+v, want 6 answered 200 and 3 answered 500", sum)
	}
	if sum.OK() {
		t.Errorf("OK() is true with 500s")
	}

	// A gateway that refuses connections: a port that was just free.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := "http://" + ln.Addr().String()
	_ = ln.Close()
	cfg := g.config(4)
	cfg.Gateway, cfg.Parallel = dead, 2
	sum = mustRun(t, cfg)
	if sum.Calls != 4 || sum.Errors != 4 || len(sum.Statuses) != 0 || sum.FirstErr == "" || sum.OK() {
		t.Fatalf("summary %+v, want 4 errors with a first error", sum)
	}
	if strings.Contains(sum.FirstErr, cfg.Key) {
		t.Errorf("first error %q shows the key", sum.FirstErr)
	}
}

func TestRunChecksConfig(t *testing.T) {
	g := newGateway(t)
	for _, tc := range []struct {
		name string
		edit func(*Config)
		want string
	}{
		{"ftp gateway", func(c *Config) { c.Gateway = "ftp://x" }, "traffic: --gateway must be an http or https URL"},
		{"no host", func(c *Config) { c.Gateway = "http://" }, "traffic: --gateway must be an http or https URL"},
		{"empty key", func(c *Config) { c.Key = "" }, "traffic: --key is required"},
		{"empty op", func(c *Config) { c.Op = "" }, "traffic: --op is required"},
		{"no calls", func(c *Config) { c.Calls = 0 }, "traffic: --calls must be at least 1"},
		{"negative signatures", func(c *Config) { c.Signatures = -1 }, "traffic: --signatures cannot be negative"},
		{"negative parallel", func(c *Config) { c.Parallel = -1 }, "traffic: --parallel cannot be negative"},
		{"negative static", func(c *Config) { c.StaticTokens = -1 }, "traffic: --static-tokens cannot be negative"},
		{"negative dynamic", func(c *Config) { c.DynamicTokens = -1 }, "traffic: --dynamic-tokens cannot be negative"},
		{"negative gap", func(c *Config) { c.Gap = -time.Second }, "traffic: --gap cannot be negative"},
		// The endpoint is the gateway with /v1/chat/completions added: a query or a fragment would swallow it.
		{"query in gateway", func(c *Config) { c.Gateway += "/?x=1" }, "traffic: --gateway cannot have a query or a fragment"},
		{"fragment in gateway", func(c *Config) { c.Gateway += "#top" }, "traffic: --gateway cannot have a query or a fragment"},
		// A header cannot carry them: every call would fail as a transport error.
		{"control in key", func(c *Config) { c.Key = "sk-test\n" }, "traffic: --key has a control character"},
		{"control in op", func(c *Config) { c.Op = "support.reply\r" }, "traffic: --op has a control character"},
		{"control in tenant", func(c *Config) { c.Tenant = "t\x7f" }, "traffic: --tenant has a control character"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := g.config(2)
			tc.edit(&cfg)
			_, err := Run(context.Background(), cfg)
			if err == nil || err.Error() != tc.want {
				t.Errorf("error %v, want %q", err, tc.want)
			}
		})
	}
	if n := len(g.requests()); n != 0 {
		t.Errorf("%d requests sent by invalid configs, want 0", n)
	}
}

func TestRunNoRedirects(t *testing.T) {
	target := newGateway(t)
	g := newGateway(t)
	g.location = target.URL + "/v1/chat/completions"
	g.answer = func(int) int { return http.StatusTemporaryRedirect }
	sum := mustRun(t, g.config(3))
	if sum.Calls != 3 || sum.Statuses[http.StatusTemporaryRedirect] != 3 || len(sum.Statuses) != 1 || sum.OK() {
		t.Fatalf("summary %+v, want 3 calls answered 307", sum)
	}
	if n := len(target.requests()); n != 0 {
		t.Errorf("the redirect target got %d requests, want 0", n)
	}
}

func TestDefaultClientIgnoresProxyEnv(t *testing.T) {
	// A proxy from HTTP_PROXY or HTTPS_PROXY would see each call's key.
	if tr := defaultClient(1).Transport.(*http.Transport); tr.Proxy != nil {
		t.Error("the default client's transport takes a proxy")
	}
}

func TestRunStopsWhenContextEnds(t *testing.T) {
	g := newGateway(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g.answer = func(n int) int {
		if n == 3 {
			// With 2 workers, the third call goes out only after one answer was read and counted. The other
			// worker's call and the third may or may not get their answers before the cut.
			cancel()
		}
		return http.StatusOK
	}
	cfg := g.config(1000)
	cfg.Parallel = 2
	sum, err := Run(ctx, cfg)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error %v, want context.Canceled", err)
	}
	if sum.Calls < 1 || sum.Calls > 4 || sum.Errors != 0 || sum.Statuses[200] != sum.Calls {
		t.Errorf("summary %+v, want 1 to 4 calls answered 200 and none cut off counted", sum)
	}
}

func TestTexts(t *testing.T) {
	if len(syllables) != 64 {
		t.Errorf("%d syllables, want 64", len(syllables))
	}
	if StaticText("", 0, 0) != "" {
		t.Errorf("a static text of 0 tokens is not empty")
	}
	if a, b := StaticText("", 3, 100), StaticText("", 3, 100); a != b || len(a) != 400 {
		t.Errorf("StaticText is not repeatable or not 400 bytes: %d and %d bytes", len(a), len(b))
	}
	if StaticText("", 0, 100) == StaticText("", 1, 100) || StaticText("", 0, 100) == StaticText("abcd", 0, 100) {
		t.Errorf("signatures or salts give the same static text")
	}
	if got := DynamicText("", 7, 1); got != "Request 7." {
		t.Errorf("DynamicText of 1 token %q, want the bare prefix", got)
	}
	if got := DynamicText("", 12, 10); len(got) != 40 || !strings.HasPrefix(got, "Request 12. ") {
		t.Errorf("DynamicText %q, want 40 bytes starting Request 12.", got)
	}
}
