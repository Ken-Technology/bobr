// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The openrouter source reads OpenRouter's public model list, https://openrouter.ai/api/v1/models. It is off by
// default. The list's data is under OpenRouter's own terms, so bobr never ships any of it: not in the repo, a
// test file or the embedded seed. bobr fetches it only on an instance where an admin read those terms and turned
// the source on. OpenRouter is a gateway: its list says what it resells, not which model an id is, so this source
// never creates or links an offer. It attaches retire dates to offers that exist, and writes its price onto its own
// offers (provider openrouter), so only calls sent through a vendor bound to provider openrouter follow it.
//
// This file also holds what the openrouter and vercel sources share: the list's shape and the price strings.

package modelcat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// maxGatewayEntries is the most entries a gateway's list may have.
const maxGatewayEntries = 50000

func init() {
	registerSource("openrouter", sourceKind{Public: true, New: func(s *Service, name string, spec core.CatalogSourceSpec, _ string) (core.SourceReader, error) {
		return openRouterSource{s: s, name: name, location: spec.Location}, nil
	}})
}

// openRouterSource attaches OpenRouter's facts to the offers of provider openrouter that exist, matched by exact
// id: a retire date, and the price of its own offers, marked source listing; another provider's offer is never
// priced from it.
type openRouterSource struct {
	s        *Service
	name     string
	location string // the URL to fetch: the built-in one, or an admin's mirror
}

func (r openRouterSource) Name() string { return r.name }

// Fetch fetches the list, conditional on the last fetch, and translates it. Each price it gives is stamped with
// where it was read (the location without its query, where a mirror may keep a token: offers are shared by every
// project) and the run's UTC day, so a price it writes names OpenRouter's list, not the source it replaced.
func (r openRouterSource) Fetch(ctx context.Context, prev core.SourceState) (core.SourceBatch, error) {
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
	where, day := sharedLocation(r.location), r.s.clock.Now().UTC().Format(time.DateOnly)
	for i := range b.Offers {
		if p := &b.Offers[i].Price; !p.IsZero() {
			p.SourceURL, p.AsOf = where, day
		}
	}
	b.ETag, b.LastModified, b.SHA256, b.URL = res.ETag, res.LastModified, res.SHA256, r.location
	return b, nil
}

// Parse translates the list into an attach-only batch. It is pure (no clock, no network, no store) and works on
// a zero value.
func (openRouterSource) Parse(data []byte) (core.SourceBatch, error) {
	b, _, err := parseOpenRouter(data)
	return b, err
}

// parseOpenRouter is what Parse does, and the entries it skipped by reason: moving_alias, invalid and duplicate. The
// batch prices OpenRouter's own offers, the ones of provider openrouter.
func parseOpenRouter(data []byte) (core.SourceBatch, map[string]int, error) {
	b, skips, err := parseGateway("openrouter", data, false, openRouterEntry)
	b.PriceProvider = "openrouter"
	return b, skips, err
}

// openRouterEntry decodes one entry of OpenRouter's list: the offer it gives, whether it has an alias_target
// (a JSON null counts as none), and false when a key it reads has the wrong type or there is no id.
func openRouterEntry(raw json.RawMessage) (o core.Offer, alias, ok bool) {
	var e struct {
		ID             *string          `json:"id"`
		AliasTarget    *json.RawMessage `json:"alias_target"`
		ExpirationDate *string          `json:"expiration_date"`
		Pricing        *struct {
			Prompt     *string `json:"prompt"`
			Completion *string `json:"completion"`
			CacheRead  *string `json:"input_cache_read"`
			CacheWrite *string `json:"input_cache_write"`
			Reasoning  *string `json:"internal_reasoning"`
		} `json:"pricing"`
	}
	if json.Unmarshal(raw, &e) != nil || e.ID == nil {
		return core.Offer{}, false, false
	}
	o = core.Offer{Provider: "openrouter", ProviderModel: *e.ID, RetiresAt: llDate(e.ExpirationDate)}
	if p := e.Pricing; p != nil {
		o.Price = crossPrice(p.Prompt, p.Completion, p.CacheRead, p.CacheWrite, p.Reasoning)
	}
	return o, e.AliasTarget != nil, true
}

