// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The modelsdev source reads models.dev's api.json, from models.dev (https://github.com/sst/models.dev). It
// ports models.dev's merge of a lab's file and each host's file: an identity's facts come from its lab's entry,
// and each host's entry is that host's offer, linked to its identity by canonical_model_id. models.dev is under
// the MIT License:
//
//	MIT License
//
//	Copyright (c) 2025 models.dev
//
//	Permission is hereby granted, free of charge, to any person obtaining a copy
//	of this software and associated documentation files (the "Software"), to deal
//	in the Software without restriction, including without limitation the rights
//	to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
//	copies of the Software, and to permit persons to whom the Software is
//	furnished to do so, subject to the following conditions:
//
//	The above copyright notice and this permission notice shall be included in all
//	copies or substantial portions of the Software.
//
//	THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
//	IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
//	FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
//	AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
//	LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
//	OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
//	SOFTWARE.

package modelcat

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The limits of models.dev's file.
const (
	maxModelsDevEntries    = 100000
	maxModelsDevExtras     = 16 << 10      // the bytes of an identity's price_extras
	maxModelsDevName       = 256           // the bytes of a display name
	maxModelsDevModalities = 16            // the values of each modality list
	maxModelsDevLimit      = math.MaxInt32 // the catalog limit columns are integer
)

func init() {
	registerSource("modelsdev", sourceKind{Public: true, New: func(s *Service, name string, spec core.CatalogSourceSpec, _ string) (core.SourceReader, error) {
		return modelsDevSource{s: s, name: name, location: spec.Location}, nil
	}})
}

// modelsDevSource creates identities and their offers from models.dev: it is one of the two sources that know
// identities across vendors, so its batch is not attach-only.
type modelsDevSource struct {
	s        *Service
	name     string
	location string // the URL to fetch: the built-in one, or an admin's mirror
}

func (r modelsDevSource) Name() string { return r.name }

// Fetch fetches the file, conditional on the last fetch, and translates it. Each price it gives is stamped with
// where it was read (the location without its query, where a mirror may keep a token: offers are shared by every
// project) and the run's UTC day.
func (r modelsDevSource) Fetch(ctx context.Context, prev core.SourceState) (core.SourceBatch, error) {
	body, res, err := r.s.fetchPublic(ctx, r.location, prev)
	if err != nil {
		return core.SourceBatch{}, err
	}
	if res.NotModified {
		return core.SourceBatch{NotModified: true, ETag: res.ETag, LastModified: res.LastModified, URL: r.location}, nil
	}
	b, err := r.Parse(body)
	if err != nil {
		return core.SourceBatch{}, err
	}
	where, day := sharedLocation(r.location), r.s.clock.Now().UTC().Format(time.DateOnly)
	for i := range b.Offers {
		if p := &b.Offers[i].Price; !p.IsZero() {
			p.SourceURL, p.AsOf = where, day
		}
	}
	b.ETag, b.LastModified, b.SHA256, b.URL = res.ETag, res.LastModified, res.SHA256, r.location
	return b, nil
}

// Parse translates the file into a batch. It is pure (no clock, no network, no store) and works on a zero value:
// the embedded seed calls it.
func (modelsDevSource) Parse(data []byte) (core.SourceBatch, error) {
	b, _, err := parseModelsDev(data)
	return b, err
}

// mdEntry is one model entry, every field this source reads, each a pointer so a missing key is told from a zero.
// A JSON null counts as missing. Keys it does not read are ignored: upstream adds keys often.
type mdEntry struct {
	Name             *string       `json:"name"`
	Family           *string       `json:"family"`
	Reasoning        *bool         `json:"reasoning"`
	ReasoningOptions []mdReasoning `json:"reasoning_options"`
	Temperature      *bool         `json:"temperature"`
	ToolCall         *bool         `json:"tool_call"`
	StructuredOutput *bool         `json:"structured_output"`
	Knowledge        *string       `json:"knowledge"`
	ReleaseDate      *string       `json:"release_date"`
	LastUpdated      *string       `json:"last_updated"`
	Modalities       *mdModalities `json:"modalities"`
	OpenWeights      *bool         `json:"open_weights"`
	Limit            *mdLimit      `json:"limit"`
	Cost             *mdCost       `json:"cost"`
	Status           *string       `json:"status"`
	Type             *string       `json:"type"`
	Canonical        *string       `json:"canonical_model_id"`
}

