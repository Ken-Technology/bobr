// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package traffic sends many chat calls through a bobr gateway, for the cache
// acceptance run: each prompt starts with one of a few long static texts (the
// part a vendor can cache) and ends with a short text unique to the call. The
// texts are invented words from a seeded random source, so the same config
// sends the same texts. It imports nothing from bobr: it is what a plain app
// would send.
package traffic

import (
	"bytes"
	"context"
	crand "crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Config is one run.
type Config struct {
	Gateway       string        // bobr's base URL, such as http://127.0.0.1:8080
	Key           string        // the bearer key
	Op            string        // X-Bobr-Operation
	Tenant        string        // X-Bobr-Tenant; "" sends none
	Signatures    int           // static texts; 0 means 1
	StaticTokens  int           // about this many tokens per static text (4 bytes a token)
	DynamicTokens int           // about this many tokens per dynamic text
	Calls         int           // calls in the run
	Parallel      int           // workers; 0 means 1
	Gap           time.Duration // each worker's wait after each answer
	Fresh         bool          // a random salt in the static texts
	Client        *http.Client  // nil means a client with a 120 s timeout
}

// Summary is what a run did.
type Summary struct {
	Calls    int           `json:"calls"`
	Elapsed  time.Duration `json:"elapsed"`
	Statuses map[int]int   `json:"statuses"` // HTTP status -> count
	Errors   int           `json:"errors"`   // calls with no HTTP answer
	FirstErr string        `json:"first_error,omitempty"`
}

// OK reports whether every call answered 2xx.
func (s Summary) OK() bool {
	if s.Errors > 0 {
		return false
	}
	for status, n := range s.Statuses {
		if n > 0 && (status < 200 || status > 299) {
			return false
		}
	}
	return true
}

// bytesPerToken is how many bytes of text count as one token.
const bytesPerToken = 4

// Run sends cfg.Calls calls and waits for them. It stops early, with what it has, when ctx ends.
//
// Call i (from 0) carries static text i mod cfg.Signatures as its system message and dynamic text i as its
// user message. Run returns an error without sending anything when cfg is not valid, and the summary so far
// with ctx.Err() when ctx ends before every call is made; a call cut off by ctx is not counted.
func Run(ctx context.Context, cfg Config) (Summary, error) {
	endpoint, err := cfg.check()
	if err != nil {
		return Summary{}, err
	}
	signatures, parallel := max(cfg.Signatures, 1), max(cfg.Parallel, 1)
	parallel = min(parallel, cfg.Calls)
	salt := ""
	if cfg.Fresh {
		b := make([]byte, 8)
		_, _ = crand.Read(b)
		salt = hex.EncodeToString(b)
	}
	statics := make([]string, signatures)
	for sig := range statics {
		statics[sig] = StaticText(salt, sig, cfg.StaticTokens)
	}
	client := cfg.Client
	if client == nil {
		client = defaultClient(parallel)
		defer client.CloseIdleConnections()
	}

	sum := Summary{Statuses: map[int]int{}}
	var mu sync.Mutex
	var next atomic.Int64
	var wg sync.WaitGroup
	start := time.Now()
	for range parallel {
		wg.Go(func() {
			for ctx.Err() == nil {
				i := int(next.Add(1) - 1)
				if i >= cfg.Calls {
					return
				}
				body := chatBody(statics[i%signatures], DynamicText(salt, i, cfg.DynamicTokens))
				status, err := send(ctx, client, endpoint, cfg, body)
				if err != nil && ctx.Err() != nil {
					return // cut off by ctx: not counted
				}
				mu.Lock()
				sum.Calls++
				if err != nil {
					sum.Errors++
					if sum.FirstErr == "" {
						sum.FirstErr = err.Error()
					}
				} else {
					sum.Statuses[status]++
				}
				mu.Unlock()
				if cfg.Gap > 0 && int(next.Load()) < cfg.Calls && !sleep(ctx, cfg.Gap) {
					return
				}
			}
		})
	}
	wg.Wait()
	sum.Elapsed = time.Since(start)
	if sum.Calls < cfg.Calls {
		return sum, ctx.Err()
	}
	return sum, nil
}

// defaultClient is the client Run uses when Config.Client is nil: a 120 s timeout, and parallel idle connections
// kept to the gateway.
// The tool sends only to the gateway it is given: no proxy from the environment, which could carry the key
// elsewhere, and no redirects, so a 3xx is counted as an answer.
func defaultClient(parallel int) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.MaxIdleConnsPerHost = parallel
	return &http.Client{Timeout: 120 * time.Second, Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// check validates cfg and returns the chat completions URL.
func (cfg Config) check() (string, error) {
	u, err := url.Parse(cfg.Gateway)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("traffic: --gateway must be an http or https URL")
	}
	if strings.ContainsAny(cfg.Gateway, "?#") {
		return "", errors.New("traffic: --gateway cannot have a query or a fragment")
	}
	for _, f := range []struct{ flag, value string }{{"key", cfg.Key}, {"op", cfg.Op}, {"tenant", cfg.Tenant}} {
		if hasControl(f.value) {
			return "", fmt.Errorf("traffic: --%s has a control character", f.flag)
		}
	}
	switch {
	case cfg.Key == "":
		return "", errors.New("traffic: --key is required")
	case cfg.Op == "":
		return "", errors.New("traffic: --op is required")
	case cfg.Calls < 1:
		return "", errors.New("traffic: --calls must be at least 1")
	case cfg.Signatures < 0:
		return "", errors.New("traffic: --signatures cannot be negative")
	case cfg.Parallel < 0:
		return "", errors.New("traffic: --parallel cannot be negative")
	case cfg.StaticTokens < 0:
		return "", errors.New("traffic: --static-tokens cannot be negative")
	case cfg.DynamicTokens < 0:
		return "", errors.New("traffic: --dynamic-tokens cannot be negative")
	case cfg.Gap < 0:
		return "", errors.New("traffic: --gap cannot be negative")
	}
	return strings.TrimRight(cfg.Gateway, "/") + "/v1/chat/completions", nil
}

// hasControl reports whether s has a byte below 0x20 or 0x7f, which a header value cannot carry.
func hasControl(s string) bool {
	for i := range len(s) {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// message is one chat message of a request body.
type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// chatBody is the JSON body of one call: the system message when static is not "", then the user message.
// No model, prompt_cache_key or stream: bobr picks the model from the operation.
func chatBody(static, dynamic string) []byte {
	var in struct {
		Messages []message `json:"messages"`
	}
	if static != "" {
		in.Messages = append(in.Messages, message{Role: "system", Content: static})
	}
	in.Messages = append(in.Messages, message{Role: "user", Content: dynamic})
	b, _ := json.Marshal(in) // strings only: it cannot fail
	return b
}

// send makes one call and returns its HTTP status, or an error when it got no whole answer.
func send(ctx context.Context, client *http.Client, endpoint string, cfg Config, body []byte) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.Key)
	req.Header.Set("X-Bobr-Operation", cfg.Op)
	if cfg.Tenant != "" {
		req.Header.Set("X-Bobr-Tenant", cfg.Tenant)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		return 0, fmt.Errorf("read the answer to a %d: %w", resp.StatusCode, err)
	}
	return resp.StatusCode, nil
}

// sleep waits d, or until ctx ends: false means ctx ended.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// StaticText and DynamicText are the texts a run sends: static text sig of a run with salt, and the
// dynamic text of call i. salt is "" without --fresh.
//
// A static text is exactly 4*tokens bytes of invented words; 0 tokens give "". The same salt, sig and tokens
// always give the same text, and different sigs give different texts.
func StaticText(salt string, sig, tokens int) string {
	return words(seed(salt+"/static/"+strconv.Itoa(sig)), bytesPerToken*tokens)
}

// DynamicText is "Request <call>. " and invented words, 4*tokens bytes in all. It is never shorter than
// "Request <call>.", so each call's text stays unique when tokens is too small to hold more.
func DynamicText(salt string, call, tokens int) string {
	prefix := fmt.Sprintf("Request %d. ", call)
	n := bytesPerToken*tokens - len(prefix)
	if n <= 0 {
		return strings.TrimSuffix(prefix, " ")
	}
	return prefix + words(seed(salt+"/dynamic/"+strconv.Itoa(call)), n)
}

// seed is the FNV-1a hash of s.
func seed(s string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))
	return h.Sum64()
}