// parseGateway reads a gateway's list: a JSON object whose data is an array of at most 50,000 entries and, when
// list is set, whose object is "list" if present. entry decodes each entry; an entry that is not a JSON object,
// fails to decode or has an id that is empty, longer than 200 bytes or holds a space or a control character is
// invalid; one with an alias, or an id that starts with ~ or ends in -latest, is moving_alias; of two with one id
// the first wins and the other is duplicate. The skip counts always hold the three reasons. Offers are sorted by id.
func parseGateway(source string, data []byte, list bool, entry func(raw json.RawMessage) (o core.Offer, alias, ok bool)) (core.SourceBatch, map[string]int, error) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '{' {
		return core.SourceBatch{}, nil, core.Errorf(core.ErrInvalid, "%s: the list is not a JSON object", source)
	}
	// data is read one entry at a time, so a list with too many entries is refused at entry 50,001, before the
	// rest is decoded.
	var top struct {
		Object json.RawMessage
		Data   []json.RawMessage
	}
	errTooMany := core.Errorf(core.ErrInvalid, "%s: the list has more than %d entries", source, maxGatewayEntries)
	err := eachKey(data, func(key string, dec *json.Decoder) error {
		if key != "data" {
			var raw json.RawMessage
			if err := dec.Decode(&raw); err != nil {
				return err
			}
			if key == "object" {
				top.Object = raw
			}
			return nil
		}
		switch t, err := dec.Token(); {
		case err != nil:
			return err
		case t == nil: // null
			top.Data = nil
			return nil
		case t != json.Delim('['):
			return errors.New("data is not an array")
		}
		top.Data = []json.RawMessage{}
		for dec.More() {
			var raw json.RawMessage
			if err := dec.Decode(&raw); err != nil {
				return err
			}
			if top.Data = append(top.Data, raw); len(top.Data) > maxGatewayEntries {
				return errTooMany
			}
		}
		_, err := dec.Token() // the closing bracket
		return err
	})
	if errors.Is(err, errTooMany) {
		return core.SourceBatch{}, nil, err
	}
	if err != nil {
		return core.SourceBatch{}, nil, core.Errorf(core.ErrInvalid, "%s: the list does not decode: %v", source, err)
	}
	var object string
	if list && top.Object != nil && (json.Unmarshal(top.Object, &object) != nil || object != "list") {
		return core.SourceBatch{}, nil, core.Errorf(core.ErrInvalid, `%s: the list's object is not "list"`, source)
	}
	if top.Data == nil {
		return core.SourceBatch{}, nil, core.Errorf(core.ErrInvalid, "%s: the list has no data array", source)
	}
	skips := map[string]int{llMovingAlias: 0, llInvalid: 0, llDuplicate: 0}
	b := core.SourceBatch{AttachOnly: true}
	seen := map[string]bool{}
	for _, raw := range top.Data {
		var o core.Offer
		alias, ok := false, false
		if raw = bytes.TrimSpace(raw); len(raw) > 0 && raw[0] == '{' {
			o, alias, ok = entry(raw)
		}
		id := o.ProviderModel
		reason := ""
		switch {
		case !ok || !llID(id):
			reason = llInvalid
		case alias || strings.HasPrefix(id, "~") || strings.HasSuffix(strings.ToLower(id), "-latest"):
			reason = llMovingAlias
		case seen[id]:
			reason = llDuplicate
		}
		if reason != "" {
			skips[reason]++
			continue
		}
		seen[id] = true
		b.Offers = append(b.Offers, o)
	}
	slices.SortFunc(b.Offers, func(x, y core.Offer) int { return strings.Compare(x.ProviderModel, y.ProviderModel) })
	return b, skips, nil
}

// crossPrice is a gateway's price as a cross-check, from its price strings (nil for a key the entry lacks or a
// JSON null): each one crossPerMillion reads, the others left out. An entry whose input and output are both 0
// or left out has no price: a free variant or a router is not a price to compare.
func crossPrice(input, output, cacheRead, cacheWrite, reasoning *string) core.Price {
	var p core.Price
	for _, c := range []struct {
		s   *string
		dst *float64
	}{{input, &p.Input}, {output, &p.Output}, {cacheRead, &p.CacheRead}, {cacheWrite, &p.CacheWrite}, {reasoning, &p.Reasoning}} {
		if c.s == nil {
			continue
		}
		if v, ok := crossPerMillion(*c.s); ok {
			*c.dst = v
		}
	}
	if p.Input == 0 && p.Output == 0 {
		return core.Price{}
	}
	return p
}

// crossPerMillion reads a gateway's price string, in USD per token, as USD per million tokens rounded to 6
// decimals: "0.000003" gives exactly 3. A string strconv.ParseFloat does not read, a value below 0 (a router's
// "-1": the price varies) and one that is not finite give false.
func crossPerMillion(s string) (float64, bool) {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v < 0 || math.IsNaN(v) {
		return 0, false
	}
	if v == 0 {
		return 0, true // -0 as well
	}
	m := perMillion(v)
	if math.IsInf(m, 0) || math.IsNaN(m) {
		return 0, false
	}
	return m, true
}