// mdReasoning is one element of reasoning_options: {"type": "toggle"} or {"type": "effort", "values": [...]}.
type mdReasoning struct {
	Type   string   `json:"type"`
	Values []string `json:"values"`
}

type mdModalities struct {
	Input  []string `json:"input"`
	Output []string `json:"output"`
}

// mdLimit is an entry's limits; 0 or absent is unset.
type mdLimit struct {
	Context int `json:"context"`
	Input   int `json:"input"`
	Output  int `json:"output"`
}

// mdCost is an entry's cost in USD per million tokens: the five flat prices, and the ones that are not flat,
// kept as their JSON.
type mdCost struct {
	Input           float64         `json:"input"`
	Output          float64         `json:"output"`
	CacheRead       float64         `json:"cache_read"`
	CacheWrite      float64         `json:"cache_write"`
	Reasoning       float64         `json:"reasoning"`
	Tiers           json.RawMessage `json:"tiers"`
	ContextOver200k json.RawMessage `json:"context_over_200k"`
	InputAudio      json.RawMessage `json:"input_audio"`
	OutputAudio     json.RawMessage `json:"output_audio"`
}

// The counts parseModelsDev answers: the entries it skipped by reason, and the offers it gave no price.
const (
	mdMovingAlias = "moving_alias"
	mdInvalid     = "invalid"
	mdNoIdentity  = "no_identity"
	mdZeroPrice   = "zero_price"
)

// mdRow is one entry this source keeps: valid, and not a moving alias.
type mdRow struct {
	provider, key string
	e             mdEntry
}

// parseModelsDev is what Parse does, and its counts: moving_alias, invalid and no_identity entries skipped, and
// zero_price offers given no price, each always present. Identities are sorted by id, offers by provider, then
// provider model, so two parses of one file give equal batches.
func parseModelsDev(data []byte) (core.SourceBatch, map[string]int, error) {
	providers, err := mdProviders(data)
	if err != nil {
		return core.SourceBatch{}, nil, err
	}
	skips := map[string]int{mdMovingAlias: 0, mdInvalid: 0, mdNoIdentity: 0, mdZeroPrice: 0}

	// The entries kept, by provider then key: each lab entry is found by its identity, "<provider>/<key>".
	var rows []mdRow
	index := map[string]int{}
	identities := map[string]bool{}
	for _, p := range slices.Sorted(maps.Keys(providers)) {
		for _, key := range slices.Sorted(maps.Keys(providers[p])) {
			if strings.HasSuffix(strings.ToLower(key), "-latest") || strings.HasPrefix(key, "~") {
				skips[mdMovingAlias]++
				continue
			}
			e, ok := mdDecode(p, key, providers[p][key])
			if !ok {
				skips[mdInvalid]++
				continue
			}
			index[p+"/"+key] = len(rows)
			rows = append(rows, mdRow{provider: p, key: key, e: e})
			if e.Canonical != nil {
				identities[*e.Canonical] = true
			}
		}
	}

	// Offers, in the rows' order (by provider, then provider model), and the entry each identity's facts come
	// from: its lab entry, else its first host by provider.
	var b core.SourceBatch
	source := map[string]*mdRow{}
	for i := range rows {
		r := &rows[i]
		id := r.provider + "/" + r.key
		switch {
		case r.e.Canonical != nil:
			id = *r.e.Canonical
		case !identities[id]:
			skips[mdNoIdentity]++
			continue
		}
		o, zero := mdOffer(r, id)
		if zero {
			skips[mdZeroPrice]++
		}
		b.Offers = append(b.Offers, o)
		if source[id] == nil {
			source[id] = r
		}
	}
	for _, id := range slices.Sorted(maps.Keys(identities)) {
		r := source[id]
		if i, ok := index[id]; ok {
			r = &rows[i]
		}
		b.Models = append(b.Models, mdModel(id, r))
	}
	return b, skips, nil
}

