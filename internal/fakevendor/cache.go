// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// The fake's own prompt cache plays a vendor's: a call whose prompt starts like a recent one reads that start
// from the cache, and the answer's usage reports the reads and the writes. It is written here and imports
// nothing from bobr's own simulator, so a test checks bobr's predictions against a cache bobr cannot see
// inside, as with a real vendor. docs/fake-vendor.md describes it.

func init() {
	addControl("cache", controlCache)
	addFlags(cacheFlags)
	onClose = append(onClose, func(v *Vendor) { caches.Delete(v) })
}

// CacheConfig is the fake vendor's own prompt cache. The zero value is off.
type CacheConfig struct {
	Mode        string        // "auto" or "breakpoints"; "" is off
	BlockTokens int           // auto mode: tokens per block; 0 means 128
	MinTokens   int           // the shortest prefix cached; 0 means 1024
	TTL         time.Duration // an entry's life, renewed by each read; 0 means 5m
	LongTTL     time.Duration // breakpoints mode: the life of a block marked "ttl": "1h"; 0 means 1h
	Replicas    int           // separate caches; 0 means 1
	Affinity    string        // "sticky" ("" too) or "random"
}

// CacheStats is what GET /_fake/cache answers.
type CacheStats struct {
	Mode            string  `json:"mode"` // "off" when the cache is off
	Replicas        int     `json:"replicas"`
	Requests        int     `json:"requests"` // answers whose usage the cache gave
	PromptTokens    int     `json:"prompt_tokens"`
	ReadTokens      int     `json:"read_tokens"`
	WriteTokens     int     `json:"write_tokens"`
	WriteLongTokens int     `json:"write_long_tokens"`
	ReadShare       float64 `json:"read_share"` // ReadTokens / PromptTokens; 0 when no tokens
}

// caches holds each vendor's cache slot, made by its first SetCache with a mode: *Vendor -> *cacheSlot. The
// slot holds nil while the cache is off, so the hooks that first SetCache installed then do nothing. Close drops
// the vendor's slot.
var caches sync.Map

type cacheSlot = atomic.Pointer[promptCache]

// promptCache is one vendor's cache: one map of entries per replica, and the totals of what it reported.
type promptCache struct {
	cfg CacheConfig // with the defaults filled

	mu       sync.Mutex
	now      func() time.Time // the write time; tests replace it
	replicas []map[[32]byte]*cacheEntry
	rng      *rand.Rand // picks a replica; nil until the first draw after SetCache or a reset
	stats    CacheStats // the counts only; CacheStats adds the mode, the replicas and the share
	served   int        // requests since the last sweep of expired entries
}

// cacheEntry is one cached prefix, keyed by its hash.
type cacheEntry struct {
	writtenAt, expiry time.Time
	ttl               time.Duration
}

// cacheMark is what a block's cache_control asks for.
type cacheMark uint8

const (
	markNone cacheMark = iota
	markShort
	markLong
)

// cacheChatPatterns are the route patterns whose answers the cache fills.
var cacheChatPatterns = map[string]bool{"/v1/chat/completions": true, "/v1/messages": true}

// sweepEvery is how many requests pass between two sweeps of expired entries.
const sweepEvery = 1000

// lookback is how many blocks before a marked one a breakpoints read also checks, as Anthropic does.
const lookback = 20

