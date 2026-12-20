// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
)

// Rules are standing answers: a request the reply queue does not answer takes the answer of the first rule it
// matches, before the default. A rule never runs out. docs/fake-vendor.md describes them.

func init() {
	addControl("rules", controlRules)
	addFlags(func(fs *flag.FlagSet) func(v *Vendor) error {
		file := fs.String("rules", "", "a JSON file of rules, as PUT /_fake/rules takes them, loaded at start; POST /_fake/reset brings them back")
		seed := fs.Int64("seed", 1, "seeds the draw that picks which answers of a rule with a flip use its text, and the cache's replica draw; 0 means 1")
		return func(v *Vendor) error {
			v.Seed = *seed
			if *file == "" {
				return nil
			}
			rules, err := readRules(*file)
			if err != nil {
				return fmt.Errorf("-rules %s: %w", *file, err)
			}
			v.mu.Lock()
			defer v.mu.Unlock()
			rs := v.ruleSet()
			rs.start, rs.list = rules, slices.Clone(rules)
			return nil
		}
	})
}

// Rule is a standing answer: its Reply answers every request that meets each condition the rule sets, for as
// long as the rule is in place. A rule that sets no condition matches every request. The Reply's own Path and
// Contains are not used: the rule's Path and Contains are its conditions.
type Rule struct {
	Reply
	Path     string            // the request's path is exactly this
	Model    string            // the JSON body's "model" is exactly this
	Contains string            // a string value anywhere in the JSON body contains this, case-sensitive; for a body that is not JSON, its text does
	Fields   map[string]string // each named top-level body field is present and, read as text (a JSON string's value, else its JSON with an object's keys sorted), equals the value
	Flip     *Flip             // when set, a share of the rule's answers use another text
}

// Flip makes a share of a rule's answers use another text, as a model that is sometimes wrong does. Whether
// an answer flips is drawn from Vendor.Seed, the request and how many times the fake drew for that same
// request before (ruleState.draw), so it does not depend on the order in which requests sent at once arrive.
type Flip struct {
	Share float64 // 0 to 1
	Text  string  // used in place of the Reply's Text
}

// ruleState is the rules a vendor answers by.
type ruleState struct {
	list  []Rule
	start []Rule           // what -rules loaded; POST /_fake/reset brings them back
	drawn map[[32]byte]int // the draws made for each request (sha256 of its path and body) since the start or a reset
}

// SetRules replaces the rules; an empty list clears them. POST /_fake/reset brings back the rules the vendor
// started with: those of the -rules flag, else none.
func (v *Vendor) SetRules(rules []Rule) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.ruleSet().list = slices.Clone(rules)
}

// ruleSet returns v's rules, made on first use with the reset hook that brings back the start rules. The
// caller holds mu.
func (v *Vendor) ruleSet() *ruleState {
	if v.rules == nil {
		v.rules = &ruleState{}
		v.OnReset = append(v.OnReset, func() {
			v.mu.Lock()
			defer v.mu.Unlock()
			v.rules.list, v.rules.drawn = slices.Clone(v.rules.start), nil
		})
	}
	return v.rules
}

// rule returns the answer of the first rule a request on path with body b matches. The caller holds mu.
func (v *Vendor) rule(path string, b *body) (Reply, bool) {
	if v.rules == nil || len(v.rules.list) == 0 {
		return Reply{}, false
	}
	for _, r := range v.rules.list {
		if !r.matches(path, b) {
			continue
		}
		reply := r.Reply
		reply.Path, reply.Contains = "", ""
		if r.Flip != nil && v.rules.draw(v.Seed, path, b.raw) < r.Flip.Share {
			reply.Text = r.Flip.Text
		}
		return reply, true
	}
	return Reply{}, false
}