// syllables are the invented syllables words are made of. Every one is ASCII, so a text cut at any byte is
// still valid UTF-8.
var syllables = [...]string{
	"ka", "lo", "mira", "ne", "tu", "sa", "vel", "po",
	"ri", "da", "ben", "fo", "gu", "hal", "ji", "ko",
	"lun", "me", "nor", "pe", "quo", "ras", "si", "tor",
	"ul", "va", "wen", "xi", "yo", "zan", "ab", "cel",
	"dor", "em", "fin", "gol", "hu", "is", "jun", "kel",
	"lim", "mo", "nul", "ob", "pra", "qua", "ren", "sol",
	"tam", "ur", "vu", "wor", "yel", "zi", "bri", "cra",
	"dre", "fla", "glo", "kri", "plo", "stu", "tri", "vo",
}

// words is n bytes of invented words drawn from a random source seeded with seed: two or three syllables a
// word, joined by spaces, cut to exactly n bytes.
func words(seed uint64, n int) string {
	if n <= 0 {
		return ""
	}
	r := rand.New(rand.NewPCG(seed, 0))
	var b strings.Builder
	b.Grow(n + 16)
	for b.Len() < n {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		for range 2 + r.IntN(2) {
			b.WriteString(syllables[r.IntN(len(syllables))])
		}
	}
	return b.String()[:n]
}
