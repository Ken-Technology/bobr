// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The litellm source reads LiteLLM's model_prices_and_context_window.json, from LiteLLM
// (https://github.com/BerriAI/litellm), which is under the MIT License, Copyright (c) 2023 Berri AI. It reads that
// one data file and never anything under the repository's litellm/enterprise/ folder, which is under another
// license. This file ports no LiteLLM code.

package modelcat

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The limits of LiteLLM's file.
const (
	maxLiteLLMKeys    = 100000
	maxLiteLLMIDBytes = 200
	maxLiteLLMLimit   = math.MaxInt32 // the catalog_offers columns are integer
)

func init() {
	registerSource("litellm", sourceKind{Public: true, New: func(s *Service, name string, spec core.CatalogSourceSpec, _ string) (core.SourceReader, error) {
		return liteLLMSource{s: s, name: name, location: spec.Location}, nil
	}})
}

// liteLLMSource attaches LiteLLM's facts to offers that exist, matched by exact provider and exact id: a retire
// date, a source link, limits, and prices the disagreement guard compares. LiteLLM has no identity across vendors,
// so the batch is attach-only: it creates no identity or offer, links nothing, and its prices are never written.
// It does not read successor_model: that names another row's key, not an identity.
type liteLLMSource struct {
	s        *Service
	name     string
	location string // the URL to fetch: the built-in one, or an admin's mirror
}

func (r liteLLMSource) Name() string { return r.name }

// Fetch fetches the file, conditional on the last fetch, and translates it. A location under enterprise/ is
// refused before any request.
func (r liteLLMSource) Fetch(ctx context.Context, prev core.SourceState) (core.SourceBatch, error) {
	if underEnterprise(r.location) {
		return core.SourceBatch{}, core.Errorf(core.ErrInvalid,
			"litellm: a location under enterprise/ is refused: that part of LiteLLM is not under the MIT License")
	}
	body, res, err := r.s.fetchPublic(ctx, r.location, prev)
	if err != nil {
		return core.SourceBatch{}, err
	}
	if res.NotModified {
		return core.SourceBatch{NotModified: true, AttachOnly: true, ETag: res.ETag, LastModified: res.LastModified, URL: r.location}, nil
	}
	b, err := r.Parse(body)
	if err != nil {
		return core.SourceBatch{}, err
	}
	b.ETag, b.LastModified, b.SHA256, b.URL = res.ETag, res.LastModified, res.SHA256, r.location
	return b, nil
}

// Parse translates the file into an attach-only batch. It is pure (no clock, no network, no store) and works on
// a zero value.
func (liteLLMSource) Parse(data []byte) (core.SourceBatch, error) {
	b, _, err := parseLiteLLM(data)
	return b, err
}

// underEnterprise reports whether a location's URL path has a segment enterprise, in any case. A location that
// does not parse is left to the fetch, which refuses it.
func underEnterprise(location string) bool {
	u, err := url.Parse(location)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(strings.Split(u.Path, "/"), func(seg string) bool { return strings.EqualFold(seg, "enterprise") })
}

// llProvider is one row of the declared provider table.
type llProvider struct {
	Provider string   // the offer provider, a models.dev provider id
	Prefixes []string // removed from a key, the first that matches
}

// llProviders are the LiteLLM providers this source reads, by litellm_provider. No other provider is read.
var llProviders = map[string]llProvider{
	"anthropic":                  {"anthropic", []string{"anthropic/"}},
	"openai":                     {"openai", []string{"openai/"}},
	"azure":                      {"azure", []string{"azure/"}},
	"gemini":                     {"google", []string{"gemini/"}},
	"vertex_ai-language-models":  {"google-vertex", []string{"vertex_ai/"}},
	"vertex_ai-anthropic_models": {"google-vertex-anthropic", []string{"vertex_ai/"}},
	"bedrock":                    {"amazon-bedrock", []string{"bedrock/"}},
	"bedrock_converse":           {"amazon-bedrock", []string{"bedrock/converse/", "bedrock/"}},
	"mistral":                    {"mistral", []string{"mistral/"}},
	"groq":                       {"groq", []string{"groq/"}},
	"deepseek":                   {"deepseek", []string{"deepseek/"}},
	"xai":                        {"xai", []string{"xai/"}},
	"together_ai":                {"togetherai", []string{"together_ai/"}},
	"fireworks_ai":               {"fireworks-ai", []string{"fireworks_ai/"}},
	"deepinfra":                  {"deepinfra", []string{"deepinfra/"}},
	"cerebras":                   {"cerebras", []string{"cerebras/"}},
	"cohere":                     {"cohere", []string{"cohere/"}},
	"cohere_chat":                {"cohere", []string{"cohere/"}},
	"perplexity":                 {"perplexity", []string{"perplexity/"}},
	"openrouter":                 {"openrouter", []string{"openrouter/"}},
	"vercel_ai_gateway":          {"vercel", []string{"vercel_ai_gateway/"}},
}