// draw returns a number in [0, 1) for the n-th draw (from 0) for a request on path with body raw since the
// start or a reset: read from sha256 of the seed, the request and n; seed 0 means 1. One random source shared
// by every request would hand its numbers out in the order requests arrive, and requests sent at once, such
// as an eval run's items, arrive in a different order on every run: the same request would flip on one fresh
// fake and not on the next. Drawn per request, each request gets the same numbers whatever arrives around it,
// and the repeats of one request still differ.
func (rs *ruleState) draw(seed int64, path string, raw []byte) float64 {
	if seed == 0 {
		seed = 1
	}
	h := sha256.New()
	h.Write([]byte(path))
	h.Write([]byte{0})
	h.Write(raw)
	var req [32]byte
	h.Sum(req[:0])
	if rs.drawn == nil {
		rs.drawn = map[[32]byte]int{}
	}
	n := rs.drawn[req]
	rs.drawn[req] = n + 1
	var in [8 + 32 + 8]byte
	binary.BigEndian.PutUint64(in[:8], uint64(seed))
	copy(in[8:40], req[:])
	binary.BigEndian.PutUint64(in[40:], uint64(n))
	sum := sha256.Sum256(in[:])
	return float64(binary.BigEndian.Uint64(sum[:8])>>11) / (1 << 53)
}

// body is a request body as the queue's Contains and the rules read it: parsed on first use, and only once.
type body struct {
	raw    []byte
	parsed bool
	json   bool
	value  any // the decoded JSON, with numbers as json.Number
}

// parse decodes b on its first call.
func (b *body) parse() {
	if !b.parsed {
		b.parsed = true
		b.value, b.json = decodeJSON(b.raw)
	}
}

// matches reports whether a request on path with body b meets each condition r sets. It parses b only when r
// has a condition on it.
func (r Rule) matches(path string, b *body) bool {
	if r.Path != "" && r.Path != path {
		return false
	}
	if r.Model == "" && r.Contains == "" && len(r.Fields) == 0 {
		return true
	}
	b.parse()
	obj, _ := b.value.(map[string]any)
	if r.Model != "" {
		if model, _ := obj["model"].(string); model != r.Model {
			return false
		}
	}
	if r.Contains != "" && !b.contains(r.Contains) {
		return false
	}
	for name, want := range r.Fields {
		value, ok := obj[name]
		if !ok || asText(value) != want {
			return false
		}
	}
	return true
}

// contains reports whether a string value anywhere in b, a JSON body, contains s, case-sensitive; for a body
// that is not JSON, whether its text does.
func (b *body) contains(s string) bool {
	b.parse()
	if b.json {
		return holds(b.value, s)
	}
	return bytes.Contains(b.raw, []byte(s))
}

// decodeJSON decodes raw, which must be exactly one JSON value, keeping each number as written (json.Number).
func decodeJSON(raw []byte) (any, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false
	}
	return v, true
}

// holds reports whether v, a decoded JSON value, has a string value anywhere in it that contains s.
func holds(v any, s string) bool {
	switch v := v.(type) {
	case string:
		return strings.Contains(v, s)
	case []any:
		return slices.ContainsFunc(v, func(e any) bool { return holds(e, s) })
	case map[string]any:
		for _, e := range v {
			if holds(e, s) {
				return true
			}
		}
	}
	return false
}

// asText reads a decoded JSON value as text: a string's value, else its compact JSON, with numbers as written
// and an object's keys sorted. A rule's field and a body's field are read the same way.
func asText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSuffix(out.String(), "\n")
}

// ruleEntry is a Rule as PUT /_fake/rules and the -rules file take it in JSON: an entry with conditions.
type ruleEntry struct {
	entry
	Model    string                     `json:"model"`
	Contains string                     `json:"contains"`
	Fields   map[string]json.RawMessage `json:"fields"`
	Flip     *struct {
		Share float64 `json:"share"`
		Text  string  `json:"text"`
	} `json:"flip"`
}