// mdProviders decodes the top level and each provider's models, by provider and entry key. The top level or a
// provider that is not an object, models that are not an object, or more than 100,000 entries is an error. A
// provider with no models, or null ones, has no entries.
func mdProviders(data []byte) (map[string]map[string]json.RawMessage, error) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '{' {
		return nil, core.Errorf(core.ErrInvalid, "models.dev: the file is not a JSON object")
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, core.Errorf(core.ErrInvalid, "models.dev: the file is not valid JSON: %v", err)
	}
	out := make(map[string]map[string]json.RawMessage, len(top))
	total := 0
	for _, p := range slices.Sorted(maps.Keys(top)) {
		raw := bytes.TrimSpace(top[p])
		var prov struct {
			Models json.RawMessage `json:"models"`
		}
		if len(raw) == 0 || raw[0] != '{' || json.Unmarshal(raw, &prov) != nil {
			return nil, core.Errorf(core.ErrInvalid, "models.dev: provider %q is not an object", p)
		}
		models := bytes.TrimSpace(prov.Models)
		if len(models) == 0 || string(models) == "null" {
			continue
		}
		var entries map[string]json.RawMessage
		if models[0] != '{' || json.Unmarshal(models, &entries) != nil {
			return nil, core.Errorf(core.ErrInvalid, "models.dev: the models of provider %q are not an object", p)
		}
		if total += len(entries); total > maxModelsDevEntries {
			return nil, core.Errorf(core.ErrInvalid, "models.dev: more than %d entries", maxModelsDevEntries)
		}
		out[p] = entries
	}
	return out, nil
}

// mdDecode decodes one entry strictly: a provider that is a provider name, a key of 1 to 200 bytes with no space
// or control character, an object whose every field this source reads has its JSON type, a canonical_model_id
// that is an identity, no price below 0, and limits from 0 to the column's top.
func mdDecode(provider, key string, raw json.RawMessage) (mdEntry, bool) {
	raw = bytes.TrimSpace(raw)
	if !core.ValidName(provider) || !llID(key) || len(raw) == 0 || raw[0] != '{' {
		return mdEntry{}, false
	}
	var e mdEntry
	if json.Unmarshal(raw, &e) != nil || (e.Canonical != nil && !core.ValidIdentity(*e.Canonical)) {
		return mdEntry{}, false
	}
	if c := e.Cost; c != nil && min(c.Input, c.Output, c.CacheRead, c.CacheWrite, c.Reasoning) < 0 {
		return mdEntry{}, false
	}
	if l := e.Limit; l != nil && (min(l.Context, l.Input, l.Output) < 0 || max(l.Context, l.Input, l.Output) > maxModelsDevLimit) {
		return mdEntry{}, false
	}
	return e, true
}

// mdOffer is an entry as its provider's offer of identity id, from the entry's own facts. zero reports a cost
// whose input and output are both 0, which gives no price.
func mdOffer(r *mdRow, id string) (o core.Offer, zero bool) {
	e := &r.e
	o = core.Offer{Provider: r.provider, ProviderModel: r.key, ModelID: id, LinkedBy: "modelsdev",
		Status: mdStatus(e.Status, r.key), Capabilities: mdCapabilities(*e)}
	if e.Limit != nil {
		o.ContextWindow, o.MaxOutput = e.Limit.Context, e.Limit.Output
	}
	var ok bool
	o.Price, ok = mdPrice(e.Cost)
	return o, e.Cost != nil && !ok
}

// mdModel is identity id, its facts from r: its lab entry when there is one, else its first host's entry.
func mdModel(id string, r *mdRow) core.CatalogModel {
	lab, name, _ := strings.Cut(id, "/")
	e := &r.e
	m := core.CatalogModel{ID: id, Lab: lab, Name: name, Family: mdFamily(lab, e.Family), ReleaseDate: mdDate(e.ReleaseDate),
		KnowledgeCutoff: mdCutoff(e.Knowledge), Status: mdStatus(e.Status, name), OpenWeights: e.OpenWeights != nil && *e.OpenWeights,
		Source: "modelsdev"}
	if e.Modalities != nil {
		m.InputModalities, m.OutputModalities = mdModalityList(e.Modalities.Input), mdModalityList(e.Modalities.Output)
	}
	if e.Limit != nil {
		m.ContextWindow, m.MaxInput, m.MaxOutput = e.Limit.Context, e.Limit.Input, e.Limit.Output
	}
	m.Facts = mdFacts(e, r.provider+"/"+r.key == id)
	return m
}