// llRow is every key of a row this source reads, each a pointer so a missing key is told from a zero. A JSON null
// counts as missing.
type llRow struct {
	Provider          *string  `json:"litellm_provider"`
	MaxInput          *float64 `json:"max_input_tokens"` // a whole number, which a file may write as 1e6 or 128000.0
	MaxOutput         *float64 `json:"max_output_tokens"`
	InputCost         *float64 `json:"input_cost_per_token"`
	OutputCost        *float64 `json:"output_cost_per_token"`
	CacheReadCost     *float64 `json:"cache_read_input_token_cost"`
	CacheWriteCost    *float64 `json:"cache_creation_input_token_cost"`
	ReasoningCost     *float64 `json:"output_cost_per_reasoning_token"`
	DeprecationDate   *string  `json:"deprecation_date"`
	DeprecationSource *string  `json:"deprecation_source"`
	Source            *string  `json:"source"`
	AliasOf           *string  `json:"alias_of"`
}

// The reasons parseLiteLLM skips a row: the keys of the counts it answers.
const (
	llInvalid          = "invalid"
	llUnmappedProvider = "unmapped_provider"
	llMovingAlias      = "moving_alias"
	llDuplicate        = "duplicate"
)

// parseLiteLLM is what Parse does, and the rows it skipped by reason: invalid, unmapped_provider, moving_alias
// and duplicate, each always present. Rows are read in sorted key order, so of two that give one offer the first
// key wins; offers are sorted by provider, then provider model.
func parseLiteLLM(data []byte) (core.SourceBatch, map[string]int, error) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '{' {
		return core.SourceBatch{}, nil, core.Errorf(core.ErrInvalid, "litellm: the file is not a JSON object")
	}
	// The rows are read one key at a time, so a file with too many keys is refused at key 100,001, before the
	// rest is decoded.
	rows := map[string]json.RawMessage{}
	errTooMany := core.Errorf(core.ErrInvalid, "litellm: the file has more than %d keys", maxLiteLLMKeys)
	err := eachKey(data, func(key string, dec *json.Decoder) error {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return err
		}
		if rows[key] = raw; len(rows) > maxLiteLLMKeys {
			return errTooMany
		}
		return nil
	})
	if errors.Is(err, errTooMany) {
		return core.SourceBatch{}, nil, err
	}
	if err != nil {
		return core.SourceBatch{}, nil, core.Errorf(core.ErrInvalid, "litellm: the file is not valid JSON: %v", err)
	}
	skips := map[string]int{llInvalid: 0, llUnmappedProvider: 0, llMovingAlias: 0, llDuplicate: 0}
	b := core.SourceBatch{AttachOnly: true}
	seen := map[string]bool{}
	for _, key := range slices.Sorted(maps.Keys(rows)) {
		o, reason := liteLLMOffer(key, rows[key])
		if reason == "" && seen[o.Provider+"/"+o.ProviderModel] {
			reason = llDuplicate
		}
		if reason != "" {
			skips[reason]++
			continue
		}
		seen[o.Provider+"/"+o.ProviderModel] = true
		b.Offers = append(b.Offers, o)
	}
	slices.SortFunc(b.Offers, func(x, y core.Offer) int {
		return cmp.Or(strings.Compare(x.Provider, y.Provider), strings.Compare(x.ProviderModel, y.ProviderModel))
	})
	return b, skips, nil
}