// rulesOf checks entries and makes them rules.
func rulesOf(entries []ruleEntry) ([]Rule, error) {
	if entries == nil {
		return nil, errors.New("null is not an array of rules")
	}
	rules := make([]Rule, 0, len(entries))
	for i, e := range entries {
		if e.Count != nil {
			return nil, fmt.Errorf("rule %d: count is for POST /_fake/script only; a rule never runs out", i)
		}
		path := e.Path
		e.Path = ""
		reply, err := e.reply(false)
		if err != nil {
			return nil, fmt.Errorf("rule %d: %w", i, err)
		}
		r := Rule{Reply: reply, Path: path, Model: e.Model, Contains: e.Contains}
		if len(e.Fields) > 0 {
			r.Fields = make(map[string]string, len(e.Fields))
			for name, raw := range e.Fields {
				value, _ := decodeJSON(raw) // raw is one JSON value: the entry decoded
				r.Fields[name] = asText(value)
			}
		}
		if e.Flip != nil {
			if e.Flip.Share < 0 || e.Flip.Share > 1 {
				return nil, fmt.Errorf("rule %d: flip.share %v is not 0 to 1", i, e.Flip.Share)
			}
			r.Flip = &Flip{Share: e.Flip.Share, Text: e.Flip.Text}
		}
		rules = append(rules, r)
	}
	return rules, nil
}

// readRules reads a -rules file: one JSON array of rules, checked as PUT /_fake/rules checks it.
func readRules(file string) ([]Rule, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	var entries []ruleEntry
	if err := dec.Decode(&entries); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("the file holds more than one JSON value")
	}
	return rulesOf(entries)
}

// controlRules is /_fake/rules: PUT replaces the rules with a JSON array of rules ([] clears them), GET lists
// them.
func controlRules(v *Vendor, w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET":
		v.mu.Lock()
		var list []Rule
		if v.rules != nil {
			list = slices.Clone(v.rules.list)
		}
		v.mu.Unlock()
		out := make([]map[string]any, 0, len(list))
		for _, rule := range list {
			out = append(out, ruleJSON(rule))
		}
		writeJSON(w, http.StatusOK, out)
	case "PUT":
		var entries []ruleEntry
		if !decode(w, r, &entries) {
			return
		}
		rules, err := rulesOf(entries)
		if err != nil {
			badRequest(w, err.Error())
			return
		}
		v.SetRules(rules)
		writeJSON(w, http.StatusOK, map[string]int{"rules": len(rules)})
	default:
		w.Header().Set("Allow", "GET, PUT")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "use GET or PUT " + r.URL.Path})
	}
}

// ruleJSON is r as GET /_fake/rules lists it: the fields PUT /_fake/rules takes, only those set.
func ruleJSON(r Rule) map[string]any {
	m := map[string]any{}
	set := func(m map[string]any, name string, value any, ok bool) {
		if ok {
			m[name] = value
		}
	}
	set(m, "path", r.Path, r.Path != "")
	set(m, "model", r.Model, r.Model != "")
	set(m, "contains", r.Contains, r.Contains != "")
	set(m, "fields", r.Fields, len(r.Fields) > 0)
	if r.Flip != nil {
		m["flip"] = map[string]any{"share": r.Flip.Share, "text": r.Flip.Text}
	}
	set(m, "status", r.Status, r.Status != 0)
	set(m, "retry_after", r.RetryAfter, r.RetryAfter != "")
	set(m, "delay", r.Delay.String(), r.Delay > 0)
	set(m, "headers", r.Headers, len(r.Headers) > 0)
	set(m, "body", r.Body, r.Body != "")
	set(m, "text", r.Text, r.Text != "")
	set(m, "finish_reason", r.FinishReason, r.FinishReason != "")
	set(m, "usage", r.Usage, r.Usage != nil)
	if s := r.Stream; s != nil {
		stream := map[string]any{}
		set(stream, "pieces", s.Pieces, s.Pieces != nil)
		set(stream, "reasoning", s.Reasoning, len(s.Reasoning) > 0)
		set(stream, "gap", s.Gap.String(), s.Gap > 0)
		set(stream, "break_after", s.BreakAfter, s.BreakAfter > 0)
		m["stream"] = stream
	}
	return m
}