// SetCache turns the fake's prompt cache on (or off with the zero config), empties it and zeroes its
// totals. Call it before the first request, as for Key.
func (v *Vendor) SetCache(c CacheConfig) error {
	if err := c.check(); err != nil {
		return err
	}
	if c.Mode == "" {
		if s, ok := caches.Load(v); ok {
			s.(*cacheSlot).Store(nil)
		}
		return nil
	}
	c.BlockTokens = cmp.Or(c.BlockTokens, 128)
	c.MinTokens = cmp.Or(c.MinTokens, 1024)
	c.TTL = cmp.Or(c.TTL, 5*time.Minute)
	c.LongTTL = cmp.Or(c.LongTTL, time.Hour)
	c.Replicas = cmp.Or(c.Replicas, 1)
	c.Affinity = cmp.Or(c.Affinity, "sticky")
	pc := &promptCache{cfg: c, now: func() time.Time { return time.Now().UTC() }}
	pc.empty()

	s, loaded := caches.LoadOrStore(v, new(cacheSlot))
	slot := s.(*cacheSlot)
	slot.Store(pc)
	if loaded {
		return nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	prev := v.UsageFor
	v.UsageFor = func(req Request) *Usage { return cacheUsage(v, slot.Load(), prev, req) }
	v.OnReset = append(v.OnReset, func() {
		if pc := slot.Load(); pc != nil {
			pc.mu.Lock()
			defer pc.mu.Unlock()
			pc.empty()
			pc.rng = nil
		}
	})
	return nil
}

// CacheStats returns the totals since the cache was set or last cleared.
func (v *Vendor) CacheStats() CacheStats {
	pc := cacheOf(v)
	if pc == nil {
		return CacheStats{Mode: "off"}
	}
	pc.mu.Lock()
	defer pc.mu.Unlock()
	st := pc.stats
	st.Mode, st.Replicas = pc.cfg.Mode, pc.cfg.Replicas
	if st.PromptTokens > 0 {
		st.ReadShare = float64(st.ReadTokens) / float64(st.PromptTokens)
	}
	return st
}

// ClearCache empties the cache and zeroes its totals, as DELETE /_fake/cache does.
func (v *Vendor) ClearCache() {
	if pc := cacheOf(v); pc != nil {
		pc.mu.Lock()
		defer pc.mu.Unlock()
		pc.empty()
	}
}

// cacheOf returns v's cache, or nil when it is off.
func cacheOf(v *Vendor) *promptCache {
	if s, ok := caches.Load(v); ok {
		return s.(*cacheSlot).Load()
	}
	return nil
}

// maxReplicas is the most replicas a cache may have: each one is a map made up front, so a huge count would
// use up memory before the first request.
const maxReplicas = 1024

// check refuses a mode, an affinity or a negative number the cache does not know, a BlockTokens so large
// that its bytes overflow the block loop in serve, and more than maxReplicas replicas.
func (c CacheConfig) check() error {
	if c.Mode != "" && c.Mode != "auto" && c.Mode != "breakpoints" {
		return fmt.Errorf("fakevendor: cache mode must be auto or breakpoints, got %q", c.Mode)
	}
	if c.Affinity != "" && c.Affinity != "sticky" && c.Affinity != "random" {
		return fmt.Errorf("fakevendor: affinity must be sticky or random, got %q", c.Affinity)
	}
	for _, n := range []struct {
		name  string
		value int64
	}{{"BlockTokens", int64(c.BlockTokens)}, {"MinTokens", int64(c.MinTokens)}, {"Replicas", int64(c.Replicas)},
		{"TTL", int64(c.TTL)}, {"LongTTL", int64(c.LongTTL)}} {
		if n.value < 0 {
			return fmt.Errorf("fakevendor: cache %s cannot be negative", n.name)
		}
	}
	if c.BlockTokens > math.MaxInt32 {
		return fmt.Errorf("fakevendor: cache BlockTokens %d is too large", c.BlockTokens)
	}
	if c.Replicas > maxReplicas {
		return fmt.Errorf("fakevendor: cache Replicas %d is too large, at most %d", c.Replicas, maxReplicas)
	}
	return nil
}

// empty drops every entry and zeroes the totals. The caller holds mu, or owns pc alone.
func (pc *promptCache) empty() {
	pc.replicas = make([]map[[32]byte]*cacheEntry, pc.cfg.Replicas)
	for i := range pc.replicas {
		pc.replicas[i] = map[[32]byte]*cacheEntry{}
	}
	pc.stats, pc.served = CacheStats{}, 0
}

// cacheUsage is the UsageFor of a vendor with a cache slot: the usage pc gives a chat or messages request,
// else what prev gives.
func cacheUsage(v *Vendor, pc *promptCache, prev func(Request) *Usage, req Request) *Usage {
	usePrev := func() *Usage {
		if prev == nil {
			return nil
		}
		return prev(req)
	}
	if pc == nil || !cacheChatPatterns[req.Pattern] {
		return usePrev()
	}
	p, ok := readPrompt(req)
	if !ok {
		return usePrev()
	}
	u := &Usage{Completion: 5}
	if base := usePrev(); base != nil {
		c := *base
		u = &c
	}
	got := pc.serve(p, req.ReceivedAt, v.Seed)
	u.Prompt, u.Cached, u.CacheWrite, u.CacheWriteLong = got.Prompt, got.Cached, got.CacheWrite, got.CacheWriteLong
	return u
}

// cachePrompt is a request's prompt as the cache sees it: the blocks' bytes joined, where each block ends,
// and the mark each block carries.
type cachePrompt struct {
	model string
	key   string // the affinity key: the body's prompt_cache_key, else the x-session-affinity header
	text  []byte
	ends  []int
	marks []cacheMark
}

func (p *cachePrompt) add(b string, mark cacheMark) {
	p.text = append(p.text, b...)
	p.ends = append(p.ends, len(p.text))
	p.marks = append(p.marks, mark)
}

// readPrompt builds the prompt of a chat or messages body: each tool, the system text (one block, or one per
// element of an array), then each message (one block per element of an array content, else one block of the
// message without its role), each message block led by its role. A block's bytes leave out its cache_control,
// so adding or moving a marker never changes them. ok is false for a body that is not a JSON object.
func readPrompt(req Request) (p cachePrompt, ok bool) {
	in, ok := decodeNumbers(req.Body).(map[string]any)
	if !ok {
		return cachePrompt{}, false
	}
	p.model, _ = in["model"].(string)
	p.key, _ = in["prompt_cache_key"].(string)
	if p.key == "" {
		p.key = req.Header.Get("x-session-affinity")
	}
	for _, tool := range elements(in["tools"]) {
		p.add(canonical(tool))
	}
	if s, isText := in["system"].(string); isText {
		p.add("system\x00"+s, markNone)
	} else {
		for _, part := range elements(in["system"]) {
			p.add(canonical(part))
		}
	}
	for _, m := range elements(in["messages"]) {
		msg, _ := m.(map[string]any)
		role, _ := msg["role"].(string)
		if parts, isArray := msg["content"].([]any); isArray {
			for _, part := range parts {
				b, mark := canonical(part)
				p.add(role+"\x00"+b, mark)
			}
			continue
		}
		delete(msg, "role")
		b, mark := canonical(m)
		p.add(role+"\x00"+b, mark)
	}
	if cc, set := in["cache_control"]; set && cc != nil && len(p.marks) > 0 {
		last := len(p.marks) - 1
		p.marks[last] = max(p.marks[last], markOf(cc))
	}
	return p, true
}

// decodeNumbers decodes JSON keeping numbers as written; nil for a body that is not JSON.
func decodeNumbers(b []byte) any {
	if !json.Valid(b) {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	_ = dec.Decode(&v)
	return v
}

// elements is an array's elements; any other value but null is one element.
func elements(v any) []any {
	switch v := v.(type) {
	case nil:
		return nil
	case []any:
		return v
	}
	return []any{v}
}

// canonical is a decoded JSON element as one block: its JSON with sorted keys and without its cache_control
// key, then a newline; mark is what that cache_control asked for.
func canonical(v any) (string, cacheMark) {
	mark := markNone
	if obj, isObject := v.(map[string]any); isObject {
		if cc, set := obj["cache_control"]; set {
			mark = markOf(cc)
			delete(obj, "cache_control")
		}
	}
	b, _ := json.Marshal(v)
	return string(b) + "\n", mark
}

// markOf reads a cache_control value: "ttl": "1h" is the long lifetime, null is none, anything else the short.
func markOf(cc any) cacheMark {
	if cc == nil {
		return markNone
	}
	if obj, isObject := cc.(map[string]any); isObject && obj["ttl"] == "1h" {
		return markLong
	}
	return markShort
}

// tokensOf is the tokens of n bytes of prompt: one per 4 bytes, rounded up.
func tokensOf(n int) int { return (n + 3) / 4 }

// prefixHashes is the SHA-256 of the model, a zero byte and text[:end] for each end, ascending.
func prefixHashes(model string, text []byte, ends []int) [][32]byte {
	h := sha256.New()
	h.Write([]byte(model))
	h.Write([]byte{0})
	out := make([][32]byte, len(ends))
	at := 0
	for i, end := range ends {
		h.Write(text[at:end])
		at = end
		copy(out[i][:], h.Sum(nil))
	}
	return out
}

// serve reads p from the cache as it stood at t, when the request arrived, then writes p's prefixes at now,
// when the answer goes out, and counts the usage it reports. seed seeds the replica draw.
func (pc *promptCache) serve(p cachePrompt, t time.Time, seed int64) Usage {
	cfg := pc.cfg
	ends := p.ends
	if cfg.Mode == "auto" {
		size := cfg.BlockTokens * 4
		ends = nil
		for end := size; end <= len(p.text); end += size {
			ends = append(ends, end)
		}
	}
	hashes := prefixHashes(p.model, p.text, ends)
	u := Usage{Prompt: tokensOf(len(p.text))}

	pc.mu.Lock()
	defer pc.mu.Unlock()
	now := pc.now()
	m := pc.replicas[pc.replica(p.key, seed)]
	if cfg.Mode == "auto" {
		k := 0
		for k < len(hashes) && m[hashes[k]].live(t) {
			k++
		}
		if read := k * cfg.BlockTokens; read >= cfg.MinTokens {
			u.Cached = read
			for _, h := range hashes[:k] {
				m[h].renew(t)
			}
		}
		if u.Prompt >= cfg.MinTokens {
			for _, h := range hashes {
				write(m, h, now, cfg.TTL)
			}
			u.CacheWrite = max(0, len(hashes)*cfg.BlockTokens-u.Cached)
		}
	} else {
		hit := -1 // the block whose prefix the read takes
		for i, mark := range p.marks {
			if mark == markNone {
				continue
			}
			for j := i; j >= 0 && j > i-lookback; j-- {
				if m[hashes[j]].live(t) {
					hit = max(hit, j)
					break
				}
			}
		}
		if hit >= 0 && tokensOf(ends[hit]) >= cfg.MinTokens {
			u.Cached = tokensOf(ends[hit])
			m[hashes[hit]].renew(t)
		}
		done := u.Cached
		for i, mark := range p.marks {
			tokens := tokensOf(ends[i])
			if mark == markNone || tokens < cfg.MinTokens {
				continue
			}
			ttl := cfg.TTL
			if mark == markLong {
				ttl = cfg.LongTTL
			}
			if tokens > done {
				if mark == markLong {
					u.CacheWriteLong += tokens - done
				} else {
					u.CacheWrite += tokens - done
				}
				done = tokens
			}
			write(m, hashes[i], now, ttl)
		}
	}

	pc.stats.Requests++
	pc.stats.PromptTokens += u.Prompt
	pc.stats.ReadTokens += u.Cached
	pc.stats.WriteTokens += u.CacheWrite
	pc.stats.WriteLongTokens += u.CacheWriteLong
	if pc.served++; pc.served >= sweepEvery {
		pc.served = 0
		for _, r := range pc.replicas {
			for h, e := range r {
				if !e.expiry.After(t) {
					delete(r, h)
				}
			}
		}
	}
	return u
}

// replica picks the replica a request goes to: the only one; with sticky affinity and a key, the key's
// FNV-1a hash modulo the replicas; else a draw from the random source. The caller holds mu.
func (pc *promptCache) replica(key string, seed int64) int {
	n := pc.cfg.Replicas
	if n == 1 {
		return 0
	}
	if key != "" && pc.cfg.Affinity == "sticky" {
		h := fnv.New64a()
		h.Write([]byte(key))
		return int(h.Sum64() % uint64(n))
	}
	if pc.rng == nil {
		if seed == 0 {
			seed = 1
		}
		pc.rng = rand.New(rand.NewPCG(uint64(seed), 0))
	}
	return pc.rng.IntN(n)
}

// live reports whether e exists and holds at t: written at or before t, and not yet expired.
func (e *cacheEntry) live(t time.Time) bool {
	return e != nil && !t.Before(e.writtenAt) && t.Before(e.expiry)
}

// renew extends a live entry read at t to at least t plus its life.
func (e *cacheEntry) renew(t time.Time) {
	if end := t.Add(e.ttl); end.After(e.expiry) {
		e.expiry = end
	}
}

// write stores h at now with life ttl: a live entry keeps its start and takes the later expiry and the longer
// life; anything else is replaced.
func write(m map[[32]byte]*cacheEntry, h [32]byte, now time.Time, ttl time.Duration) {
	e := m[h]
	if !e.live(now) {
		m[h] = &cacheEntry{writtenAt: now, expiry: now.Add(ttl), ttl: ttl}
		return
	}
	if end := now.Add(ttl); end.After(e.expiry) {
		e.expiry = end
	}
	e.ttl = max(e.ttl, ttl)
}

// cacheFlags defines the cache's command flags.
func cacheFlags(fs *flag.FlagSet) func(v *Vendor) error {
	mode := fs.String("cache", "", "turns on the fake's own prompt cache: auto (every whole block, as OpenAI) or breakpoints (marked blocks, as Anthropic)")
	block := fs.Int("cache-block", 128, "auto mode: the tokens in one cached block")
	minTokens := fs.Int("cache-min", 1024, "the shortest prefix, in tokens, the cache keeps")
	ttl := fs.Duration("cache-ttl", 5*time.Minute, "a cache entry's life, renewed by each read; in breakpoints mode, that of a block marked without \"ttl\": \"1h\"")
	longTTL := fs.Duration("cache-long-ttl", time.Hour, "breakpoints mode: the life of a block marked \"ttl\": \"1h\"")
	replicas := fs.Int("replicas", 1, "the replicas, each with its own prompt cache, at most 1024")
	affinity := fs.String("affinity", "sticky", "how a call picks its replica: sticky by its prompt_cache_key, random ignores the key")
	return func(v *Vendor) error {
		if *mode == "" {
			var given bool
			fs.Visit(func(f *flag.Flag) {
				switch f.Name {
				case "cache-block", "cache-min", "cache-ttl", "cache-long-ttl", "replicas", "affinity":
					given = true
				}
			})
			if given {
				return errors.New("fakevendor: -cache-block, -cache-min, -cache-ttl, -cache-long-ttl, -replicas and -affinity need -cache")
			}
			return nil
		}
		return v.SetCache(CacheConfig{Mode: *mode, BlockTokens: *block, MinTokens: *minTokens, TTL: *ttl,
			LongTTL: *longTTL, Replicas: *replicas, Affinity: *affinity})
	}
}

// controlCache is /_fake/cache: GET answers the totals, DELETE empties the cache and zeroes them.
func controlCache(v *Vendor, w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET":
		writeJSON(w, http.StatusOK, v.CacheStats())
	case "DELETE":
		v.ClearCache()
		writeJSON(w, http.StatusOK, v.CacheStats())
	default:
		w.Header().Set("Allow", "GET, DELETE")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "use GET or DELETE " + r.URL.Path})
	}
}