// mdFacts is an identity's facts as a JSON object, empty values left out; nil when all are. Price extras are
// read from a lab entry only. Postgres jsonb takes no NUL, so a display name drops it and extras holding one are
// left out.
func mdFacts(e *mdEntry, labEntry bool) json.RawMessage {
	f := map[string]any{}
	if e.Name != nil {
		if n := cutUTF8(strings.ReplaceAll(*e.Name, "\x00", ""), maxModelsDevName); n != "" {
			f["display_name"] = n
		}
	}
	if e.Type != nil && mdWord.MatchString(*e.Type) {
		f["type"] = *e.Type
	}
	if levels := mdThinking(*e); len(levels) > 0 {
		f["thinking_levels"] = levels
	}
	if e.ToolCall != nil && *e.ToolCall {
		f["tools"] = true
	}
	if e.StructuredOutput != nil && *e.StructuredOutput {
		f["json_schema"] = true
	}
	if d := mdDate(e.LastUpdated); d != "" {
		f["last_updated"] = d
	}
	if labEntry {
		if x := mdExtras(e.Cost); x != nil {
			f["price_extras"] = x
		}
	}
	if len(f) == 0 {
		return nil
	}
	out, _ := json.Marshal(f) // strings, bools, levels and valid JSON: it cannot fail
	return out
}

// mdExtras is the prices of a cost that are not flat, as a JSON object; nil when it has none, when it is larger
// than 16 KB, when it holds a NUL, or when it holds a number Postgres does not store (mdNumbersFit).
func mdExtras(c *mdCost) json.RawMessage {
	if c == nil {
		return nil
	}
	x := map[string]json.RawMessage{}
	for k, v := range map[string]json.RawMessage{"tiers": c.Tiers, "context_over_200k": c.ContextOver200k,
		"input_audio": c.InputAudio, "output_audio": c.OutputAudio} {
		if len(v) > 0 && string(v) != "null" {
			x[k] = v
		}
	}
	if len(x) == 0 {
		return nil
	}
	out, err := json.Marshal(x)
	if err != nil || len(out) > maxModelsDevExtras || bytes.Contains(out, []byte(`\u0000`)) || !mdNumbersFit(out) {
		return nil
	}
	return out
}

// mdNumbersFit reports whether every number in the JSON value x is one Postgres's jsonb stores: at most 64 bytes,
// a finite float64, and an exponent from -9999 to 9999. 1e999999 and 1e-999999 are valid JSON that Postgres
// refuses, and one of them would fail the whole run instead of one entry's extras.
func mdNumbersFit(x []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(x))
	dec.UseNumber()
	for {
		t, err := dec.Token()
		if err == io.EOF {
			return true
		}
		if err != nil {
			return false
		}
		n, ok := t.(json.Number)
		if !ok {
			continue
		}
		if _, err := strconv.ParseFloat(string(n), 64); err != nil || len(n) > 64 {
			return false
		}
		if i := strings.IndexAny(string(n), "eE"); i >= 0 {
			if e, err := strconv.Atoi(string(n[i+1:])); err != nil || e < -9999 || e > 9999 {
				return false
			}
		}
	}
}

// mdPrice is a cost's flat prices, and false when there is none: no cost, or input and output both 0 (a free or
// unknown price, which the price guard would refuse).
func mdPrice(c *mdCost) (core.Price, bool) {
	if c == nil || (c.Input == 0 && c.Output == 0) {
		return core.Price{}, false
	}
	return core.Price{Input: c.Input, Output: c.Output, CacheRead: c.CacheRead, CacheWrite: c.CacheWrite, Reasoning: c.Reasoning}, true
}

