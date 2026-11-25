// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The vercel source reads Vercel AI Gateway's public model list, https://ai-gateway.vercel.sh/v1/models. It is
// off by default. The list's data is under Vercel's own terms, so bobr never ships any of it: not in the repo, a
// test file or the embedded seed. bobr fetches it only on an instance where an admin read those terms and turned
// the source on. Vercel AI Gateway is a gateway: its list says what it resells, not which model an id is, so this
// source attaches deprecation dates and cross-check prices to offers that exist and never creates or links one.
// It does not read released: a release date belongs to an identity, and this source never touches one.

package modelcat

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	registerSource("vercel", sourceKind{Public: true, New: func(s *Service, name string, spec core.CatalogSourceSpec, _ string) (core.SourceReader, error) {
		return vercelSource{s: s, name: name, location: spec.Location}, nil
	}})
}

// vercelSource attaches Vercel AI Gateway's facts to the offers of provider vercel that exist, matched by exact
// id: a deprecation date, and prices the disagreement guard compares. The batch is attach-only, so those prices
// are never written.
type vercelSource struct {
	s        *Service
	name     string
	location string // the URL to fetch: the built-in one, or an admin's mirror
}

func (r vercelSource) Name() string { return r.name }

// Fetch fetches the list, conditional on the last fetch, and translates it.
func (r vercelSource) Fetch(ctx context.Context, prev core.SourceState) (core.SourceBatch, error) {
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

// Parse translates the list into an attach-only batch. It is pure (no clock, no network, no store) and works on
// a zero value.
func (vercelSource) Parse(data []byte) (core.SourceBatch, error) {
	b, _, err := parseVercel(data)
	return b, err
}

// parseVercel is what Parse does, and the entries it skipped by reason: moving_alias, invalid and duplicate.
func parseVercel(data []byte) (core.SourceBatch, map[string]int, error) {
	return parseGateway("vercel", data, true, vercelEntry)
}

// vercelEntry decodes one entry of Vercel's list: the offer it gives, and false when a key it reads has the wrong
// type or there is no id. Vercel marks no alias but by its id.
func vercelEntry(raw json.RawMessage) (o core.Offer, alias, ok bool) {
	var e struct {
		ID           *string `json:"id"`
		DeprecatedAt *int64  `json:"deprecated_at"` // unix milliseconds
		Pricing      *struct {
			Input      *string `json:"input"`
			Output     *string `json:"output"`
			CacheRead  *string `json:"input_cache_read"`
			CacheWrite *string `json:"input_cache_write"`
		} `json:"pricing"`
	}
	if json.Unmarshal(raw, &e) != nil || e.ID == nil {
		return core.Offer{}, false, false
	}
	o = core.Offer{Provider: "vercel", ProviderModel: *e.ID, DeprecatedAt: vercelDay(e.DeprecatedAt)}
	if p := e.Pricing; p != nil {
		o.Price = crossPrice(p.Input, p.Output, p.CacheRead, p.CacheWrite, nil)
	}
	return o, false, true
}

// vercelDay is the UTC day of a time in unix milliseconds, as YYYY-MM-DD; "" for none, or for one outside the
// years 1 to 9999.
func vercelDay(ms *int64) string {
	if ms == nil {
		return ""
	}
	t := time.UnixMilli(*ms).UTC()
	if t.Year() < 1 || t.Year() > 9999 {
		return ""
	}
	return t.Format(time.DateOnly)
}