// liteLLMOffer translates one row into an offer with no identity, or answers why it is skipped.
func liteLLMOffer(key string, raw json.RawMessage) (core.Offer, string) {
	raw = bytes.TrimSpace(raw)
	if key == "sample_spec" || len(raw) == 0 || raw[0] != '{' {
		return core.Offer{}, llInvalid
	}
	var row llRow
	if err := json.Unmarshal(raw, &row); err != nil {
		return core.Offer{}, llInvalid
	}
	var name string
	if row.Provider != nil {
		name = *row.Provider
	}
	p, ok := llProviders[name]
	if !ok {
		return core.Offer{}, llUnmappedProvider
	}
	id := key
	for _, prefix := range p.Prefixes {
		if rest, ok := strings.CutPrefix(key, prefix); ok {
			id = rest
			break
		}
	}
	if !llID(id) {
		return core.Offer{}, llInvalid
	}
	if (row.AliasOf != nil && *row.AliasOf != "") || strings.HasSuffix(strings.ToLower(id), "-latest") {
		return core.Offer{}, llMovingAlias
	}

	o := core.Offer{Provider: p.Provider, ProviderModel: id, RetiresAt: llDate(row.DeprecationDate),
		SourceURL: llURL(row.DeprecationSource, row.Source)}
	for _, l := range []struct {
		v   *float64
		dst *int
	}{{row.MaxInput, &o.ContextWindow}, {row.MaxOutput, &o.MaxOutput}} {
		if l.v == nil {
			continue
		}
		if *l.v != math.Trunc(*l.v) || *l.v < 0 || *l.v > maxLiteLLMLimit {
			return core.Offer{}, llInvalid
		}
		*l.dst = int(*l.v)
	}
	for _, c := range []struct {
		v   *float64
		dst *float64
	}{{row.InputCost, &o.Price.Input}, {row.OutputCost, &o.Price.Output}, {row.CacheReadCost, &o.Price.CacheRead},
		{row.CacheWriteCost, &o.Price.CacheWrite}, {row.ReasoningCost, &o.Price.Reasoning}} {
		if c.v == nil {
			continue
		}
		v := perMillion(*c.v)
		if *c.v < 0 || math.IsInf(v, 0) || math.IsNaN(v) {
			return core.Offer{}, llInvalid
		}
		*c.dst = v
	}
	return o, ""
}

// perMillion is a per-token cost in USD per million tokens, rounded to 6 decimals: 3e-06 gives exactly 3.
func perMillion(x float64) float64 {
	return math.Round(x*1e6*1e6) / 1e6
}

// llID reports whether id is a provider model id this source keeps: 1 to 200 bytes of UTF-8 with no space or
// control character.
func llID(id string) bool {
	return id != "" && len(id) <= maxLiteLLMIDBytes && utf8.ValidString(id) &&
		!strings.ContainsFunc(id, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

// llDate is a deprecation_date when it is a valid YYYY-MM-DD that Postgres takes (year 0000 it does not), else "".
func llDate(s *string) string {
	if s == nil {
		return ""
	}
	t, err := time.Parse(time.DateOnly, *s)
	if err != nil || t.Year() < 1 {
		return ""
	}
	return *s
}

// llURL is the first of urls that is an http or https URL with a host, of at most 2,048 bytes; else "".
func llURL(urls ...*string) string {
	for _, s := range urls {
		if s == nil || len(*s) > maxURLBytes {
			continue
		}
		if u, err := url.Parse(*s); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
			return *s
		}
	}
	return ""
}

// eachKey reads the JSON object data one top-level key at a time: fn gets each key and the decoder, and reads
// the key's value from it. Nothing after the key where fn fails is read, so a cap fn checks holds before the rest
// is decoded. Data that is not one JSON object, with nothing after it, is an error.
func eachKey(data []byte, fn func(key string, dec *json.Decoder) error) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return cmp.Or(err, errors.New("not a JSON object"))
	}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		key, _ := t.(string) // the decoder gives an object's keys as strings, or an error
		if err := fn(key, dec); err != nil {
			return err
		}
	}
	if _, err := dec.Token(); err != nil { // the closing brace
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return cmp.Or(err, errors.New("data after the object"))
	}
	return nil
}