// mdCapabilities is an entry's capabilities. Streaming is left false: models.dev says nothing about it. Only
// temperature false marks the model as taking no temperature: a missing key leaves it taking one.
func mdCapabilities(e mdEntry) core.Capabilities {
	c := core.Capabilities{ThinkingLevels: mdThinking(e), Tools: e.ToolCall != nil && *e.ToolCall,
		JSONSchema: e.StructuredOutput != nil && *e.StructuredOutput, PromptCache: e.Cost != nil && e.Cost.CacheRead > 0,
		NoTemperature: e.Temperature != nil && !*e.Temperature}
	if e.Limit != nil {
		c.MaxOutputTokens, c.ContextWindow = e.Limit.Output, e.Limit.Context
	}
	return c
}

// mdStatus is a status for an identity (id is its model part) or an offer (id is the provider model id). With no
// status, an id with a part preview, exp or experimental (between - _ . or /, in any case) is a preview, any
// other ga. alpha, beta and any value other than deprecated give preview, so an unknown status never moves a
// family.
func mdStatus(status *string, id string) string {
	if status == nil {
		parts := strings.FieldsFunc(strings.ToLower(id), func(r rune) bool { return strings.ContainsRune("-_./", r) })
		if slices.ContainsFunc(parts, func(p string) bool { return p == "preview" || p == "exp" || p == "experimental" }) {
			return "preview"
		}
		return "ga"
	}
	if *status == "deprecated" {
		return "deprecated"
	}
	return "preview"
}

// mdThinking maps an entry's reasoning options onto the thinking ladder: each effort value to its level (xhigh to
// max, unknown ones dropped), a toggle to none and medium. reasoning false, or no options, gives no levels.
func mdThinking(e mdEntry) []core.ThinkingLevel {
	if (e.Reasoning != nil && !*e.Reasoning) || len(e.ReasoningOptions) == 0 {
		return nil
	}
	set := map[core.ThinkingLevel]bool{}
	for _, o := range e.ReasoningOptions {
		switch o.Type {
		case "toggle":
			set[core.ThinkingNone], set[core.ThinkingMedium] = true, true
		case "effort":
			for _, v := range o.Values {
				if v == "xhigh" {
					v = string(core.ThinkingMax)
				}
				set[core.ThinkingLevel(v)] = true
			}
		}
	}
	var out []core.ThinkingLevel
	for _, l := range core.ThinkingLadder {
		if set[l] {
			out = append(out, l)
		}
	}
	return out
}

// mdDate is a release or update date as YYYY-MM-DD: YYYY-MM-DD kept, YYYY-MM the first of the month, anything
// else, or a year Postgres refuses, "".
func mdDate(s *string) string {
	if s == nil {
		return ""
	}
	if t, err := time.Parse(time.DateOnly, *s); err == nil && t.Year() >= 1 {
		return *s
	}
	if t, err := time.Parse("2006-01", *s); err == nil && t.Year() >= 1 {
		return *s + "-01"
	}
	return ""
}

// mdCutoff is a knowledge cutoff of YYYY-MM or YYYY-MM-DD, kept as written; else "".
func mdCutoff(s *string) string {
	if s == nil {
		return ""
	}
	for _, layout := range []string{"2006-01", time.DateOnly} {
		if _, err := time.Parse(layout, *s); err == nil {
			return *s
		}
	}
	return ""
}

var (
	mdFamilyName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,127}$`)
	mdWord       = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`) // a modality or a type
)

// mdFamily is the catalog family <lab>/<family> when family is a short lowercase line name; else "".
func mdFamily(lab string, family *string) string {
	if family == nil || !mdFamilyName.MatchString(*family) || !core.ValidIdentity(lab+"/"+*family) {
		return ""
	}
	return lab + "/" + *family
}

// mdModalityList is the first 16 values that are short lowercase words; others are dropped.
func mdModalityList(in []string) []string {
	var out []string
	for _, m := range in {
		if len(out) < maxModelsDevModalities && mdWord.MatchString(m) {
			out = append(out, m)
		}
	}
	return out
}

// cutUTF8 is s cut to at most n bytes, on a character boundary.
func cutUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
